package tools

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"bootimus/internal/models"
	"bootimus/internal/storage"
	"bootimus/internal/storage/storagetest"
)

type managerEnv struct {
	manager *Manager
	store   storage.Storage
	dataDir string
	outside string
	origin  *httptest.Server
	hits    atomic.Int64
}

func newManagerEnv(t *testing.T) *managerEnv {
	t.Helper()
	root := t.TempDir()
	e := &managerEnv{dataDir: filepath.Join(root, "data"), outside: filepath.Join(root, "outside")}
	for _, dir := range []string{filepath.Join(e.dataDir, "tools"), filepath.Join(e.outside, "sub")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(e.outside, "notes.txt"), []byte("notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.store = storagetest.New(t)
	e.manager = NewManager(e.store, e.dataDir)
	e.origin = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.hits.Add(1)
		w.Write([]byte("tool-binary"))
	}))
	t.Cleanup(e.origin.Close)
	return e
}

func (e *managerEnv) save(t *testing.T, tool models.BootTool) {
	t.Helper()
	tool.Custom = true
	if tool.DisplayName == "" {
		tool.DisplayName = "Tool"
	}
	if tool.DownloadURL == "" {
		tool.DownloadURL = e.origin.URL + "/tool.bin"
	}
	if tool.ArchiveType == "" {
		tool.ArchiveType = "bin"
	}
	if err := e.store.SaveBootTool(&tool); err != nil {
		t.Fatal(err)
	}
}

func (e *managerEnv) outsideEntries(t *testing.T) []string {
	t.Helper()
	var names []string
	filepath.WalkDir(filepath.Dir(e.outside), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if rel, relErr := filepath.Rel(e.dataDir, path); relErr != nil || !filepath.IsLocal(rel) {
				names = append(names, path)
			}
		}
		return nil
	})
	return names
}

func TestDownloadWritesInsideTheToolDirectory(t *testing.T) {
	e := newManagerEnv(t)
	e.save(t, models.BootTool{Name: "rescue", KernelPath: "boot/rescue.efi"})
	if err := e.manager.Download(t.Context(), "rescue", nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(e.dataDir, "tools", "rescue", "boot", "rescue.efi"))
	if err != nil || string(data) != "tool-binary" {
		t.Fatalf("downloaded file = %q, %v", data, err)
	}
	if !e.manager.IsDownloaded("rescue") {
		t.Error("IsDownloaded(rescue) = false after a download")
	}
}

func TestDownloadRefusesStoredNamesAndPathsOutsideTheToolDirectory(t *testing.T) {
	e := newManagerEnv(t)
	before := e.outsideEntries(t)
	cases := []struct {
		tool models.BootTool
		want error
	}{
		{models.BootTool{Name: "../../outside/sub", KernelPath: "kernel"}, ErrInvalidName},
		{models.BootTool{Name: "..", KernelPath: "kernel"}, ErrInvalidName},
		{models.BootTool{Name: "zipped/../../../outside", ArchiveType: "zip"}, ErrInvalidName},
		{models.BootTool{Name: "climbing", KernelPath: "../../../outside/planted"}, ErrInvalidPath},
		{models.BootTool{Name: "absolute", KernelPath: filepath.Join(e.outside, "planted")}, ErrInvalidPath},
		{models.BootTool{Name: "bios", KernelPath: "kernel", DownloadURLBIOS: e.origin.URL + "/bios.bin", KernelPathBIOS: "../../../outside/planted"}, ErrInvalidPath},
	}
	for _, c := range cases {
		e.save(t, c.tool)
		if err := e.manager.Download(t.Context(), c.tool.Name, nil); !errors.Is(err, c.want) {
			t.Errorf("Download(%q) = %v, want %v", c.tool.Name, err, c.want)
		}
		if e.manager.IsDownloaded(c.tool.Name) && c.want == ErrInvalidName {
			t.Errorf("IsDownloaded(%q) = true", c.tool.Name)
		}
	}
	if hits := e.hits.Load(); hits != 0 {
		t.Errorf("origin was contacted %d time(s) for refused tools", hits)
	}
	after := e.outsideEntries(t)
	if len(after) != len(before) {
		t.Errorf("files outside the data directory changed: before %v, after %v", before, after)
	}
}

func TestIsDownloadedIgnoresPathsOutsideTheToolDirectory(t *testing.T) {
	e := newManagerEnv(t)
	e.save(t, models.BootTool{Name: "probe", KernelPath: "../../../outside/notes.txt"})
	if e.manager.IsDownloaded("probe") {
		t.Error("IsDownloaded reported a file outside the tool directory")
	}
}

func TestDeleteLooksTheToolUpBeforeRemovingFiles(t *testing.T) {
	e := newManagerEnv(t)
	orphan := filepath.Join(e.dataDir, "tools", "orphan", "kernel")
	if err := os.MkdirAll(filepath.Dir(orphan), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphan, []byte("k"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"..", ".", "../../outside", "../../outside/sub"} {
		if err := e.manager.Delete(name); !errors.Is(err, ErrInvalidName) {
			t.Errorf("Delete(%q) = %v, want ErrInvalidName", name, err)
		}
	}
	if err := e.manager.Delete("orphan"); err == nil {
		t.Error("Delete(orphan) succeeded without a tool record")
	}
	for _, path := range []string{orphan, filepath.Join(e.outside, "notes.txt"), filepath.Join(e.outside, "sub"), e.dataDir} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s was removed", path)
		}
	}

	e.save(t, models.BootTool{Name: "rescue", KernelPath: "rescue.efi"})
	if err := e.manager.Download(t.Context(), "rescue", nil); err != nil {
		t.Fatal(err)
	}
	if err := e.manager.Delete("rescue"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.dataDir, "tools", "rescue")); err == nil {
		t.Error("tool directory survived Delete")
	}
}

func TestApplyManifestIgnoresDefinitionsWithUnsafeNamesOrPaths(t *testing.T) {
	e := newManagerEnv(t)
	original := BuiltInTools
	t.Cleanup(func() { BuiltInTools = original })
	e.manager.applyManifest(toolsManifest{Version: "test", Tools: []ToolDefinition{
		{Name: "good", DisplayName: "Good", KernelPath: "live/vmlinuz", InitrdPath: "live/initrd.img"},
		{Name: "../bad-name", DisplayName: "Bad name", KernelPath: "kernel"},
		{Name: "bad-kernel", DisplayName: "Bad kernel", KernelPath: "../../kernel"},
		{Name: "bad-bios", DisplayName: "Bad BIOS", KernelPath: "kernel", KernelPathBIOS: "/abs/kernel"},
	}})
	if GetDefinition("good") == nil {
		t.Error("valid definition was dropped")
	}
	for _, name := range []string{"../bad-name", "bad-kernel", "bad-bios"} {
		if GetDefinition(name) != nil {
			t.Errorf("definition %q was kept", name)
		}
		if _, err := e.store.GetBootTool(name); err == nil {
			t.Errorf("tool record %q was created", name)
		}
	}
}

func TestEmbeddedManifestPassesValidation(t *testing.T) {
	if len(BuiltInTools) == 0 {
		t.Fatal("no built-in tools")
	}
	for _, def := range BuiltInTools {
		if !def.valid() {
			t.Errorf("built-in tool %q has an invalid name or path", def.Name)
		}
	}
}

func TestDownloadChecksTheBuiltInChecksum(t *testing.T) {
	e := newManagerEnv(t)
	saved := BuiltInTools
	t.Cleanup(func() { BuiltInTools = saved })
	right := fmt.Sprintf("%x", sha256.Sum256([]byte("tool-binary")))
	if err := e.store.SaveBootTool(&models.BootTool{Name: "demo", DisplayName: "Demo", DownloadURL: e.origin.URL + "/demo.bin"}); err != nil {
		t.Fatal(err)
	}
	for sum, want := range map[string]string{strings.Repeat("0", 64): "SHA-256 mismatch", right: ""} {
		BuiltInTools = []ToolDefinition{{Name: "demo", DisplayName: "Demo", DownloadURL: e.origin.URL + "/demo.bin", KernelPath: "demo.bin", ArchiveType: "bin", SHA256: sum}}
		err := e.manager.Download(t.Context(), "demo", nil)
		if (err == nil) != (want == "") || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("with checksum %s: %v", sum, err)
		}
		if got := e.manager.IsDownloaded("demo"); got != (want == "") {
			t.Errorf("with checksum %s the tool is downloaded = %v", sum, got)
		}
		os.RemoveAll(filepath.Join(e.dataDir, "tools", "demo"))
	}
}
