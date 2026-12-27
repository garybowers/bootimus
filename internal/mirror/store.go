package mirror

import (
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const manifestHeader = "bootimus-mirror-manifest 1"

type File struct {
	Path   string
	SHA256 string
	Size   int64
}

type Package struct {
	Repo    string `json:"repo"`
	Name    string `json:"name"`
	Arch    string `json:"arch"`
	Version string `json:"version"`
}

type Manifest struct {
	Files    map[string]File
	Packages []Package
	Verified bool
}

func NewManifest() *Manifest {
	return &Manifest{Files: map[string]File{}}
}

func (m *Manifest) Bytes() int64 {
	seen := make(map[string]bool, len(m.Files))
	var total int64
	for _, f := range m.Files {
		if !seen[f.SHA256] {
			seen[f.SHA256] = true
			total += f.Size
		}
	}
	return total
}

type blobStore struct {
	root string
}

func (s *blobStore) blobPath(sum string) string {
	return filepath.Join(s.root, "pool", sum[:2], sum)
}

func (s *blobStore) manifestPath(digest string) string {
	return filepath.Join(s.root, "snapshots", digest+".gz")
}

func (s *blobStore) tmpDir() string {
	return filepath.Join(s.root, "tmp")
}

func (s *blobStore) prepare() error {
	for _, dir := range []string{filepath.Join(s.root, "pool"), filepath.Join(s.root, "snapshots"), s.tmpDir()} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("create mirror directory: %w", err)
		}
	}
	return nil
}

func (s *blobStore) remove() error {
	for _, name := range []string{"pool", "snapshots", "tmp", "keys", mirrorMarker} {
		if err := os.RemoveAll(filepath.Join(s.root, name)); err != nil {
			return err
		}
	}
	_ = os.Remove(s.root)
	return nil
}

func (s *blobStore) clearTmp() error {
	return os.RemoveAll(s.tmpDir())
}

func (s *blobStore) has(sum string, size int64) bool {
	if !validSHA256(sum) {
		return false
	}
	info, err := os.Stat(s.blobPath(sum))
	return err == nil && info.Mode().IsRegular() && (size < 0 || info.Size() == size)
}

func validSHA256(sum string) bool {
	if len(sum) != sha256.Size*2 {
		return false
	}
	for _, c := range sum {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

type blobWriter struct {
	store *blobStore
	file  *os.File
	hash  hash.Hash
	size  int64
}

func (s *blobStore) create() (*blobWriter, error) {
	f, err := os.CreateTemp(s.tmpDir(), "download-*")
	if err != nil {
		return nil, fmt.Errorf("create temporary file: %w", err)
	}
	return &blobWriter{store: s, file: f, hash: sha256.New()}, nil
}

func (w *blobWriter) Write(p []byte) (int, error) {
	n, err := w.file.Write(p)
	w.hash.Write(p[:n])
	w.size += int64(n)
	return n, err
}

func (w *blobWriter) sum() string {
	return hex.EncodeToString(w.hash.Sum(nil))
}

func (w *blobWriter) abort() {
	w.file.Close()
	os.Remove(w.file.Name())
}

func (w *blobWriter) commit() (string, int64, error) {
	sum := w.sum()
	target := w.store.blobPath(sum)
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		w.abort()
		return "", 0, fmt.Errorf("create pool directory: %w", err)
	}
	if err := w.commitAs(target); err != nil {
		return "", 0, err
	}
	return sum, w.size, nil
}

func (w *blobWriter) commitAs(target string) error {
	if err := w.file.Chmod(0644); err != nil {
		w.abort()
		return fmt.Errorf("set file mode: %w", err)
	}
	if err := errors.Join(flushFile(w.file), w.file.Close()); err != nil {
		os.Remove(w.file.Name())
		return fmt.Errorf("close stored file: %w", err)
	}
	if err := os.Rename(w.file.Name(), target); err != nil {
		os.Remove(w.file.Name())
		return fmt.Errorf("store file: %w", err)
	}
	return nil
}

func (s *blobStore) put(data []byte) (string, int64, error) {
	sum := sha256.Sum256(data)
	hexSum := hex.EncodeToString(sum[:])
	if s.has(hexSum, int64(len(data))) {
		return hexSum, int64(len(data)), nil
	}
	w, err := s.create()
	if err != nil {
		return "", 0, err
	}
	if _, err := w.Write(data); err != nil {
		w.abort()
		return "", 0, fmt.Errorf("write file: %w", err)
	}
	return w.commit()
}

func (s *blobStore) read(sum string) ([]byte, error) {
	return os.ReadFile(s.blobPath(sum))
}

func (s *blobStore) writeManifest(m *Manifest) (string, error) {
	paths := make([]string, 0, len(m.Files))
	for p := range m.Files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	packages := append([]Package(nil), m.Packages...)
	sort.Slice(packages, func(i, j int) bool { return packages[i].line() < packages[j].line() })

	tmp, err := os.CreateTemp(s.tmpDir(), "manifest-*")
	if err != nil {
		return "", fmt.Errorf("create manifest: %w", err)
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()

	digest := sha256.New()
	gz := gzip.NewWriter(tmp)
	out := bufio.NewWriter(io.MultiWriter(gz, digest))
	fmt.Fprintln(out, manifestHeader)
	if m.Verified {
		fmt.Fprintln(out, "V")
	}
	for _, p := range paths {
		f := m.Files[p]
		fmt.Fprintf(out, "F\t%s\t%d\t%s\n", f.SHA256, f.Size, p)
	}
	for _, p := range packages {
		fmt.Fprintf(out, "P\t%s\n", p.line())
	}
	if err := errors.Join(out.Flush(), gz.Close(), tmp.Chmod(0644), tmp.Close()); err != nil {
		return "", fmt.Errorf("write manifest: %w", err)
	}
	name := hex.EncodeToString(digest.Sum(nil))
	if err := os.Rename(tmp.Name(), s.manifestPath(name)); err != nil {
		return "", fmt.Errorf("store manifest: %w", err)
	}
	return name, nil
}

func (p Package) line() string {
	return p.Repo + "\t" + p.Name + "\t" + p.Arch + "\t" + p.Version
}

func (s *blobStore) readManifest(digest string) (*Manifest, error) {
	if !validSHA256(digest) {
		return nil, fmt.Errorf("invalid snapshot reference %q", digest)
	}
	f, err := os.Open(s.manifestPath(digest))
	if err != nil {
		return nil, fmt.Errorf("open snapshot: %w", err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("read snapshot: %w", err)
	}
	defer gz.Close()

	m := NewManifest()
	scanner := bufio.NewScanner(gz)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	if !scanner.Scan() || scanner.Text() != manifestHeader {
		return nil, fmt.Errorf("snapshot %s has an unknown format", digest[:12])
	}
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), "\t")
		switch {
		case len(fields) == 1 && fields[0] == "V":
			m.Verified = true
		case len(fields) == 4 && fields[0] == "F" && validSHA256(fields[1]):
			size, err := strconv.ParseInt(fields[2], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("snapshot %s is damaged: %w", digest[:12], err)
			}
			m.Files[fields[3]] = File{Path: fields[3], SHA256: fields[1], Size: size}
		case len(fields) == 5 && fields[0] == "P":
			m.Packages = append(m.Packages, Package{Repo: fields[1], Name: fields[2], Arch: fields[3], Version: fields[4]})
		default:
			return nil, fmt.Errorf("snapshot %s is damaged", digest[:12])
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read snapshot: %w", err)
	}
	return m, nil
}

func (s *blobStore) prune(digests []string) (int, int64, error) {
	keepManifests := map[string]bool{}
	keepBlobs := map[string]bool{}
	for _, digest := range digests {
		m, err := s.readManifest(digest)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, 0, err
		}
		keepManifests[digest+".gz"] = true
		for _, f := range m.Files {
			keepBlobs[f.SHA256] = true
		}
	}

	removed, freed := 0, int64(0)
	err := filepath.WalkDir(filepath.Join(s.root, "pool"), func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || d.IsDir() {
			return err
		}
		if !validSHA256(d.Name()) || keepBlobs[d.Name()] {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if err := os.Remove(p); err != nil {
			return err
		}
		removed++
		freed += info.Size()
		return nil
	})
	if err != nil {
		return removed, freed, fmt.Errorf("remove unused packages: %w", err)
	}

	entries, err := os.ReadDir(filepath.Join(s.root, "snapshots"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return removed, freed, fmt.Errorf("list snapshots: %w", err)
	}
	for _, entry := range entries {
		if !keepManifests[entry.Name()] && validSHA256(strings.TrimSuffix(entry.Name(), ".gz")) {
			if err := os.Remove(filepath.Join(s.root, "snapshots", entry.Name())); err != nil {
				return removed, freed, fmt.Errorf("remove old snapshot: %w", err)
			}
		}
	}
	return removed, freed, nil
}

func (s *blobStore) usage() int64 {
	var total int64
	filepath.WalkDir(s.root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == mirrorMarker {
			return nil
		}
		if info, infoErr := d.Info(); infoErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

type limiter struct {
	perSecond float64
	next      chan time.Time
}

func newLimiter(mbps int) *limiter {
	if mbps <= 0 {
		return nil
	}
	l := &limiter{perSecond: float64(mbps) * 1e6 / 8, next: make(chan time.Time, 1)}
	l.next <- time.Now()
	return l
}

func (l *limiter) delay(n int) time.Duration {
	if l == nil || n == 0 {
		return 0
	}
	at := <-l.next
	now := time.Now()
	if at.Before(now) {
		at = now
	}
	l.next <- at.Add(time.Duration(float64(n) / l.perSecond * float64(time.Second)))
	return at.Sub(now)
}
