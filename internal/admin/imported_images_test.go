package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bootimus/internal/jobs"
	"bootimus/internal/models"
	"bootimus/internal/storage/storagetest"

	"github.com/kdomanski/iso9660"
)

const importedParams = "console=ttyS0 imported"

func demoISO(t *testing.T) ([]byte, string) {
	t.Helper()
	w, err := iso9660.NewWriter()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Cleanup()
	for path, content := range map[string]string{"/live/vmlinuz": "kernel", "/live/initrd.img": "initrd", "/live/filesystem.squashfs": "root", "/.disk/info": "Kali GNU/Linux Rolling"} {
		if err := w.AddFile(strings.NewReader(content), path); err != nil {
			t.Fatal(err)
		}
	}
	var iso bytes.Buffer
	if err := w.WriteTo(&iso, "DEMO"); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(iso.Bytes())
	return iso.Bytes(), hex.EncodeToString(sum[:])
}

func waitingImage(t *testing.T, h *Handler, filename, source, sum string) {
	t.Helper()
	image := &models.Image{Name: "Demo", Filename: filename, Enabled: true, Distro: "custom", BootMethod: "kernel", BootParams: importedParams, SourceURL: source,
		Pending: &models.PendingImage{SHA256: sum, Missing: true, Extract: true}}
	if err := h.storage.CreateImage(image); err != nil {
		t.Fatal(err)
	}
	image.Enabled = false
	if err := h.storage.UpdateImage(filename, image); err != nil {
		t.Fatal(err)
	}
}

func (h *Handler) prepare(t *testing.T, body string) (int, map[string]interface{}) {
	t.Helper()
	w := httptest.NewRecorder()
	h.PrepareImages(w, httptest.NewRequest(http.MethodPost, "/api/images/prepare", strings.NewReader(body)))
	var answer map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	return w.Code, answer
}

func (h *Handler) settled(t *testing.T, kind, filename string) jobs.Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		if job, ok := h.Jobs.Latest(kind, filename); ok {
			job, err := h.Jobs.Wait(ctx, job.ID)
			if err != nil {
				t.Fatal(err)
			}
			return job
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no %s job for %s", kind, filename)
	return jobs.Job{}
}

func (h *Handler) stored(t *testing.T, filename string) *models.Image {
	t.Helper()
	image, err := h.storage.GetImage(filename)
	if err != nil {
		t.Fatal(err)
	}
	return image
}

func assertReady(t *testing.T, h *Handler, filename, sum string) {
	t.Helper()
	image := h.stored(t, filename)
	if image.Pending != nil || !image.Extracted || image.BootParams != importedParams || image.Distro != "custom" || image.BootMethod != "kernel" || image.Enabled {
		t.Errorf("image = %+v, pending %+v", image, image.Pending)
	}
	if image.Checksum != sum || !image.ChecksumVerified {
		t.Errorf("checksum = %s, verified %v", image.Checksum, image.ChecksumVerified)
	}
	if !fileExistsOnDisk(image.KernelPath) {
		t.Errorf("no kernel at %s", image.KernelPath)
	}
}

func serveISO(t *testing.T, iso []byte) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(iso) }))
	t.Cleanup(server.Close)
	return server.URL
}

func TestMissingISOIsDownloadedCheckedAndExtracted(t *testing.T) {
	h := newJobsHandler(t, storagetest.New(t))
	iso, sum := demoISO(t)
	const filename = "linux/demo.iso"
	waitingImage(t, h, filename, serveISO(t, iso)+"/demo.iso", sum)
	if code, answer := h.prepare(t, `{"filename":"linux/demo.iso"}`); code != http.StatusAccepted {
		t.Fatalf("status %d: %v", code, answer)
	}
	if job := h.settled(t, jobImageDownload, filename); job.State != jobs.StateSucceeded {
		t.Fatalf("download: %+v", job)
	}
	if job := h.settled(t, jobImportedImage, filename); job.State != jobs.StateSucceeded {
		t.Fatalf("extraction: %+v", job)
	}
	assertReady(t, h, filename, sum)
}

func TestCopiedISOIsCheckedBeforeItIsUsed(t *testing.T) {
	h := newJobsHandler(t, storagetest.New(t))
	iso, sum := demoISO(t)
	path := filepath.Join(h.isoDir, "demo.iso")
	waitingImage(t, h, "demo.iso", "", sum)
	if code, answer := h.prepare(t, `{"filename":"demo.iso"}`); code != http.StatusBadRequest || !strings.Contains(answer["error"].(string), "no download address") {
		t.Fatalf("status %d: %v", code, answer)
	}

	other := append(bytes.Clone(iso), make([]byte, 2048)...)
	if err := os.WriteFile(path, other, 0o644); err != nil {
		t.Fatal(err)
	}
	h.prepare(t, `{"filename":"demo.iso"}`)
	job := h.settled(t, jobImportedImage, "demo.iso")
	if job.State != jobs.StateFailed || job.Details["verification"] != "mismatch" || h.stored(t, "demo.iso").Pending == nil || h.stored(t, "demo.iso").Extracted {
		t.Fatalf("a different file was accepted: %+v", job)
	}
	h.prepare(t, `{"filename":"demo.iso","accept_different":true}`)
	if job := h.settled(t, jobImportedImage, "demo.iso"); job.State != jobs.StateSucceeded {
		t.Fatalf("extraction: %+v", job)
	}
	image := h.stored(t, "demo.iso")
	if image.Pending != nil || !image.Extracted || image.ChecksumVerified || image.Checksum == sum || image.BootParams != importedParams {
		t.Errorf("image = %+v", image)
	}
	if code, _ := h.prepare(t, `{"filename":"demo.iso"}`); code != http.StatusBadRequest {
		t.Errorf("a finished image was prepared again: %d", code)
	}
}

func TestDifferentDownloadIsNotKept(t *testing.T) {
	h := newJobsHandler(t, storagetest.New(t))
	iso, sum := demoISO(t)
	waitingImage(t, h, "demo.iso", serveISO(t, iso)+"/old.iso", strings.Repeat("ab", 32))
	h.prepare(t, `{"filename":"demo.iso"}`)
	if job := h.settled(t, jobImageDownload, "demo.iso"); job.State != jobs.StateFailed || job.Details["verification"] != "mismatch" {
		t.Fatalf("job = %+v", job)
	}
	if h.imagePresent("demo.iso") || h.stored(t, "demo.iso").Pending == nil {
		t.Error("the wrong file was kept")
	}
	address := serveISO(t, iso) + "/new.iso"
	h.prepare(t, `{"filename":"demo.iso","accept_different":true,"url":"`+address+`"}`)
	if job := h.settled(t, jobImageDownload, "demo.iso"); job.State != jobs.StateSucceeded {
		t.Fatalf("job = %+v", job)
	}
	h.settled(t, jobImportedImage, "demo.iso")
	image := h.stored(t, "demo.iso")
	if image.SourceURL != address || image.Checksum != sum || image.Pending != nil || !image.Extracted {
		t.Errorf("image = %+v", image)
	}
}

func TestPrepareAllAndRequestedImages(t *testing.T) {
	h := newJobsHandler(t, storagetest.New(t))
	iso, sum := demoISO(t)
	address := serveISO(t, iso)
	waitingImage(t, h, "one.iso", address+"/one.iso", sum)
	waitingImage(t, h, "two.iso", "", sum)
	code, answer := h.prepare(t, `{"all":true}`)
	data, _ := answer["data"].(map[string]interface{})
	if code != http.StatusAccepted || data["started"] != 1.0 || len(data["without_address"].([]interface{})) != 1 {
		t.Fatalf("status %d: %v", code, answer)
	}
	h.settled(t, jobImageDownload, "one.iso")
	h.settled(t, jobImportedImage, "one.iso")
	assertReady(t, h, "one.iso", sum)

	waitingImage(t, h, "three.iso", address+"/three.iso", sum)
	three := h.stored(t, "three.iso")
	three.Pending.Requested = true
	if err := h.storage.UpdateImage("three.iso", three); err != nil {
		t.Fatal(err)
	}
	h.startRequestedImages()
	h.settled(t, jobImageDownload, "three.iso")
	h.settled(t, jobImportedImage, "three.iso")
	assertReady(t, h, "three.iso", sum)
	for _, body := range []string{`{}`, `{"all":true,"filename":"one.iso"}`, `[]`, `{"filename":"two.iso","url":"file:///etc/passwd"}`} {
		if code, _ := h.prepare(t, body); code != http.StatusBadRequest {
			t.Errorf("%s: status %d", body, code)
		}
	}
}

func TestUploadFinishesAWaitingImage(t *testing.T) {
	h := newJobsHandler(t, storagetest.New(t))
	iso, sum := demoISO(t)
	waitingImage(t, h, "demo.iso", "", sum)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	form.WriteField("public", "true")
	part, err := form.CreateFormFile("file", "demo.iso")
	if err != nil {
		t.Fatal(err)
	}
	part.Write(iso)
	form.Close()
	request := httptest.NewRequest(http.MethodPost, "/api/images/upload", &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	w := httptest.NewRecorder()
	h.UploadImage(w, request)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	h.settled(t, jobImportedImage, "demo.iso")
	assertReady(t, h, "demo.iso", sum)
	if h.stored(t, "demo.iso").Public {
		t.Error("the upload made the image public")
	}
}

func TestScanKeepsImagesThatWaitForTheirISO(t *testing.T) {
	h := newJobsHandler(t, storagetest.New(t))
	waitingImage(t, h, "demo.iso", "", "")
	if err := h.storage.CreateImage(&models.Image{Name: "Gone", Filename: "gone.iso"}); err != nil {
		t.Fatal(err)
	}
	h.ScanImages(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/scan", nil))
	if image := h.stored(t, "demo.iso"); image.Pending == nil {
		t.Error("the waiting image was changed")
	}
	if _, err := h.storage.GetImage("gone.iso"); err == nil {
		t.Error("an image without a file was kept")
	}
	w := httptest.NewRecorder()
	h.ListImages(w, httptest.NewRequest(http.MethodGet, "/api/images", nil))
	if want := filepath.Join(h.isoDir, "demo.iso"); !strings.Contains(w.Body.String(), want) {
		t.Errorf("the answer does not name %s: %s", want, w.Body)
	}
}

func TestUnfinishedExtractionKeepsTheImportedSettings(t *testing.T) {
	h := newJobsHandler(t, storagetest.New(t))
	waitingImage(t, h, "demo.iso", "", "")
	h.discardPartialExtraction("demo.iso", h.extractedTree("demo.iso"))
	if image := h.stored(t, "demo.iso"); image.BootMethod != "kernel" || image.BootParams != importedParams || image.Pending == nil {
		t.Errorf("image = %+v", image)
	}
}

func TestImportedSettingsReplaceTheDetectedOnes(t *testing.T) {
	for name, test := range map[string]struct {
		pending       *models.PendingImage
		required      bool
		params        string
		netboot, kept bool
	}{
		"ordinary extraction":  {params: "detected"},
		"only the check":       {pending: &models.PendingImage{SHA256: "ab"}, params: "detected", kept: true},
		"imported":             {pending: &models.PendingImage{Extract: true}, required: true, params: importedParams},
		"with netboot files":   {pending: &models.PendingImage{Extract: true, Netboot: true}, required: true, params: importedParams, netboot: true},
		"netboot not required": {pending: &models.PendingImage{Extract: true, Netboot: true}, params: importedParams},
	} {
		image := &models.Image{BootMethod: "kernel", BootParams: "detected", Distro: "debian", NetbootRequired: test.required, Pending: test.pending}
		netboot := keepImportedSettings(image, models.Image{BootMethod: "nfs", BootParams: importedParams})
		if netboot != test.netboot || image.BootParams != test.params || (image.Pending != nil) != test.kept || image.Distro != "debian" {
			t.Errorf("%s: netboot %v, image %+v", name, netboot, image)
		}
		if changed := test.params == importedParams; (image.BootMethod == "nfs") != changed {
			t.Errorf("%s: boot method %s", name, image.BootMethod)
		}
	}
}
