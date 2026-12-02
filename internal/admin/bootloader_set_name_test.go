package admin

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newBootloaderSetHandler(t *testing.T) (*Handler, string) {
	t.Helper()
	dataDir := t.TempDir()
	bootDir := filepath.Join(dataDir, "bootloaders")
	files := map[string]string{
		filepath.Join(dataDir, "bootimus.db"):        "database",
		filepath.Join(bootDir, "custom", "ipxe.efi"): "loader",
	}
	for path, body := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &Handler{dataDir: dataDir, bootDir: bootDir}, dataDir
}

func assertDataIntact(t *testing.T, dataDir string) {
	t.Helper()
	for _, rel := range []string{"bootimus.db", "bootloaders/custom/ipxe.efi"} {
		if _, err := os.Stat(filepath.Join(dataDir, filepath.FromSlash(rel))); err != nil {
			t.Errorf("%s should survive: %v", rel, err)
		}
	}
}

func TestDeleteBootloaderRejectsDotNames(t *testing.T) {
	cases := []url.Values{
		{"set": {".."}},
		{"set": {"."}},
		{"set": {"../.."}},
		{"set": {".."}, "name": {"bootimus.db"}},
		{"set": {"custom"}, "name": {".."}},
		{"set": {"custom"}, "name": {"."}},
	}
	for _, q := range cases {
		h, dataDir := newBootloaderSetHandler(t)
		req := httptest.NewRequest(http.MethodDelete, "/api/bootloaders/delete?"+q.Encode(), nil)
		rec := httptest.NewRecorder()
		h.DeleteBootloader(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%v: got %d %s, want 400", q, rec.Code, rec.Body.String())
		}
		assertDataIntact(t, dataDir)
	}
}

func TestUploadBootloaderRejectsDotSetNames(t *testing.T) {
	for _, set := range []string{"..", ".", "../.."} {
		h, dataDir := newBootloaderSetHandler(t)
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		if err := form.WriteField("set", set); err != nil {
			t.Fatal(err)
		}
		part, err := form.CreateFormFile("files", "bootimus.db")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte("overwritten")); err != nil {
			t.Fatal(err)
		}
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/bootloaders/upload", &body)
		req.Header.Set("Content-Type", form.FormDataContentType())
		rec := httptest.NewRecorder()
		h.UploadBootloader(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("set %q: got %d %s, want 400", set, rec.Code, rec.Body.String())
		}
		got, err := os.ReadFile(filepath.Join(dataDir, "bootimus.db"))
		if err != nil || string(got) != "database" {
			t.Errorf("set %q: database changed to %q (%v)", set, got, err)
		}
		if _, err := os.Stat(filepath.Join(dataDir, "bootloaders", "bootimus.db")); err == nil {
			t.Errorf("set %q: file written into the bootloaders root", set)
		}
	}
}

func TestCreateBootloaderSetRejectsDotNames(t *testing.T) {
	for _, name := range []string{"..", ".", "../.."} {
		h, dataDir := newBootloaderSetHandler(t)
		req := httptest.NewRequest(http.MethodPost, "/api/bootloaders/create", strings.NewReader(`{"name":"`+name+`"}`))
		rec := httptest.NewRecorder()
		h.CreateBootloaderSet(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("name %q: got %d %s, want 400", name, rec.Code, rec.Body.String())
		}
		assertDataIntact(t, dataDir)
	}
}
