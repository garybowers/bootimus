package admin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"bootimus/internal/models"
	"bootimus/internal/storage/storagetest"
	"bootimus/internal/tools"
)

func newSyncAssetHandler(t *testing.T) *Handler {
	t.Helper()
	dataDir := t.TempDir()
	store := storagetest.New(t)
	tm := tools.NewManager(store, dataDir)
	if err := store.SaveBootTool(&models.BootTool{Name: "rescue", DisplayName: "Rescue"}); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		filepath.Join(dataDir, "bootimus.db"):                     "database",
		filepath.Join(dataDir, "autoinstall", "debian", "p"):      "preseed",
		filepath.Join(tm.ToolsDir(), "rescue", "vmlinuz"):         "kernel",
		filepath.Join(tm.ToolsDir(), "rescue", "live", "root.sq"): "rootfs",
		filepath.Join(tm.ToolsDir(), "orphan", "vmlinuz"):         "orphan",
	}
	for path, body := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &Handler{storage: store, dataDir: dataDir, isoDir: filepath.Join(dataDir, "isos"), toolsManager: tm}
}

func getSyncToolAsset(h *Handler, name, path string) (int, string) {
	q := url.Values{"kind": {"tool"}, "name": {name}, "path": {path}}
	req := httptest.NewRequest(http.MethodGet, "/api/sync/asset?"+q.Encode(), nil)
	rec := httptest.NewRecorder()
	h.SyncAsset(rec, req)
	return rec.Code, rec.Body.String()
}

func TestSyncAssetServesToolFiles(t *testing.T) {
	h := newSyncAssetHandler(t)
	cases := map[string]string{"vmlinuz": "kernel", "live/root.sq": "rootfs"}
	for path, want := range cases {
		code, body := getSyncToolAsset(h, "rescue", path)
		if code != http.StatusOK || body != want {
			t.Errorf("path %q: got %d %q, want 200 %q", path, code, body, want)
		}
	}
}

func TestSyncAssetStaysInsideToolDirectory(t *testing.T) {
	h := newSyncAssetHandler(t)
	cases := []struct {
		name string
		path string
		want int
	}{
		{"..", "bootimus.db", http.StatusBadRequest},
		{"..", "autoinstall/debian/p", http.StatusBadRequest},
		{"..", "tools/rescue/vmlinuz", http.StatusBadRequest},
		{".", "rescue/vmlinuz", http.StatusBadRequest},
		{"", "vmlinuz", http.StatusBadRequest},
		{"../tools/rescue", "vmlinuz", http.StatusBadRequest},
		{`..\tools\rescue`, "vmlinuz", http.StatusBadRequest},
		{"rescue", "../../bootimus.db", http.StatusBadRequest},
		{"rescue", "live/../../../bootimus.db", http.StatusBadRequest},
		{"rescue", "/etc/passwd", http.StatusBadRequest},
		{"rescue", "", http.StatusBadRequest},
		{"orphan", "vmlinuz", http.StatusNotFound},
		{"rescue", "missing", http.StatusNotFound},
		{"rescue", "live", http.StatusNotFound},
	}
	for _, c := range cases {
		code, body := getSyncToolAsset(h, c.name, c.path)
		if code != c.want {
			t.Errorf("name %q path %q: got %d %q, want %d", c.name, c.path, code, body, c.want)
		}
	}
}

func TestSyncToolFilesRejectsDotNames(t *testing.T) {
	h := newSyncAssetHandler(t)
	for _, name := range []string{"", ".", "..", "a/b", `a\b`} {
		req := httptest.NewRequest(http.MethodGet, "/api/sync/tool-files?"+url.Values{"name": {name}}.Encode(), nil)
		rec := httptest.NewRecorder()
		h.SyncToolFiles(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("name %q: got %d, want 400", name, rec.Code)
		}
	}
}
