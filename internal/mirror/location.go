package mirror

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"bootimus/internal/models"
	"bootimus/internal/pathsafe"
	"bootimus/internal/patience"

	"github.com/shirou/gopsutil/v3/disk"
)

const (
	DefaultLocation = "default"

	locationMarker = ".bootimus-mirrors"
	mirrorMarker   = ".bootimus-mirror"
)

var (
	ErrUnavailable = errors.New("storage not available")
	ErrClaimed     = errors.New("already used")
)

type Reserved struct {
	Name string
	Path string
	Tree bool
}

type Location struct {
	Name       string   `json:"name"`
	Path       string   `json:"path"`
	Default    bool     `json:"default"`
	Available  bool     `json:"available"`
	Error      string   `json:"error,omitempty"`
	FreeBytes  int64    `json:"free_bytes"`
	TotalBytes int64    `json:"total_bytes"`
	Mirrors    []string `json:"mirrors"`
}

func Folders(data, iso, bootloaders string) []Reserved {
	return []Reserved{
		{Name: "ISO folder", Path: iso, Tree: true},
		{Name: "bootloaders folder", Path: bootloaders, Tree: true},
		{Name: "data folder", Path: data, Tree: true},
	}
}

func (m *Manager) Reserve(paths ...Reserved) {
	m.reserved = append(m.reserved, paths...)
}

func (m *Manager) findLocation(name string) (*models.PackageLocation, error) {
	locations, err := m.store.ListPackageLocations()
	if err != nil {
		return nil, fmt.Errorf("list storage locations: %w", err)
	}
	for _, location := range locations {
		if location.Name == name {
			return location, nil
		}
	}
	return nil, fmt.Errorf("storage location %q: %w", name, ErrNotFound)
}

func (m *Manager) base(name string) (string, error) {
	if name == "" || name == DefaultLocation {
		return m.root, nil
	}
	location, err := m.findLocation(name)
	if err != nil {
		return "", err
	}
	return location.Path, m.checkLocation(location)
}

func (m *Manager) checkLocation(location *models.PackageLocation) error {
	if pathsafe.Contains(m.root, location.Path) || pathsafe.Contains(location.Path, m.root) {
		return fmt.Errorf("storage location %q: %w: %s overlaps the default mirrors folder %s", location.Name, ErrUnavailable, location.Path, m.root)
	}
	token, err := patience.Try("mirrors:"+location.Path, patience.Limit, func() ([]byte, error) {
		token, err := os.ReadFile(filepath.Join(location.Path, locationMarker))
		if err == nil {
			_, err = disk.Usage(location.Path)
		}
		return token, err
	})
	switch {
	case errors.Is(err, patience.ErrNotResponding):
		return fmt.Errorf("storage location %q: %w: %s is not responding. Check the disk, or the NAS and the network", location.Name, ErrUnavailable, location.Path)
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("storage location %q: %w: %s has no mirror storage in it. Check that the disk is mounted", location.Name, ErrUnavailable, location.Path)
	case err != nil:
		return fmt.Errorf("storage location %q: %w: %v", location.Name, ErrUnavailable, err)
	case strings.TrimSpace(string(token)) != location.Token:
		return fmt.Errorf("storage location %q: %w: %s holds the mirror storage of another location or server", location.Name, ErrUnavailable, location.Path)
	}
	return nil
}

func (m *Manager) openAt(location, name string) (*blobStore, error) {
	if location == "" || location == DefaultLocation {
		return &blobStore{root: m.dir(name)}, nil
	}
	base, err := m.base(location)
	if err != nil {
		return nil, err
	}
	return &blobStore{root: filepath.Join(base, filepath.Clean("/"+name))}, nil
}

func (m *Manager) open(name string) (*blobStore, error) {
	mirror, err := m.store.GetPackageMirror(name)
	if err != nil {
		return nil, fmt.Errorf("mirror %q: %w", name, ErrNotFound)
	}
	return m.openAt(mirror.Location, name)
}

func (m *Manager) claim(location, name string) (*blobStore, error) {
	if !ValidName(name) {
		return nil, fmt.Errorf("invalid mirror name %q", name)
	}
	store, err := m.openAt(location, name)
	if err != nil || location == "" || location == DefaultLocation {
		return store, err
	}
	marker := filepath.Join(store.root, mirrorMarker)
	if _, err := os.Stat(marker); err == nil {
		return store, nil
	}
	entries, err := os.ReadDir(store.root)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", store.root, err)
	}
	if len(entries) > 0 {
		return nil, fmt.Errorf("%s is %w: it holds files that Bootimus did not put there", store.root, ErrClaimed)
	}
	if err := os.MkdirAll(store.root, 0755); err != nil {
		return nil, fmt.Errorf("create mirror directory: %w", err)
	}
	if err := writeMarker(marker, name); err != nil {
		return nil, fmt.Errorf("prepare mirror directory: %w", err)
	}
	return store, nil
}

func (m *Manager) StorageError(mirror *models.PackageMirror) string {
	if _, err := m.openAt(mirror.Location, mirror.Name); err != nil {
		return err.Error()
	}
	return ""
}

func (m *Manager) Locations() ([]Location, error) {
	stored, err := m.store.ListPackageLocations()
	if err != nil {
		return nil, fmt.Errorf("list storage locations: %w", err)
	}
	mirrors, err := m.store.ListPackageMirrors()
	if err != nil {
		return nil, fmt.Errorf("list mirrors: %w", err)
	}
	locations := []Location{{Name: DefaultLocation, Path: m.root, Default: true, Available: true}}
	for _, item := range stored {
		location := Location{Name: item.Name, Path: item.Path, Available: true}
		if err := m.checkLocation(item); err != nil {
			location.Available, location.Error = false, err.Error()
		}
		locations = append(locations, location)
	}
	for i := range locations {
		location := &locations[i]
		location.Mirrors = []string{}
		for _, mirror := range mirrors {
			if mirror.Location == location.Name || (location.Default && mirror.Location == "") {
				location.Mirrors = append(location.Mirrors, mirror.Name)
			}
		}
		if location.Available {
			location.FreeBytes, location.TotalBytes = diskSpace(location.Path)
		}
	}
	return locations, nil
}

func (m *Manager) Paths() []string {
	paths := []string{m.root}
	locations, err := m.store.ListPackageLocations()
	if err != nil {
		return paths
	}
	for _, location := range locations {
		paths = append(paths, location.Path)
	}
	return paths
}

func diskSpace(dir string) (free, total int64) {
	for {
		usage, err := disk.Usage(dir)
		if err == nil {
			return int64(usage.Free), int64(usage.Total)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return 0, 0
		}
		dir = parent
	}
}

func (m *Manager) AddLocation(name, path string, takeOver bool) (*models.PackageLocation, error) {
	name = strings.TrimSpace(name)
	if !ValidName(name) || name == DefaultLocation {
		return nil, fmt.Errorf("a storage location's name uses lowercase letters, digits, dots, dashes and underscores, and cannot be %q", DefaultLocation)
	}
	if _, err := m.findLocation(name); !errors.Is(err, ErrNotFound) {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("a storage location called %q %w", name, ErrClaimed)
	}
	location := &models.PackageLocation{Name: name, Token: rand.Text()}
	if err := m.placeLocation(location, path, takeOver); err != nil {
		return nil, err
	}
	return location, nil
}

func (m *Manager) SetLocationPath(name, path string, takeOver bool) (*models.PackageLocation, error) {
	location, err := m.findLocation(name)
	if err != nil {
		return nil, err
	}
	mirrors, err := m.locationMirrors(name)
	if err != nil {
		return nil, err
	}
	for _, mirror := range mirrors {
		unlock, err := m.lock(mirror)
		if err != nil {
			return nil, fmt.Errorf("mirror %s: %w", mirror, err)
		}
		defer unlock()
	}
	previous := *location
	found, err := m.checkPath(location.Name, path)
	if err != nil {
		return nil, err
	}
	token, _ := os.ReadFile(filepath.Join(found, locationMarker))
	if len(mirrors) > 0 && strings.TrimSpace(string(token)) != location.Token && !takeOver {
		return nil, fmt.Errorf("%s does not hold the files of this storage location: move them there first, or take the folder over to start again with empty mirrors", found)
	}
	if err := m.placeLocation(location, path, takeOver); err != nil {
		return nil, err
	}
	if len(mirrors) == 0 && previous.Path != location.Path && m.checkLocation(&previous) == nil {
		_ = os.Remove(filepath.Join(previous.Path, locationMarker))
	}
	for _, mirror := range mirrors {
		m.routes.forget(mirror)
		m.forgetUsage(mirror)
	}
	return location, nil
}

func (m *Manager) placeLocation(location *models.PackageLocation, path string, takeOver bool) error {
	path, err := m.checkPath(location.Name, path)
	if err != nil {
		return err
	}
	created := false
	if err := os.Mkdir(path, 0755); err == nil {
		created = true
	} else if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s does not exist, so %s cannot be created in it", filepath.Dir(path), filepath.Base(path))
	} else if !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("create storage folder: %w", err)
	}
	marker := filepath.Join(path, locationMarker)
	token, err := os.ReadFile(marker)
	switch {
	case err == nil && strings.TrimSpace(string(token)) != location.Token && !takeOver:
		return fmt.Errorf("%s is %w for mirrors by another storage location or Bootimus server", path, ErrClaimed)
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("read storage folder: %w", err)
	}
	if err := writeMarker(marker, location.Token); err != nil {
		if created {
			_ = os.Remove(path)
		}
		return fmt.Errorf("write to storage folder: %w", err)
	}
	location.Path = path
	if err := m.store.SavePackageLocation(location); err != nil {
		return fmt.Errorf("save storage location: %w", err)
	}
	return nil
}

func writeMarker(path, content string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(content + "\n")
	return errors.Join(err, f.Close())
}

func (m *Manager) checkPath(name, path string) (string, error) {
	path = strings.TrimSpace(path)
	if !filepath.IsAbs(path) || strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return "", errors.New("give the full path of the storage folder, such as /mnt/mirrors")
	}
	path = resolved(path)
	if filepath.Dir(path) == path {
		return "", errors.New("use a folder on the disk, not the top of the file system")
	}
	taken := append([]Reserved{{Name: "default mirrors folder", Path: m.root, Tree: true}}, m.reserved...)
	locations, err := m.store.ListPackageLocations()
	if err != nil {
		return "", fmt.Errorf("list storage locations: %w", err)
	}
	for _, location := range locations {
		if location.Name != name {
			taken = append(taken, Reserved{Name: fmt.Sprintf("storage location %q", location.Name), Path: location.Path, Tree: true})
		}
	}
	for _, other := range taken {
		if other.Path == "" {
			continue
		}
		existing := resolved(other.Path)
		if pathsafe.Contains(path, existing) || (other.Tree && pathsafe.Contains(existing, path)) || sameFolder(path, existing) {
			return "", fmt.Errorf("%s overlaps the %s (%s)", path, other.Name, other.Path)
		}
	}
	return path, nil
}

func resolved(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	rest := ""
	for current := path; ; current = filepath.Dir(current) {
		if real, err := filepath.EvalSymlinks(current); err == nil {
			return filepath.Join(real, rest)
		}
		if filepath.Dir(current) == current {
			return path
		}
		rest = filepath.Join(filepath.Base(current), rest)
	}
}

func sameFolder(a, b string) bool {
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	return err == nil && os.SameFile(first, second)
}

func (m *Manager) locationMirrors(name string) ([]string, error) {
	mirrors, err := m.store.ListPackageMirrors()
	if err != nil {
		return nil, fmt.Errorf("list mirrors: %w", err)
	}
	var names []string
	for _, mirror := range mirrors {
		if mirror.Location == name {
			names = append(names, mirror.Name)
		}
	}
	return names, nil
}

func (m *Manager) releaseLeftovers(name string) error {
	mirrors, err := m.store.ListPackageMirrors()
	if err != nil {
		return fmt.Errorf("list mirrors: %w", err)
	}
	for _, mirror := range mirrors {
		if mirror.Leftover != name {
			continue
		}
		unlock, err := m.lock(mirror.Name)
		if err != nil {
			return fmt.Errorf("mirror %s: %w", mirror.Name, err)
		}
		current, err := m.store.GetPackageMirror(mirror.Name)
		if err == nil && current.Leftover == name {
			if err = m.discardLeftover(current); err == nil {
				err = m.relocate(current, current.Location, "")
			}
		}
		unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) RemoveLocation(name string) error {
	if name == DefaultLocation {
		return errors.New("the default storage location cannot be removed")
	}
	location, err := m.findLocation(name)
	if err != nil {
		return err
	}
	mirrors, err := m.locationMirrors(name)
	if err != nil {
		return err
	}
	if len(mirrors) > 0 {
		return fmt.Errorf("storage location %q is %w by %s", name, ErrInUse, strings.Join(mirrors, ", "))
	}
	if err := m.releaseLeftovers(name); err != nil {
		return err
	}
	available := m.checkLocation(location) == nil
	if err := m.store.DeletePackageLocation(location.ID); err != nil {
		return fmt.Errorf("remove storage location: %w", err)
	}
	if available {
		if err := os.Remove(filepath.Join(location.Path, locationMarker)); err != nil {
			log.Printf("Mirrors: Failed to tidy up %s: %v", location.Path, err)
		}
	}
	return nil
}
