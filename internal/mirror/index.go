package mirror

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"hash"
	"html"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"bootimus/internal/models"

	"github.com/klauspost/compress/zstd"
)

const maxIndexEntry = 64 << 20

type entry struct {
	dir       string
	repo      string
	id        string
	name      string
	arch      string
	version   string
	path      string
	raw       []byte
	fileList  []byte
	sum       string
	size      int64
	signature File
	requires  []relation
	provides  []relation
	conflicts []relation
	files     []string
	loaded    bool
}

func (e *entry) pkg() Package {
	return Package{Repo: e.repo, Name: e.name, Arch: e.arch, Version: e.version}
}

func (e *entry) key() string { return e.name + "\x00" + e.arch }

func (e *entry) keep() *entry {
	copied := *e
	copied.raw = bytes.Clone(e.raw)
	copied.loaded = false
	return &copied
}

type indexDir struct{ dir, repo, arch string }

func indexDirs(mirror *models.PackageMirror) []indexDir {
	var dirs []indexDir
	seen := map[string]bool{}
	for _, arch := range mirror.Architectures {
		for _, repo := range mirror.Repositories {
			d := indexDir{repo: repo, arch: arch}
			if mirror.Format == FormatPacman {
				d.dir = expand(mirror.Layout, repo, arch)
			} else {
				d.dir = expand(repo, "", arch)
				d.repo = d.dir
			}
			if !seen[d.dir] {
				seen[d.dir] = true
				dirs = append(dirs, d)
			}
		}
	}
	return dirs
}

func (s *blobStore) open(m *Manifest, path string) (io.ReadCloser, error) {
	file, ok := m.Files[path]
	if !ok {
		return nil, fmt.Errorf("%s: %w", path, errNotFound)
	}
	return os.Open(s.blobPath(file.SHA256))
}

func (s *blobStore) eachEntry(mirror *models.PackageMirror, m *Manifest, visit func(e *entry) error) error {
	for _, d := range indexDirs(mirror) {
		var err error
		if mirror.Format == FormatPacman {
			err = s.eachPacmanEntry(m, d, visit)
		} else {
			err = s.eachRPMEntry(mirror, m, d, visit)
		}
		if err != nil {
			return fmt.Errorf("read the package list of %s: %w", d.dir, err)
		}
	}
	return nil
}

func (s *blobStore) eachPacmanEntry(m *Manifest, d indexDir, visit func(e *entry) error) error {
	return s.eachTarFile(m, inDir(d.dir, d.repo+".db"), func(header *tar.Header, r io.Reader) error {
		id, ok := strings.CutSuffix(header.Name, "/desc")
		if !ok {
			return nil
		}
		raw, err := readLimited(r)
		if err != nil {
			return err
		}
		e := &entry{dir: d.dir, repo: d.repo, id: id, raw: raw}
		if err := e.readPacman(); err != nil {
			return err
		}
		return visit(e)
	})
}

func (s *blobStore) eachTarFile(m *Manifest, path string, visit func(header *tar.Header, r io.Reader) error) error {
	f, err := s.open(m, path)
	if err != nil {
		return err
	}
	defer f.Close()
	stream, err := decompress(f)
	if err != nil {
		return err
	}
	defer stream.Close()
	archive := tar.NewReader(stream)
	for {
		header, err := archive.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		if err := visit(header, archive); err != nil {
			return err
		}
	}
}

func readLimited(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxIndexEntry+1))
	if err == nil && len(data) > maxIndexEntry {
		err = errors.New("a package entry is too large")
	}
	return data, err
}

func pacmanFields(raw []byte) map[string][]string {
	fields := map[string][]string{}
	key := ""
	for line := range strings.Lines(string(raw)) {
		line = strings.TrimRight(line, "\n")
		switch {
		case len(line) > 2 && line[0] == '%' && line[len(line)-1] == '%':
			key = line[1 : len(line)-1]
		case line == "":
			key = ""
		case key != "":
			fields[key] = append(fields[key], line)
		}
	}
	return fields
}

func (e *entry) readPacman() error {
	fields := pacmanFields(e.raw)
	first := func(key string) string {
		if len(fields[key]) == 0 {
			return ""
		}
		return fields[key][0]
	}
	e.name, e.version, e.arch = first("NAME"), first("VERSION"), first("ARCH")
	filename := first("FILENAME")
	if e.name == "" || e.version == "" || filename == "" || strings.Contains(filename, "/") {
		return errors.New("a package entry is incomplete")
	}
	e.path = inDir(e.dir, filename)
	list := func(key string) []relation {
		var out []relation
		for _, text := range fields[key] {
			out = append(out, parseRelation(text))
		}
		return out
	}
	e.requires, e.conflicts = list("DEPENDS"), list("CONFLICTS")
	e.provides = append(list("PROVIDES"), relation{Name: e.name, Op: "=", Version: e.version})
	e.loaded = true
	return nil
}

func (e *entry) load(format string) {
	if e.loaded {
		return
	}
	e.loaded = true
	if format == FormatPacman {
		_ = e.readPacman()
		return
	}
	e.requires = rpmRelations(e.raw, "requires")
	e.provides = rpmRelations(e.raw, "provides")
	e.conflicts = rpmRelations(e.raw, "conflicts")
	if len(e.provides) == 0 {
		e.provides = []relation{{Name: e.name, Op: "=", Version: e.version}}
	}
	for _, match := range rpmFileRE.FindAllSubmatch(e.raw, -1) {
		e.files = append(e.files, html.UnescapeString(string(match[1])))
	}
}

var (
	rpmFileRE     = regexp.MustCompile(`<file(?: [^>]*)?>([^<]+)</file>`)
	rpmNameRE     = regexp.MustCompile(`<name>([^<]*)</name>`)
	rpmArchRE     = regexp.MustCompile(`<arch>([^<]*)</arch>`)
	rpmVersionRE  = regexp.MustCompile(`<version\s[^>]*>`)
	rpmChecksumRE = regexp.MustCompile(`<checksum\s([^>]*)>\s*([0-9A-Fa-f]+)\s*</checksum>`)
	rpmLocationRE = regexp.MustCompile(`<location\s[^>]*>`)
	rpmSizeRE     = regexp.MustCompile(`<size\s[^>]*>`)
	rpmCountRE    = regexp.MustCompile(`packages="(\d+)"`)
	rpmPkgidRE    = regexp.MustCompile(`pkgid="([0-9A-Fa-f]+)"`)
)

func attribute(tag []byte, name string) string {
	marker := []byte(" " + name + `="`)
	i := bytes.Index(tag, marker)
	if i < 0 {
		return ""
	}
	rest := tag[i+len(marker):]
	end := bytes.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	return html.UnescapeString(string(rest[:end]))
}

func rpmVersion(tag []byte) string {
	version := attribute(tag, "ver")
	if release := attribute(tag, "rel"); release != "" {
		version += "-" + release
	}
	if epoch := attribute(tag, "epoch"); epoch != "" && epoch != "0" {
		version = epoch + ":" + version
	}
	return version
}

func (e *entry) readRPM() error {
	text := func(re *regexp.Regexp) string {
		if match := re.FindSubmatch(e.raw); match != nil {
			return html.UnescapeString(string(match[1]))
		}
		return ""
	}
	e.name, e.arch = text(rpmNameRE), text(rpmArchRE)
	e.version = rpmVersion(rpmVersionRE.Find(e.raw))
	location := rpmLocationRE.Find(e.raw)
	href := attribute(location, "href")
	checksum := rpmChecksumRE.FindSubmatch(e.raw)
	if e.name == "" || e.version == "" || href == "" || checksum == nil {
		return errors.New("a package entry is incomplete")
	}
	if attribute(location, "xml:base") != "" {
		return fmt.Errorf("%s is stored at another address, which is not supported", e.name)
	}
	e.id = strings.ToLower(string(checksum[2]))
	e.path = inDir(e.dir, href)
	return nil
}

func (e *entry) rpmWant() (want, error) {
	checksum := rpmChecksumRE.FindSubmatch(e.raw)
	size, err := strconv.ParseInt(attribute(rpmSizeRE.Find(e.raw), "package"), 10, 64)
	if err != nil || checksum == nil {
		return want{}, errors.New("a package entry is incomplete")
	}
	algo := attribute(append([]byte(" "), checksum[1]...), "type")
	return want{Path: e.path, Algo: strings.ToLower(algo), Sum: e.id, Size: size}, nil
}

var rpmFlags = map[string]string{"EQ": "=", "GE": ">=", "LE": "<=", "GT": ">", "LT": "<"}

func rpmRelations(raw []byte, section string) []relation {
	start := bytes.Index(raw, []byte("<rpm:"+section+">"))
	if start < 0 {
		return nil
	}
	body := raw[start:]
	end := bytes.Index(body, []byte("</rpm:"+section+">"))
	if end < 0 {
		return nil
	}
	body = body[:end]
	var out []relation
	for {
		i := bytes.Index(body, []byte("<rpm:entry "))
		if i < 0 {
			return out
		}
		body = body[i:]
		j := bytes.IndexByte(body, '>')
		if j < 0 {
			return out
		}
		tag := body[:j]
		body = body[j:]
		r := relation{Name: attribute(tag, "name"), Op: rpmFlags[attribute(tag, "flags")]}
		if strings.HasPrefix(r.Name, "(") || strings.HasPrefix(r.Name, "rpmlib(") {
			continue
		}
		if r.Op != "" {
			r.Version = rpmVersion(tag)
		}
		out = append(out, r)
	}
}

func (s *blobStore) repomd(m *Manifest, dir string) ([]byte, error) {
	f, err := s.open(m, inDir(dir, "repodata/repomd.xml"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readLimited(f)
}

func (s *blobStore) eachRPMEntry(mirror *models.PackageMirror, m *Manifest, d indexDir, visit func(e *entry) error) error {
	data, err := s.repomd(m, d.dir)
	if err != nil {
		return err
	}
	var repomd rpmIndex
	if err := xml.Unmarshal(data, &repomd); err != nil {
		return err
	}
	for _, item := range repomd.Data {
		if item.Type != "primary" {
			continue
		}
		f, err := s.open(m, inDir(d.dir, item.Location.Href))
		if err != nil {
			return err
		}
		defer f.Close()
		mixed := !strings.Contains(strings.Join(mirror.Repositories, " "), "{arch}")
		return readRPMEntries(f, d.dir, func(e *entry) error {
			if _, kept := m.Files[e.path]; mixed && !kept {
				return nil
			}
			return visit(e)
		})
	}
	return errors.New("the repository lists no packages file")
}

func readRPMEntries(r io.Reader, dir string, visit func(e *entry) error) error {
	stream, err := decompress(r)
	if err != nil {
		return err
	}
	defer stream.Close()
	return splitXML(stream, "package", func(raw []byte, element bool) error {
		if !element {
			return nil
		}
		e := &entry{dir: dir, repo: dir, raw: raw}
		if err := e.readRPM(); err != nil {
			return err
		}
		return visit(e)
	})
}

func splitXML(r io.Reader, name string, visit func(raw []byte, element bool) error) error {
	in := bufio.NewReaderSize(r, 1<<20)
	open, closing := []byte("<"+name+" "), []byte("</"+name+">")
	var pending []byte
	inside := false
	from := 0
	for {
		marker := open
		if inside {
			marker = closing
		}
		if i := bytes.Index(pending[from:], marker); i >= 0 {
			at := from + i
			if inside {
				at += len(closing)
			}
			if at > 0 {
				if err := visit(pending[:at], inside); err != nil {
					return err
				}
			}
			pending = pending[at:]
			inside = !inside
			from = 0
			continue
		}
		from = max(0, len(pending)-len(marker)+1)
		if len(pending) > maxIndexEntry {
			return errors.New("a package entry is too large")
		}
		chunk, err := in.Peek(1)
		if err == nil {
			chunk, _ = in.Peek(in.Buffered())
			pending = append(pending, chunk...)
			in.Discard(len(chunk))
			continue
		}
		if err != io.EOF {
			return err
		}
		if inside {
			return io.ErrUnexpectedEOF
		}
		if len(pending) > 0 {
			return visit(pending, false)
		}
		return nil
	}
}

type indexWriter struct {
	blob   *blobWriter
	packed io.WriteCloser
	plain  hash.Hash
	size   int64
	suffix string
}

func (s *blobStore) indexWriter(like []byte) (*indexWriter, error) {
	blob, err := s.create()
	if err != nil {
		return nil, err
	}
	w := &indexWriter{blob: blob, plain: sha256.New()}
	if bytes.HasPrefix(like, []byte{0x28, 0xb5, 0x2f, 0xfd}) {
		w.suffix = ".zst"
		w.packed, err = zstd.NewWriter(blob, zstd.WithEncoderConcurrency(2))
	} else {
		w.suffix = ".gz"
		w.packed, err = gzip.NewWriterLevel(blob, gzip.BestSpeed)
	}
	if err != nil {
		blob.abort()
		return nil, err
	}
	return w, nil
}

func (w *indexWriter) Write(p []byte) (int, error) {
	w.plain.Write(p)
	w.size += int64(len(p))
	return w.packed.Write(p)
}

func (w *indexWriter) abort() { w.blob.abort() }

func (w *indexWriter) commit() (string, int64, error) {
	if err := w.packed.Close(); err != nil {
		w.blob.abort()
		return "", 0, err
	}
	return w.blob.commit()
}

func (s *blobStore) rewrite(m *Manifest, path string, work func(in io.Reader, out io.Writer) error) (*indexWriter, File, error) {
	f, err := s.open(m, path)
	if err != nil {
		return nil, File{}, err
	}
	defer f.Close()
	buffered := bufio.NewReaderSize(f, 64*1024)
	magic, _ := buffered.Peek(4)
	stream, err := decompress(buffered)
	if err != nil {
		return nil, File{}, err
	}
	defer stream.Close()
	out, err := s.indexWriter(bytes.Clone(magic))
	if err != nil {
		return nil, File{}, err
	}
	if err := work(stream, out); err != nil {
		out.abort()
		return nil, File{}, err
	}
	sum, size, err := out.commit()
	return out, File{Path: path, SHA256: sum, Size: size}, err
}

func (s *blobStore) rewritePacman(m *Manifest, d indexDir, drop map[string]bool, add []*entry, now time.Time) error {
	for _, kind := range []string{".db", ".files"} {
		path := inDir(d.dir, d.repo+kind)
		if _, ok := m.Files[path]; !ok && kind == ".files" {
			continue
		}
		_, file, err := s.rewrite(m, path, func(in io.Reader, out io.Writer) error {
			from, to := tar.NewReader(in), tar.NewWriter(out)
			for {
				header, err := from.Next()
				if err == io.EOF {
					break
				}
				if err != nil {
					return err
				}
				id, _, _ := strings.Cut(strings.TrimPrefix(header.Name, "./"), "/")
				if drop[id] {
					continue
				}
				if err := to.WriteHeader(header); err != nil {
					return err
				}
				if _, err := io.Copy(to, from); err != nil {
					return err
				}
			}
			for _, e := range add {
				parts := []struct {
					name string
					data []byte
				}{{"desc", e.raw}, {"files", e.fileList}}
				if kind == ".db" || len(e.fileList) == 0 {
					parts = parts[:1]
				}
				if err := to.WriteHeader(&tar.Header{Name: e.id + "/", Typeflag: tar.TypeDir, Mode: 0755, ModTime: now}); err != nil {
					return err
				}
				for _, part := range parts {
					if err := to.WriteHeader(&tar.Header{Name: e.id + "/" + part.name, Typeflag: tar.TypeReg, Mode: 0644, Size: int64(len(part.data)), ModTime: now}); err != nil {
						return err
					}
					if _, err := to.Write(part.data); err != nil {
						return err
					}
				}
			}
			return to.Close()
		})
		if err != nil {
			return fmt.Errorf("rewrite %s: %w", path, err)
		}
		m.Files[path] = file
		delete(m.Files, path+".sig")
	}
	return nil
}

func (s *blobStore) rewriteRPM(m *Manifest, d indexDir, drop map[string]bool, add []*entry, now time.Time) error {
	data, err := s.repomd(m, d.dir)
	if err != nil {
		return err
	}
	var out bytes.Buffer
	err = splitXML(bytes.NewReader(data), "data", func(raw []byte, element bool) error {
		if !element {
			out.Write(raw)
			return nil
		}
		kind := attribute(raw[:bytes.IndexByte(raw, '>')+1], "type")
		if kind != "primary" && kind != "filelists" && kind != "other" {
			if strings.HasSuffix(kind, "_db") || strings.HasSuffix(kind, "_zck") || strings.HasPrefix(kind, "filelists") {
				return nil
			}
			out.Write(raw)
			return nil
		}
		path := inDir(d.dir, attribute(rpmLocationRE.Find(raw), "href"))
		written, file, err := s.rewrite(m, path, func(in io.Reader, w io.Writer) error {
			return rewriteRPMList(in, w, kind, drop, add)
		})
		if err != nil {
			return fmt.Errorf("rewrite %s: %w", path, err)
		}
		href := "repodata/" + file.SHA256 + "-" + kind + ".xml" + written.suffix
		file.Path = inDir(d.dir, href)
		m.Files[file.Path] = file
		fmt.Fprintf(&out, `<data type="%s"><checksum type="sha256">%s</checksum><open-checksum type="sha256">%s</open-checksum><location href="%s"/><timestamp>%d</timestamp><size>%d</size><open-size>%d</open-size></data>`,
			kind, file.SHA256, hex.EncodeToString(written.plain.Sum(nil)), href, now.Unix(), file.Size, written.size)
		return nil
	})
	if err != nil {
		return err
	}
	index := inDir(d.dir, "repodata/repomd.xml")
	sum, size, err := s.put(out.Bytes())
	if err != nil {
		return err
	}
	m.Files[index] = File{Path: index, SHA256: sum, Size: size}
	delete(m.Files, index+".asc")
	delete(m.Files, index+".key")
	return nil
}

func rewriteRPMList(in io.Reader, out io.Writer, kind string, drop map[string]bool, add []*entry) error {
	first := true
	dropped := func(raw []byte) bool {
		if len(drop) == 0 {
			return false
		}
		if kind == "primary" {
			match := rpmChecksumRE.FindSubmatch(raw)
			return match != nil && drop[strings.ToLower(string(match[2]))]
		}
		match := rpmPkgidRE.FindSubmatch(raw[:bytes.IndexByte(raw, '>')+1])
		return match != nil && drop[strings.ToLower(string(match[1]))]
	}
	write := func(data []byte) error {
		_, err := out.Write(data)
		return err
	}
	insert := func() error {
		for _, e := range add {
			fragment := e.raw
			switch kind {
			case "filelists":
				fragment = e.fileList
			case "other":
				fragment = e.rpmStub("")
			}
			if err := write(append(bytes.Clone(fragment), '\n')); err != nil {
				return err
			}
		}
		return nil
	}
	return splitXML(in, "package", func(raw []byte, element bool) error {
		if element {
			if dropped(raw) {
				return nil
			}
			return write(raw)
		}
		if !first {
			return write(raw)
		}
		first = false
		head, tail := raw, []byte(nil)
		if end := bytes.LastIndex(raw, []byte("</")); end >= 0 {
			head, tail = raw[:end], raw[end:]
		}
		if match := rpmCountRE.FindSubmatchIndex(head); match != nil {
			count, _ := strconv.Atoi(string(head[match[2]:match[3]]))
			count += len(add) - len(drop)
			head = append(append(bytes.Clone(head[:match[2]]), strconv.Itoa(count)...), head[match[3]:]...)
		}
		if err := write(head); err != nil {
			return err
		}
		if err := insert(); err != nil {
			return err
		}
		return write(tail)
	})
}

func (e *entry) rpmStub(body string) []byte {
	epoch, version, release := splitVersion(e.version)
	esc := html.EscapeString
	return []byte(fmt.Sprintf(`<package pkgid="%s" name="%s" arch="%s"><version epoch="%s" ver="%s" rel="%s"/>%s</package>`,
		e.id, esc(e.name), esc(e.arch), esc(epoch), esc(version), esc(release), body))
}
