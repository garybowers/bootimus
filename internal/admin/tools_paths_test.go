package admin

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"bootimus/internal/models"
	"bootimus/internal/storage"
	"bootimus/internal/storage/storagetest"
	"bootimus/internal/tools"
)

type toolPathsEnv struct {
	h       *Handler
	store   storage.Storage
	dataDir string
	outside string
}

func newToolPathsEnv(t *testing.T) *toolPathsEnv {
	t.Helper()
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	outside := filepath.Join(root, "outside")
	for _, file := range []string{
		filepath.Join(dataDir, "bootimus.db"),
		filepath.Join(dataDir, "tools", "rescue", "vmlinuz"),
		filepath.Join(dataDir, "tools", "orphan", "vmlinuz"),
		filepath.Join(outside, "notes.txt"),
		filepath.Join(outside, "sub", "more.txt"),
	} {
		writeTestFile(t, file, "content")
	}
	store := storagetest.New(t)
	if err := store.SaveBootTool(&models.BootTool{Name: "rescue", DisplayName: "Rescue", Custom: true, KernelPath: "vmlinuz"}); err != nil {
		t.Fatal(err)
	}
	return &toolPathsEnv{
		h:       &Handler{storage: store, dataDir: dataDir, toolsManager: tools.NewManager(store, dataDir)},
		store:   store,
		dataDir: dataDir,
		outside: outside,
	}
}

func (e *toolPathsEnv) assertUntouched(t *testing.T) {
	t.Helper()
	for _, path := range []string{
		filepath.Join(e.dataDir, "bootimus.db"),
		filepath.Join(e.dataDir, "tools", "orphan", "vmlinuz"),
		filepath.Join(e.outside, "notes.txt"),
		filepath.Join(e.outside, "sub", "more.txt"),
	} {
		if !pathExists(path) {
			t.Errorf("%s was removed", path)
		}
	}
}

func (e *toolPathsEnv) create(body map[string]any) int {
	payload, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	e.h.CreateCustomTool(rec, httptest.NewRequest(http.MethodPost, "/api/tools/custom", bytes.NewReader(payload)))
	return rec.Code
}

func deleteByName(handler http.HandlerFunc, name string) int {
	q := url.Values{"name": {name}}
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodDelete, "/?"+q.Encode(), nil))
	return rec.Code
}

func TestCreateCustomToolValidatesNameAndPaths(t *testing.T) {
	e := newToolPathsEnv(t)
	base := func(overrides map[string]any) map[string]any {
		body := map[string]any{"name": "my-tool", "display_name": "My Tool", "download_url": "https://example.org/tool.efi", "kernel_path": "tool.efi"}
		for key, value := range overrides {
			body[key] = value
		}
		return body
	}
	rejected := []map[string]any{
		{"name": "../../outside/sub"},
		{"name": ".."},
		{"name": "."},
		{"name": "a/b"},
		{"name": `a\b`},
		{"name": "/abs"},
		{"kernel_path": "../../../outside/planted"},
		{"kernel_path": "/abs/planted"},
		{"kernel_path": "live/../../planted"},
		{"initrd_path": "../initrd"},
		{"initrd_path": "/abs/initrd"},
	}
	for _, overrides := range rejected {
		body := base(overrides)
		if code := e.create(body); code != http.StatusBadRequest {
			t.Errorf("%v: got %d, want 400", overrides, code)
		}
		if _, err := e.store.GetBootTool(body["name"].(string)); err == nil {
			t.Errorf("%v: a tool record was created", overrides)
		}
	}
	accepted := []map[string]any{
		{},
		{"name": "nested-paths", "kernel_path": "live/vmlinuz", "initrd_path": "live/initrd.img"},
		{"name": "no-kernel-path", "kernel_path": ""},
		{"name": `it's "quoted" <b>&amp; spaced`},
	}
	for _, overrides := range accepted {
		if code := e.create(base(overrides)); code != http.StatusCreated {
			t.Errorf("%v: got %d, want 201", overrides, code)
		}
	}
}

func TestDeleteToolValidatesNameAndRequiresRecord(t *testing.T) {
	e := newToolPathsEnv(t)
	for _, name := range []string{"..", ".", "../../outside", "../../outside/sub", "a/b"} {
		if code := deleteByName(e.h.DeleteTool, name); code != http.StatusBadRequest {
			t.Errorf("name %q: got %d, want 400", name, code)
		}
	}
	for _, name := range []string{"orphan", "missing"} {
		if code := deleteByName(e.h.DeleteTool, name); code != http.StatusNotFound {
			t.Errorf("name %q: got %d, want 404", name, code)
		}
	}
	e.assertUntouched(t)
	if !pathExists(filepath.Join(e.dataDir, "tools", "rescue", "vmlinuz")) {
		t.Error("files of another tool were removed")
	}

	if code := deleteByName(e.h.DeleteTool, "rescue"); code != http.StatusOK {
		t.Fatalf("rescue: got %d, want 200", code)
	}
	if pathExists(filepath.Join(e.dataDir, "tools", "rescue")) {
		t.Error("tool directory survived")
	}
	e.assertUntouched(t)
}

func TestDeleteCustomToolWithStoredUnsafeNameRemovesOnlyTheRecord(t *testing.T) {
	e := newToolPathsEnv(t)
	for _, name := range []string{"../../outside/sub", ".."} {
		if err := e.store.SaveBootTool(&models.BootTool{Name: name, DisplayName: "Old", Custom: true, KernelPath: "kernel"}); err != nil {
			t.Fatal(err)
		}
		if code := deleteByName(e.h.DeleteCustomTool, name); code != http.StatusOK {
			t.Errorf("name %q: got %d, want 200", name, code)
		}
		if _, err := e.store.GetBootTool(name); err == nil {
			t.Errorf("tool record %q survived", name)
		}
	}
	e.assertUntouched(t)
	if _, err := os.Stat(filepath.Join(e.dataDir, "tools", "rescue", "vmlinuz")); err != nil {
		t.Error("files of another tool were removed")
	}
}

func TestDownloadToolRejectsUnsafeNames(t *testing.T) {
	e := newToolPathsEnv(t)
	name := "../../outside/sub"
	if err := e.store.SaveBootTool(&models.BootTool{Name: name, DisplayName: "Old", Custom: true, KernelPath: "kernel", ArchiveType: "bin", DownloadURL: "http://127.0.0.1:1/tool"}); err != nil {
		t.Fatal(err)
	}
	q := url.Values{"name": {name}}
	rec := httptest.NewRecorder()
	e.h.DownloadTool(rec, httptest.NewRequest(http.MethodPost, "/api/tools/download?"+q.Encode(), nil))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("got %d, want 400", rec.Code)
	}
	if e.h.toolsManager.InProgress(name) {
		t.Error("a download was started")
	}
	e.assertUntouched(t)
}
