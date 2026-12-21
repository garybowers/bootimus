package housekeeping

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const usageCacheTTL = 2 * time.Minute

type EntryUsage struct {
	Name     string `json:"name"`
	Dir      bool   `json:"dir"`
	Bytes    int64  `json:"bytes"`
	Files    int    `json:"files"`
	External bool   `json:"external,omitempty"`
}

type Usage struct {
	DataDir    string       `json:"data_dir"`
	TotalBytes int64        `json:"total_bytes"`
	Entries    []EntryUsage `json:"entries"`
	MeasuredAt time.Time    `json:"measured_at"`
}

var usageCache struct {
	mu      sync.Mutex
	entries map[string]*Usage
}

func DataDirUsage(dataDir string, external ...string) (*Usage, error) {
	external = outsideDirs(dataDir, external)
	key := strings.Join(append([]string{dataDir}, external...), "\x00")

	usageCache.mu.Lock()
	defer usageCache.mu.Unlock()
	if cached, ok := usageCache.entries[key]; ok && time.Since(cached.MeasuredAt) < usageCacheTTL {
		return cached, nil
	}
	usage, err := measureDataDir(dataDir, external)
	if err != nil {
		return nil, err
	}
	if usageCache.entries == nil {
		usageCache.entries = make(map[string]*Usage)
	}
	usageCache.entries[key] = usage
	return usage, nil
}

func outsideDirs(dataDir string, candidates []string) []string {
	base, err := filepath.Abs(dataDir)
	if err != nil {
		return nil
	}
	var out []string
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		abs, err := filepath.Abs(candidate)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(base, abs)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			if info, statErr := os.Stat(abs); statErr == nil && info.IsDir() && !slices.Contains(out, abs) {
				out = append(out, abs)
			}
		}
	}
	return out
}

func InvalidateUsage() {
	usageCache.mu.Lock()
	usageCache.entries = nil
	usageCache.mu.Unlock()
}

func measureTree(item *EntryUsage, root string) {
	filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
		}
		if info, infoErr := d.Info(); infoErr == nil {
			item.Bytes += info.Size()
			item.Files++
		}
		return nil
	})
}

func measureDataDir(dataDir string, external []string) (*Usage, error) {
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return nil, err
	}
	usage := &Usage{DataDir: dataDir, MeasuredAt: time.Now()}
	for _, dir := range external {
		item := EntryUsage{Name: dir, Dir: true, External: true}
		measureTree(&item, dir)
		usage.TotalBytes += item.Bytes
		usage.Entries = append(usage.Entries, item)
	}
	for _, entry := range entries {
		item := EntryUsage{Name: entry.Name(), Dir: entry.IsDir()}
		full := filepath.Join(dataDir, entry.Name())
		if entry.IsDir() {
			measureTree(&item, full)
		} else if info, infoErr := entry.Info(); infoErr == nil {
			item.Bytes = info.Size()
			item.Files = 1
		}
		usage.TotalBytes += item.Bytes
		usage.Entries = append(usage.Entries, item)
	}
	sort.Slice(usage.Entries, func(i, j int) bool {
		if usage.Entries[i].Bytes != usage.Entries[j].Bytes {
			return usage.Entries[i].Bytes > usage.Entries[j].Bytes
		}
		return usage.Entries[i].Name < usage.Entries[j].Name
	})
	return usage, nil
}
