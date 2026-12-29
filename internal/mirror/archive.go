package mirror

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"bootimus/internal/models"
)

const (
	archiveOff      = "none"
	archiveLifetime = 10 * time.Minute
	maxArchiveFile  = 16 << 30
)

var pacmanFileRE = regexp.MustCompile(`href="([^"]+\.pkg\.tar\.(?:zst|xz|gz))"`)

type archivedPackage struct {
	version string
	arch    string
	file    string
	entry   *entry
}

func archiveURL(template, name, arch string) string {
	initial := ""
	if name != "" {
		initial = strings.ToLower(name[:1])
	}
	return strings.TrimRight(strings.NewReplacer("{initial}", initial, "{name}", url.PathEscape(name), "{arch}", arch).Replace(template), "/")
}

func validateArchive(m *models.PackageMirror) error {
	if m.Archive == "" || m.Archive == archiveOff {
		return nil
	}
	if m.Format == FormatAPT {
		return errors.New("an archive of older packages only works with the pacman and rpm formats")
	}
	if address := archiveURL(m.Archive, "a", "a"); !validURL(address) || strings.ContainsAny(address, "{}?") {
		return fmt.Errorf("the archive %q must be an http or https URL", m.Archive)
	}
	if m.Format == FormatPacman && !strings.Contains(m.Archive, "{name}") {
		return errors.New("the archive address of a pacman mirror must contain {name}")
	}
	return nil
}

func (m *Manager) SetPresets(presets func() ([]Preset, error)) {
	m.presets = presets
}

func (m *Manager) archiveOf(mirror *models.PackageMirror) string {
	if mirror.Archive == archiveOff {
		return ""
	}
	if mirror.Archive != "" || mirror.Preset == "" || m.presets == nil {
		return mirror.Archive
	}
	presets, err := m.presets()
	if err != nil {
		return ""
	}
	for _, preset := range presets {
		if preset.ID == mirror.Preset && preset.Format == mirror.Format {
			return preset.Archive
		}
	}
	return ""
}

func (m *Manager) archived(ctx context.Context, mirror *models.PackageMirror, store *blobStore, name string) ([]archivedPackage, error) {
	template := m.archiveOf(mirror)
	if template == "" {
		return nil, nil
	}
	if mirror.Format == FormatPacman {
		return m.archivedPacman(ctx, mirror, template, name)
	}
	return m.archivedRPM(ctx, mirror, store, template, name)
}

func (m *Manager) archiveFetcher(mirror *models.PackageMirror, base string) *fetcher {
	f := newFetcher([]string{base}, max(mirror.Parallel, 1), mirror.BandwidthMbps, nil)
	f.retryWait = m.retryWait
	return f
}

func (m *Manager) archivedPacman(ctx context.Context, mirror *models.PackageMirror, template, name string) ([]archivedPackage, error) {
	f := m.archiveFetcher(mirror, archiveURL(template, name, ""))
	defer f.close()
	page, err := f.metadata(ctx, "")
	if errors.Is(err, errNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the archive of older packages: %w", err)
	}
	var found []archivedPackage
	for _, match := range pacmanFileRE.FindAllSubmatch(page, -1) {
		file, err := url.PathUnescape(string(match[1]))
		if err != nil || !localPath(file) || strings.Contains(file, "/") {
			continue
		}
		stem, _, _ := strings.Cut(file, ".pkg.tar.")
		rest, ok := strings.CutPrefix(stem, name+"-")
		if !ok {
			continue
		}
		cut := strings.LastIndex(rest, "-")
		if cut < 0 || strings.Count(rest, "-") != 2 {
			continue
		}
		version, arch := rest[:cut], rest[cut+1:]
		if arch != "any" && !slices.Contains(mirror.Architectures, arch) {
			continue
		}
		found = append(found, archivedPackage{version: version, arch: arch, file: file})
	}
	return found, nil
}

func (m *Manager) archivedRPM(ctx context.Context, mirror *models.PackageMirror, store *blobStore, template, name string) ([]archivedPackage, error) {
	var found []archivedPackage
	for _, arch := range mirror.Architectures {
		base := archiveURL(template, name, arch)
		primary, err := m.archivePrimary(ctx, mirror, store, base)
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read the archive of older packages: %w", err)
		}
		list, err := os.Open(store.blobPath(primary))
		if err != nil {
			return nil, err
		}
		err = readRPMEntries(stoppable{ctx, list}, base, func(e *entry) error {
			if e.name == name {
				found = append(found, archivedPackage{version: e.version, arch: e.arch, file: base, entry: e.keep()})
			}
			return nil
		})
		list.Close()
		if err != nil {
			return nil, fmt.Errorf("read the archive of older packages: %w", err)
		}
	}
	return found, nil
}

type archivedIndex struct {
	sum  string
	read time.Time
}

func (m *Manager) archivePrimary(ctx context.Context, mirror *models.PackageMirror, store *blobStore, base string) (string, error) {
	m.mu.Lock()
	known := m.archives[base]
	m.mu.Unlock()
	if known.sum != "" && time.Since(known.read) < archiveLifetime && store.has(known.sum, -1) {
		return known.sum, nil
	}
	f := m.archiveFetcher(mirror, base)
	defer f.close()
	data, err := f.metadata(ctx, "repodata/repomd.xml")
	if err != nil {
		return "", err
	}
	var repomd rpmIndex
	if err := xml.Unmarshal(data, &repomd); err != nil {
		return "", err
	}
	for _, item := range repomd.Data {
		if item.Type != "primary" {
			continue
		}
		w, err := rpmWant(rootPath, item.Location, item.Checksum, -1)
		if err != nil {
			return "", err
		}
		if !localPath(w.Path) {
			return "", fmt.Errorf("the archive lists an unsafe file path %q", w.Path)
		}
		file, ok := store.resolve(w, nil)
		if !ok {
			if file, err = f.blob(ctx, store, w); err != nil {
				return "", err
			}
		}
		m.mu.Lock()
		m.archives[base] = archivedIndex{sum: file.SHA256, read: time.Now()}
		m.mu.Unlock()
		return file.SHA256, nil
	}
	return "", errors.New("the archive lists no packages file")
}

func (m *Manager) fromArchive(ctx context.Context, mirror *models.PackageMirror, store *blobStore, current []*entry, ref PackageRef) ([]*entry, error) {
	list, err := m.archived(ctx, mirror, store, ref.Name)
	if err != nil {
		return nil, err
	}
	list = slices.DeleteFunc(list, func(p archivedPackage) bool { return p.version != ref.Version })
	if len(list) == 0 {
		return nil, nil
	}
	if mirror.Format == FormatPacman {
		return m.fetchPacman(ctx, mirror, store, current, ref, list)
	}
	return m.fetchRPM(ctx, mirror, store, current, list)
}

func (m *Manager) fetchPacman(ctx context.Context, mirror *models.PackageMirror, store *blobStore, current []*entry, ref PackageRef, list []archivedPackage) ([]*entry, error) {
	f := m.archiveFetcher(mirror, archiveURL(m.archiveOf(mirror), ref.Name, ""))
	defer f.close()
	keys, err := m.packageKeys(ctx, mirror, store)
	if err != nil {
		return nil, err
	}
	var entries []*entry
	for _, item := range list {
		signature, err := f.metadata(ctx, item.file+".sig")
		if err != nil && !errors.Is(err, errNotFound) {
			return nil, fmt.Errorf("fetch the signature of %s: %w", item.file, err)
		}
		if keys != nil && len(signature) == 0 {
			return nil, &SignatureError{What: item.file, Err: errors.New("the package has no signature")}
		}
		file, err := store.fetchUnknown(ctx, f, item.file, func(r io.Reader) error {
			if keys == nil {
				return nil
			}
			return keys.verifyDetached(r, signature)
		})
		if err != nil {
			return nil, fmt.Errorf("fetch %s from the archive: %w", item.file, err)
		}
		blob, err := os.Open(store.blobPath(file.SHA256))
		if err != nil {
			return nil, err
		}
		info, files, err := readPacmanPackage(blob)
		blob.Close()
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", item.file, err)
		}
		if !slices.Equal(info["pkgname"], []string{ref.Name}) || !slices.Equal(info["pkgver"], []string{ref.Version}) {
			return nil, fmt.Errorf("%s holds a different package than its name says", item.file)
		}
		var saved File
		if len(signature) > 0 {
			sum, size, err := store.put(signature)
			if err != nil {
				return nil, err
			}
			saved = File{SHA256: sum, Size: size}
		}
		for _, home := range homes(mirror, current, item.arch) {
			e := &entry{
				dir: home.dir, repo: home.repo, id: ref.Name + "-" + ref.Version, sum: file.SHA256, size: file.Size, signature: saved,
				raw:      pacmanDesc(item.file, info, file.SHA256, file.Size, signature),
				fileList: []byte("%FILES%\n" + strings.Join(files, "\n") + "\n"),
			}
			if err := e.readPacman(); err != nil {
				return nil, err
			}
			entries = append(entries, e)
		}
	}
	return entries, nil
}

func homes(mirror *models.PackageMirror, current []*entry, arch string) []indexDir {
	var out []indexDir
	all := indexDirs(mirror)
	for _, d := range all {
		if slices.ContainsFunc(current, func(e *entry) bool { return e.dir == d.dir }) && (arch == "any" || arch == "" || mirror.Format != FormatPacman || d.arch == arch) {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		for _, d := range all {
			if arch == "any" || d.arch == arch {
				return []indexDir{d}
			}
		}
		return all[:1]
	}
	return out
}

func (m *Manager) packageKeys(ctx context.Context, mirror *models.PackageMirror, store *blobStore) (signingKeys, error) {
	if !mirror.VerifySignatures {
		return nil, nil
	}
	f := m.newFetcher(mirror, nil)
	defer f.close()
	s := &source{mirror: mirror, fetch: f, store: store, now: m.now()}
	var keyring []pacmanPackage
	if mirror.KeyringPackage != "" {
		_, latest, err := m.latest(mirror, store)
		if err != nil {
			return nil, err
		}
		if latest == nil {
			return nil, fmt.Errorf("mirror %q has %w; sync it first", mirror.Name, ErrEmpty)
		}
		err = store.eachEntry(mirror, latest, func(e *entry) error {
			if e.name != mirror.KeyringPackage || len(keyring) > 0 {
				return nil
			}
			pkg, err := parsePacmanDesc(string(e.raw))
			pkg.dir, pkg.repo = e.dir, e.repo
			keyring = append(keyring, pkg)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return s.pacmanKeys(ctx, keyring)
}

func (s *blobStore) fetchUnknown(ctx context.Context, f *fetcher, rel string, verify func(io.Reader) error) (File, error) {
	var file File
	err := f.each(ctx, rel, func(address string) error {
		out, err := s.create()
		if err != nil {
			return err
		}
		if err := f.copyFrom(ctx, address, out, maxArchiveFile); err != nil {
			out.abort()
			return err
		}
		if _, err := out.file.Seek(0, io.SeekStart); err != nil {
			out.abort()
			return err
		}
		if err := verify(out.file); err != nil {
			out.abort()
			return &SignatureError{What: rel, Err: err}
		}
		sum, size, err := out.commit()
		file = File{Path: rel, SHA256: sum, Size: size}
		return err
	})
	return file, err
}

func (m *Manager) fetchRPM(ctx context.Context, mirror *models.PackageMirror, store *blobStore, current []*entry, list []archivedPackage) ([]*entry, error) {
	var entries []*entry
	seen := map[string]bool{}
	for _, item := range list {
		if seen[item.entry.id] {
			continue
		}
		seen[item.entry.id] = true
		w, err := item.entry.rpmWant()
		if err != nil {
			return nil, err
		}
		w.Path = strings.TrimPrefix(item.entry.path, item.entry.dir+"/")
		if !localPath(w.Path) {
			return nil, fmt.Errorf("the archive lists an unsafe file path %q", w.Path)
		}
		file, ok := store.resolve(w, nil)
		if !ok {
			f := m.archiveFetcher(mirror, item.file)
			file, err = f.blob(ctx, store, w)
			f.close()
			if err != nil {
				return nil, fmt.Errorf("fetch %s from the archive: %w", w.Path, err)
			}
		}
		found := homes(mirror, current, item.arch)
		home := found[len(found)-1]
		e := *item.entry
		e.dir, e.repo, e.path = home.dir, home.repo, inDir(home.dir, w.Path)
		e.sum, e.size = file.SHA256, file.Size
		if err := store.listRPMFiles(&e); err != nil {
			return nil, err
		}
		entries = append(entries, &e)
	}
	return entries, nil
}

func (s *blobStore) listRPMFiles(e *entry) error {
	f, err := os.Open(s.blobPath(e.sum))
	if err != nil {
		return err
	}
	defer f.Close()
	if err := e.readRPMFiles(f); err != nil {
		return fmt.Errorf("read %s: %w", e.name, err)
	}
	return nil
}
