package admin

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bootimus/internal/jobs"
	"bootimus/internal/models"
	"bootimus/internal/storage"
	"bootimus/internal/storage/storagetest"
)

func newJobsHandler(t *testing.T, store storage.Storage) *Handler {
	t.Helper()
	h := NewHandler(store, t.TempDir(), t.TempDir(), "", "", nil, nil, "", nil, false, 0, "", 0, nil, false, nil)
	h.Jobs = jobs.New(store)
	if err := h.StartJobs(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Jobs.Stop)
	return h
}

func (h *Handler) finishDownload(t *testing.T, req imageDownload) DownloadProgress {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	job, err := h.Jobs.Submit(jobs.Request{Kind: jobImageDownload, Target: req.Filename, Title: req.Filename, Parameters: req})
	if err != nil {
		t.Fatal(err)
	}
	if job, err = h.Jobs.Wait(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	return downloadProgress(job)
}

func writeBootFiles(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("boot"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestInterruptedExtractionIsNotTreatedAsExtracted(t *testing.T) {
	for name, repeated := range map[string]bool{"first extraction": false, "extracted before": true} {
		t.Run(name, func(t *testing.T) {
			store := storagetest.New(t)
			h := newJobsHandler(t, store)
			if err := store.CreateImage(&models.Image{Name: "demo", Filename: "demo.iso", Extracted: repeated, BootMethod: "kernel", KernelPath: "/k"}); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(h.isoDir, "demo")
			writeBootFiles(t, dir, "vmlinuz", "initrd", "iso/casper/filesystem.squashfs", "autoinstall/user-data")
			writeBootFiles(t, h.isoDir, "demo.iso")
			work := filepath.Join(dir, "iso")
			if repeated {
				work = dir
			}
			now := time.Now()
			if err := store.CreateJob(&models.Job{Kind: jobBootFiles, Target: "demo.iso", Title: "demo.iso", State: jobs.StateRunning, StartedAt: &now, WorkPath: work}); err != nil {
				t.Fatal(err)
			}
			if err := h.StartJobs(); err != nil {
				t.Fatal(err)
			}
			h.detectManualExtractions()
			image, err := store.GetImage("demo.iso")
			if err != nil {
				t.Fatal(err)
			}
			if image.Extracted || image.BootMethod != "sanboot" || image.ExtractionError == "" {
				t.Errorf("image = %+v", image)
			}
			if exists(filepath.Join(dir, "vmlinuz")) || exists(filepath.Join(dir, "initrd")) {
				t.Error("the unfinished kernel or initrd is still there")
			}
			if exists(filepath.Join(dir, "iso")) != repeated {
				t.Errorf("extracted tree present = %v", !repeated)
			}
			if !exists(filepath.Join(dir, "autoinstall/user-data")) || !exists(filepath.Join(h.isoDir, "demo.iso")) {
				t.Error("files that belong to the user were removed")
			}
		})
	}
}

func TestInterruptedJobsCannotRemoveFilesElsewhere(t *testing.T) {
	store := storagetest.New(t)
	h := newJobsHandler(t, store)
	outside := t.TempDir()
	writeBootFiles(t, outside, "vmlinuz", "initrd", ".bootimus-0011223344556677.partial")
	writeBootFiles(t, h.isoDir, "mine.iso")
	target, err := filepath.Rel(h.isoDir, outside+".iso")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, row := range []models.Job{
		{Kind: jobBootFiles, Target: target, WorkPath: outside},
		{Kind: jobImageDownload, Target: "a.iso", WorkPath: filepath.Join(outside, ".bootimus-0011223344556677.partial")},
		{Kind: jobImageDownload, Target: "mine.iso", WorkPath: filepath.Join(h.isoDir, "mine.iso")},
	} {
		row.State, row.StartedAt = jobs.StateRunning, &now
		if err := store.CreateJob(&row); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.StartJobs(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(outside, "vmlinuz"), filepath.Join(outside, "initrd"), filepath.Join(outside, ".bootimus-0011223344556677.partial"), filepath.Join(h.isoDir, "mine.iso")} {
		if !exists(path) {
			t.Errorf("%s was removed", path)
		}
	}
}

func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	compressed := gzip.NewWriter(&buffer)
	archive := tar.NewWriter(compressed)
	for name, content := range files {
		if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestNetbootDownloadKeepsItsResponse(t *testing.T) {
	body := tarball(t, map[string]string{"pxe/linux": "kernel", "pxe/initrd.gz": "initrd", "../escape": "no"})
	short := false
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if short {
			w.Header().Set("Content-Length", "100000")
		}
		w.Write(body)
	}))
	defer origin.Close()
	store := storagetest.New(t)
	h := newJobsHandler(t, store)
	if err := store.CreateImage(&models.Image{Name: "demo", Filename: "demo.iso", NetbootRequired: true, NetbootURL: origin.URL + "/netboot.tar.gz"}); err != nil {
		t.Fatal(err)
	}
	call := func() (int, string) {
		w := httptest.NewRecorder()
		h.DownloadNetboot(w, httptest.NewRequest(http.MethodPost, "/api/images/netboot/download?filename=demo.iso", nil))
		return w.Code, w.Body.String()
	}
	short = true
	if code, body := call(); code != http.StatusInternalServerError || !strings.Contains(body, "incomplete") {
		t.Fatalf("short body answered %d %s", code, body)
	}
	if image, _ := store.GetImage("demo.iso"); image.NetbootAvailable {
		t.Fatal("netboot files are marked available after a short download")
	}
	short = false
	code, answer := call()
	if code != http.StatusOK || !strings.Contains(answer, `"files_extracted":2`) || !strings.Contains(answer, `"netboot_available":true`) {
		t.Fatalf("answered %d %s", code, answer)
	}
	for name, want := range map[string]string{"vmlinuz": "kernel", "initrd": "initrd"} {
		if got, err := os.ReadFile(filepath.Join(h.isoDir, "demo", name)); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v", name, got, err)
		}
	}
	if exists(filepath.Join(h.isoDir, "escape")) {
		t.Error("the archive wrote outside its directory")
	}
	if image, _ := store.GetImage("demo.iso"); !image.NetbootAvailable {
		t.Error("the image is not marked as having netboot files")
	}
	if job, ok := h.Jobs.Latest(jobNetbootFiles, "demo.iso"); !ok || job.State != jobs.StateSucceeded {
		t.Errorf("job = %+v", job)
	}
}

func TestExtractionRunsAsAJob(t *testing.T) {
	store := storagetest.New(t)
	h := newJobsHandler(t, store)
	if err := store.CreateImage(&models.Image{Name: "demo", Filename: "demo.iso"}); err != nil {
		t.Fatal(err)
	}
	writeBootFiles(t, h.isoDir, "demo.iso")
	w := httptest.NewRecorder()
	h.ExtractImage(w, httptest.NewRequest(http.MethodPost, "/api/images/extract?filename=demo.iso", nil))
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "Failed to extract boot files") {
		t.Fatalf("answered %d %s", w.Code, w.Body)
	}
	job, ok := h.Jobs.Latest(jobBootFiles, "demo.iso")
	if !ok || job.State != jobs.StateFailed || !job.CanRetry {
		t.Fatalf("job = %+v", job)
	}
}

func TestNetbootDownloadChecksThePublishedChecksum(t *testing.T) {
	body := tarball(t, map[string]string{"pxe/linux": "kernel", "pxe/initrd.gz": "initrd"})
	sums := ""
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/current/images/SHA256SUMS":
			if sums == "" {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			w.Write([]byte(sums))
		default:
			w.Write(body)
		}
	}))
	defer origin.Close()
	store := storagetest.New(t)
	h := newJobsHandler(t, store)
	if err := store.CreateImage(&models.Image{Name: "demo", Filename: "demo.iso", NetbootRequired: true, NetbootURL: origin.URL + "/current/images/netboot/netboot.tar.gz"}); err != nil {
		t.Fatal(err)
	}
	wrong := strings.Repeat("0", 64) + "  ./netboot/netboot.tar.gz\n"
	right := fmt.Sprintf("%x  ./netboot/netboot.tar.gz\n", sha256.Sum256(body))
	for _, step := range []struct {
		sums, want string
		code       int
	}{
		{"", "checksum", http.StatusInternalServerError},
		{wrong, "SHA-256 mismatch", http.StatusInternalServerError},
		{right, `"netboot_available":true`, http.StatusOK},
	} {
		sums = step.sums
		w := httptest.NewRecorder()
		h.DownloadNetboot(w, httptest.NewRequest(http.MethodPost, "/api/images/netboot/download?filename=demo.iso", nil))
		if w.Code != step.code || !strings.Contains(w.Body.String(), step.want) {
			t.Fatalf("with sums %q: %d %s", step.sums, w.Code, w.Body.String())
		}
	}
	if got := secureNetbootURL("http://ftp.debian.org/debian/dists/trixie/x"); got != "https://deb.debian.org/debian/dists/trixie/x" {
		t.Fatalf("stored address became %s", got)
	}
}

func TestAnswerFileIsNotStagedThroughALink(t *testing.T) {
	store := storagetest.New(t)
	h := newJobsHandler(t, store)
	share, outside := t.TempDir(), filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(outside, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(share, "AutoUnattend.xml")); err != nil {
		t.Fatal(err)
	}
	image := &models.Image{Name: "win", Filename: "win.iso", AutoInstallEnabled: true, AutoInstallScript: "<unattend/>"}
	if _, err := h.stageWindowsAutoInstall(share, image); err == nil {
		t.Error("the answer file was written through a link")
	}
	if got, _ := os.ReadFile(outside); string(got) != "original" {
		t.Errorf("the linked file now holds %q", got)
	}
}
