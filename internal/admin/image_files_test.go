package admin

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"bootimus/internal/models"
	"bootimus/internal/storage"
	"bootimus/internal/storage/storagetest"
)

type imageFilesEnv struct {
	h       *Handler
	store   storage.Storage
	isoDir  string
	outside string
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func newImageFilesEnv(t *testing.T) *imageFilesEnv {
	t.Helper()
	root := t.TempDir()
	isoDir := filepath.Join(root, "data", "isos")
	outside := filepath.Join(root, "outside")
	for _, file := range []string{
		filepath.Join(isoDir, "debian.iso"),
		filepath.Join(isoDir, "debian", "vmlinuz"),
		filepath.Join(isoDir, "debian", "iso", "live", "filesystem.squashfs"),
		filepath.Join(isoDir, "debian", "autoinstall", "preseed.cfg"),
		filepath.Join(isoDir, "linux", "servers", "rocky.iso"),
		filepath.Join(isoDir, "linux", "servers", "rocky", "initrd"),
		filepath.Join(isoDir, "linux", "servers", "alma.iso"),
		filepath.Join(isoDir, "linux", "servers", "alma", "vmlinuz"),
		filepath.Join(isoDir, "other.iso"),
		filepath.Join(outside, "notes.txt"),
		filepath.Join(outside, "sub", "more.txt"),
		filepath.Join(outside, "sub.iso"),
	} {
		writeTestFile(t, file, "content")
	}
	store := storagetest.New(t)
	for _, filename := range []string{"debian.iso", filepath.Join("linux", "servers", "rocky.iso"), filepath.Join("linux", "servers", "alma.iso"), "other.iso"} {
		if err := store.CreateImage(&models.Image{Name: filename, Filename: filename, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	return &imageFilesEnv{
		h:       &Handler{storage: store, dataDir: filepath.Join(root, "data"), isoDir: isoDir},
		store:   store,
		isoDir:  isoDir,
		outside: outside,
	}
}

func (e *imageFilesEnv) list(t *testing.T, filename string) (int, []string) {
	t.Helper()
	q := url.Values{"filename": {filename}}
	rec := httptest.NewRecorder()
	e.h.ListImageFiles(rec, httptest.NewRequest(http.MethodGet, "/api/images/files?"+q.Encode(), nil))
	var resp struct {
		Data struct {
			Files []struct {
				Path string `json:"path"`
			} `json:"files"`
		} `json:"data"`
	}
	json.Unmarshal(rec.Body.Bytes(), &resp)
	var paths []string
	for _, f := range resp.Data.Files {
		paths = append(paths, filepath.ToSlash(f.Path))
	}
	sort.Strings(paths)
	return rec.Code, paths
}

func (e *imageFilesEnv) deleteImage(filename string) int {
	q := url.Values{"filename": {filename}, "delete_file": {"true"}}
	rec := httptest.NewRecorder()
	e.h.DeleteImage(rec, httptest.NewRequest(http.MethodDelete, "/api/images?"+q.Encode(), nil))
	return rec.Code
}

func (e *imageFilesEnv) deleteImageFile(body map[string]any) int {
	payload, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	e.h.DeleteImageFile(rec, httptest.NewRequest(http.MethodPost, "/api/images/files/delete", bytes.NewReader(payload)))
	return rec.Code
}

func (e *imageFilesEnv) assertUntouched(t *testing.T) {
	t.Helper()
	for _, path := range []string{
		filepath.Join(e.outside, "notes.txt"),
		filepath.Join(e.outside, "sub", "more.txt"),
		filepath.Join(e.outside, "sub.iso"),
		filepath.Join(e.isoDir, "other.iso"),
		filepath.Join(e.isoDir, "linux", "servers", "alma.iso"),
		filepath.Join(e.isoDir, "linux", "servers", "alma", "vmlinuz"),
	} {
		if !pathExists(path) {
			t.Errorf("%s was removed", path)
		}
	}
}

func TestListImageFilesListsOnlyKnownImages(t *testing.T) {
	e := newImageFilesEnv(t)

	code, paths := e.list(t, "debian.iso")
	want := []string{"autoinstall", "autoinstall/preseed.cfg", "iso", "iso/live", "iso/live/filesystem.squashfs", "vmlinuz"}
	if code != http.StatusOK || len(paths) != len(want) {
		t.Fatalf("debian.iso: got %d %v, want 200 %v", code, paths, want)
	}
	for i := range want {
		if paths[i] != want[i] {
			t.Fatalf("debian.iso: got %v, want %v", paths, want)
		}
	}

	code, paths = e.list(t, "linux/servers/rocky.iso")
	if code != http.StatusOK || len(paths) != 1 || paths[0] != "initrd" {
		t.Fatalf("grouped image: got %d %v, want 200 [initrd]", code, paths)
	}

	for _, filename := range []string{"../../outside", "../../outside/sub.iso", "..", ".", "linux", "linux/servers", "missing.iso", "/"} {
		code, paths := e.list(t, filename)
		if code != http.StatusNotFound || len(paths) != 0 {
			t.Errorf("filename %q: got %d %v, want 404 and no files", filename, code, paths)
		}
	}
}

func TestListImageFilesRejectsStoredFilenameOutsideISODirectory(t *testing.T) {
	e := newImageFilesEnv(t)
	for _, filename := range []string{"../../outside/sub.iso", ".iso"} {
		if err := e.store.CreateImage(&models.Image{Name: filename, Filename: filename}); err != nil {
			t.Fatal(err)
		}
		code, paths := e.list(t, filename)
		if code != http.StatusBadRequest || len(paths) != 0 {
			t.Errorf("filename %q: got %d %v, want 400 and no files", filename, code, paths)
		}
	}
}

func TestDeleteImageRequiresKnownImage(t *testing.T) {
	e := newImageFilesEnv(t)
	for _, filename := range []string{"../../outside/notes.txt", "../../outside/sub.iso", ".", "..", "linux/servers", "linux.iso", "missing.iso"} {
		if code := e.deleteImage(filename); code != http.StatusNotFound {
			t.Errorf("filename %q: got %d, want 404", filename, code)
		}
	}
	e.assertUntouched(t)
	for _, path := range []string{filepath.Join(e.isoDir, "debian.iso"), filepath.Join(e.isoDir, "debian", "vmlinuz"), filepath.Join(e.isoDir, "linux", "servers", "rocky.iso")} {
		if !pathExists(path) {
			t.Errorf("%s was removed", path)
		}
	}
}

func TestDeleteImageRemovesFileAndExtractedDirectory(t *testing.T) {
	e := newImageFilesEnv(t)
	for _, filename := range []string{"debian.iso", "linux/servers/rocky.iso"} {
		if code := e.deleteImage(filename); code != http.StatusOK {
			t.Fatalf("filename %q: got %d, want 200", filename, code)
		}
		if _, err := e.store.GetImage(filename); err == nil {
			t.Errorf("image record %q survived", filename)
		}
	}
	for _, path := range []string{
		filepath.Join(e.isoDir, "debian.iso"),
		filepath.Join(e.isoDir, "debian"),
		filepath.Join(e.isoDir, "linux", "servers", "rocky.iso"),
		filepath.Join(e.isoDir, "linux", "servers", "rocky"),
	} {
		if pathExists(path) {
			t.Errorf("%s was not removed", path)
		}
	}
	e.assertUntouched(t)
}

func TestDeleteImageWithStoredFilenameOutsideISODirectoryRemovesOnlyTheRecord(t *testing.T) {
	e := newImageFilesEnv(t)
	for _, filename := range []string{"../../outside/sub.iso", ".iso"} {
		if err := e.store.CreateImage(&models.Image{Name: filename, Filename: filename}); err != nil {
			t.Fatal(err)
		}
		if code := e.deleteImage(filename); code != http.StatusOK {
			t.Errorf("filename %q: got %d, want 200", filename, code)
		}
		if _, err := e.store.GetImage(filename); err == nil {
			t.Errorf("image record %q survived", filename)
		}
	}
	e.assertUntouched(t)
	if !pathExists(filepath.Join(e.isoDir, "debian.iso")) {
		t.Error("the ISO directory was emptied")
	}
}

func TestDeleteImageFileRequiresKnownImage(t *testing.T) {
	e := newImageFilesEnv(t)
	cases := []map[string]any{
		{"filename": "../../outside/notes.txt", "is_iso": true},
		{"filename": "missing.iso", "is_iso": true},
		{"filename": "missing.iso", "base_dir": "../../outside/sub", "path": "more.txt"},
		{"filename": "missing.iso", "base_dir": "../../outside"},
		{"filename": "missing.iso", "base_dir": "debian", "is_dir": true},
		{"filename": "missing.iso"},
	}
	for _, body := range cases {
		if code := e.deleteImageFile(body); code != http.StatusNotFound {
			t.Errorf("%v: got %d, want 404", body, code)
		}
	}
	e.assertUntouched(t)
	if !pathExists(filepath.Join(e.isoDir, "debian.iso")) || !pathExists(filepath.Join(e.isoDir, "debian", "vmlinuz")) {
		t.Error("files inside the ISO directory were removed")
	}
}

func TestDeleteImageFileStaysInsideTheImageDirectory(t *testing.T) {
	e := newImageFilesEnv(t)
	cases := []map[string]any{
		{"filename": "debian.iso", "base_dir": "../../outside/sub", "path": "more.txt"},
		{"filename": "debian.iso", "base_dir": "../../outside"},
		{"filename": "debian.iso", "base_dir": "linux/servers/alma", "path": "vmlinuz"},
		{"filename": "debian.iso", "base_dir": "linux/servers/alma", "is_dir": true},
		{"filename": "debian.iso", "base_dir": ".", "is_dir": true},
		{"filename": "debian.iso", "base_dir": "debian", "path": "../other.iso"},
		{"filename": "debian.iso", "base_dir": "debian", "path": "../../../outside/notes.txt"},
		{"filename": "debian.iso", "path": "/etc/hostname"},
	}
	for _, body := range cases {
		if code := e.deleteImageFile(body); code != http.StatusBadRequest {
			t.Errorf("%v: got %d, want 400", body, code)
		}
	}
	e.assertUntouched(t)
	if !pathExists(filepath.Join(e.isoDir, "debian", "vmlinuz")) {
		t.Error("the image's own files were removed by a rejected request")
	}
}

func TestDeleteImageFileDoesNotFollowLinksOutOfTheImageDirectory(t *testing.T) {
	e := newImageFilesEnv(t)
	link := filepath.Join(e.isoDir, "debian", "iso", "link")
	if err := os.Symlink(e.outside, link); err != nil {
		t.Skipf("symbolic links unavailable: %v", err)
	}
	if code := e.deleteImageFile(map[string]any{"filename": "debian.iso", "base_dir": "debian", "path": "iso/link/notes.txt"}); code == http.StatusOK {
		t.Errorf("got %d for a path through a link that leaves the image directory", code)
	}
	e.assertUntouched(t)
	if code := e.deleteImageFile(map[string]any{"filename": "debian.iso", "base_dir": "debian", "path": "iso/link"}); code != http.StatusOK {
		t.Errorf("deleting the link itself: got %d, want 200", code)
	}
	if pathExists(link) {
		t.Error("the link was not removed")
	}
	e.assertUntouched(t)
}

func TestDeleteImageFileKeepsWorkingForTheFileBrowser(t *testing.T) {
	e := newImageFilesEnv(t)

	if code := e.deleteImageFile(map[string]any{"filename": "debian.iso", "base_dir": "debian", "path": "iso/live/filesystem.squashfs", "is_dir": false, "is_iso": false}); code != http.StatusOK {
		t.Fatalf("delete by path: got %d, want 200", code)
	}
	if pathExists(filepath.Join(e.isoDir, "debian", "iso", "live", "filesystem.squashfs")) {
		t.Error("file was not removed")
	}

	if code := e.deleteImageFile(map[string]any{"filename": "linux/servers/rocky.iso", "base_dir": "linux/servers/rocky", "path": "", "is_dir": true, "is_iso": false}); code != http.StatusOK {
		t.Fatalf("delete grouped boot folder: got %d, want 200", code)
	}
	if pathExists(filepath.Join(e.isoDir, "linux", "servers", "rocky", "initrd")) {
		t.Error("grouped boot folder was not emptied")
	}

	if code := e.deleteImageFile(map[string]any{"filename": "debian.iso", "base_dir": "debian", "path": "", "is_dir": true, "is_iso": false}); code != http.StatusOK {
		t.Fatalf("delete boot folder: got %d, want 200", code)
	}
	if pathExists(filepath.Join(e.isoDir, "debian", "vmlinuz")) || pathExists(filepath.Join(e.isoDir, "debian", "iso")) {
		t.Error("boot folder was not emptied")
	}
	if !pathExists(filepath.Join(e.isoDir, "debian", "autoinstall", "preseed.cfg")) {
		t.Error("autoinstall folder was not preserved")
	}
	if image, err := e.store.GetImage("debian.iso"); err != nil || image.BootMethod != "sanboot" {
		t.Errorf("image was not reset to sanboot: %+v %v", image, err)
	}

	if code := e.deleteImageFile(map[string]any{"filename": "debian.iso", "base_dir": "debian", "path": "debian.iso", "is_dir": false, "is_iso": true}); code != http.StatusOK {
		t.Fatalf("delete ISO: got %d, want 200", code)
	}
	if pathExists(filepath.Join(e.isoDir, "debian.iso")) {
		t.Error("ISO was not removed")
	}
	e.assertUntouched(t)
}
