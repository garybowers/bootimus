package mirror

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	URLPrefix      = "/mirror/"
	routeLifetime  = 2 * time.Second
	manifestIdle   = 10 * time.Minute
	manifestsInUse = 8
)

type route struct {
	store   *blobStore
	digest  string
	moved   time.Time
	expires time.Time
}

type servedManifest struct {
	manifest *Manifest
	used     time.Time
}

type routeCache struct {
	manager   *Manager
	mu        sync.Mutex
	routes    map[string]route
	loading   sync.Map
	manifests map[string]*servedManifest
}

func newRouteCache(m *Manager) *routeCache {
	return &routeCache{manager: m, routes: map[string]route{}, manifests: map[string]*servedManifest{}}
}

func (c *routeCache) forget(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.routes {
		if strings.HasPrefix(key, name+"/") {
			delete(c.routes, key)
		}
	}
}

func (c *routeCache) expire(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, r := range c.routes {
		if now.After(r.expires) {
			delete(c.routes, key)
		}
	}
	for digest, served := range c.manifests {
		if now.Sub(served.used) > manifestIdle {
			delete(c.manifests, digest)
		}
	}
}

func (c *routeCache) lookup(name, channel string) (route, error) {
	key := name + "/" + channel
	now := time.Now()
	c.mu.Lock()
	cached, ok := c.routes[key]
	c.mu.Unlock()
	if ok && now.Before(cached.expires) {
		return cached, nil
	}
	found, err := c.find(name, channel)
	if err != nil {
		return route{}, err
	}
	found.expires = now.Add(routeLifetime)
	c.mu.Lock()
	c.routes[key] = found
	c.mu.Unlock()
	return found, nil
}

func (c *routeCache) find(name, channel string) (route, error) {
	m := c.manager
	mirror, err := m.store.GetPackageMirror(name)
	if err != nil || !mirror.Enabled {
		return route{}, fmt.Errorf("mirror %q: %w", name, ErrNotFound)
	}
	snapshot, err := m.FindSnapshot(name, channel)
	if err != nil {
		return route{}, err
	}
	store, err := m.openAt(mirror.Location, name)
	if err != nil {
		return route{}, err
	}
	moved, digest := snapshot.CreatedAt, snapshot.Digest
	if !strings.HasPrefix(channel, snapshotPrefix) {
		current, err := m.channel(name, channel)
		if err != nil {
			return route{}, err
		}
		if current.MovedAt != nil {
			moved = *current.MovedAt
		}
		if current.Digest != "" {
			digest = current.Digest
		}
	}
	return route{store: store, digest: digest, moved: moved}, nil
}

func (c *routeCache) load(store *blobStore, digest string) (*Manifest, error) {
	if manifest := c.cached(digest); manifest != nil {
		return manifest, nil
	}
	lock, _ := c.loading.LoadOrStore(store.root, &sync.Mutex{})
	lock.(*sync.Mutex).Lock()
	defer lock.(*sync.Mutex).Unlock()
	if manifest := c.cached(digest); manifest != nil {
		return manifest, nil
	}
	manifest, err := store.readManifest(digest)
	if err != nil {
		return nil, err
	}
	manifest.Packages = nil
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.manifests) >= manifestsInUse {
		oldest := ""
		for key, served := range c.manifests {
			if oldest == "" || served.used.Before(c.manifests[oldest].used) {
				oldest = key
			}
		}
		delete(c.manifests, oldest)
	}
	c.manifests[digest] = &servedManifest{manifest: manifest, used: time.Now()}
	return manifest, nil
}

func (c *routeCache) cached(digest string) *Manifest {
	c.mu.Lock()
	defer c.mu.Unlock()
	served, ok := c.manifests[digest]
	if !ok {
		return nil
	}
	served.used = time.Now()
	return served.manifest
}

func storageUnavailable(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "60")
	http.Error(w, "The storage of this mirror is not available", http.StatusServiceUnavailable)
}

func storageFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, fs.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	log.Printf("Mirrors: Failed to read %s: %v", r.URL.Path, err)
	storageUnavailable(w)
}

func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, URLPrefix), "/", 3)
	if len(parts) != 3 || parts[2] == "" || !ValidName(parts[0]) || !ValidName(parts[1]) {
		http.NotFound(w, r)
		return
	}
	name, channel, file := parts[0], parts[1], parts[2]
	found, err := m.routes.lookup(name, channel)
	if errors.Is(err, ErrUnavailable) {
		storageUnavailable(w)
		return
	}
	if errors.Is(err, ErrEmpty) {
		http.Error(w, "Nothing to serve yet: "+err.Error(), http.StatusNotFound)
		return
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	manifest, err := m.routes.load(found.store, found.digest)
	if err != nil {
		storageFailure(w, r, err)
		return
	}
	entry, ok := manifest.Files[file]
	if !ok {
		http.NotFound(w, r)
		return
	}
	blob, err := os.Open(found.store.blobPath(entry.SHA256))
	if err != nil {
		storageFailure(w, r, err)
		return
	}
	defer blob.Close()
	w.Header().Set("ETag", `"`+entry.SHA256+`"`)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", found.moved, blob)
}
