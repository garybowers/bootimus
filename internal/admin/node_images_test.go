package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bootimus/internal/jobs"
	"bootimus/internal/kubernetes/factorytest"
	"bootimus/internal/models"
	"bootimus/internal/storage/storagetest"
)

func (h *Handler) importForTest(t *testing.T, body string) (jobs.Job, uint) {
	t.Helper()
	w := httptest.NewRecorder()
	h.ImportNodeImage(w, httptest.NewRequest(http.MethodPost, "/api/node-images/import", strings.NewReader(body)))
	var answer struct {
		Data struct {
			Image struct{ ID uint }
			JobID string `json:"job_id"`
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil || w.Code != http.StatusAccepted {
		t.Fatalf("import answered %d %s", w.Code, w.Body)
	}
	return h.waitForJob(t, answer.Data.JobID), answer.Data.Image.ID
}

func (h *Handler) waitForJob(t *testing.T, id string) jobs.Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	job, err := h.Jobs.Wait(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func (h *Handler) retryForTest(t *testing.T, id string) jobs.Job {
	t.Helper()
	if err := h.Jobs.Retry(id); err != nil {
		t.Fatal(err)
	}
	return h.waitForJob(t, id)
}

func TestRetryAfterARestartNeedsTheLinkOnlyWhenItWasNotKept(t *testing.T) {
	store := storagetest.New(t)
	factory := factorytest.New(t)
	h := newJobsHandler(t, store)
	restart := func() {
		t.Helper()
		previous := h
		previous.Jobs.Stop()
		h = newJobsHandler(t, store)
		h.dataDir = previous.dataDir
	}

	factory.Truncate(true)
	open, openID := h.importForTest(t, fmt.Sprintf(`{"url":%q}`, factory.Link("v1.15.0", "amd64")))
	factory.RequireLogin(true)
	locked, lockedID := h.importForTest(t, fmt.Sprintf(`{"url":"%s?token=%s"}`, factory.Link("v1.15.0", "amd64"), factorytest.LinkToken))
	if open.State != jobs.StateFailed || locked.State != jobs.StateFailed || openID == lockedID {
		t.Fatalf("jobs = %+v, %+v", open, locked)
	}
	factory.Truncate(false)
	restart()

	if job := h.retryForTest(t, locked.ID); job.State != jobs.StateFailed || !strings.Contains(job.Error, "paste the link again") {
		t.Fatalf("a retry without the link ended %+v", job)
	}
	factory.RequireLogin(false)
	if job := h.retryForTest(t, open.ID); job.State != jobs.StateSucceeded {
		t.Fatalf("a retry of an open link ended %+v", job)
	}

	factory.Truncate(true)
	update, _ := h.importForTest(t, fmt.Sprintf(`{"url":%q,"id":%d}`, factory.Link("v1.16.0", "amd64"), openID))
	factory.Truncate(false)
	restart()
	if job := h.retryForTest(t, update.ID); job.State != jobs.StateFailed || !strings.Contains(job.Error, "paste the link again") {
		t.Fatalf("a retried update ended %+v", job)
	}
	if image, err := store.GetNodeImage(openID); err != nil || image.Version != "v1.15.0" || !image.Downloaded {
		t.Fatalf("image = %+v, %v", image, err)
	}
}

func TestRetryInTheSameSessionStillKnowsTheLink(t *testing.T) {
	store := storagetest.New(t)
	factory := factorytest.New(t)
	factory.RequireLogin(true)
	factory.Truncate(true)
	h := newJobsHandler(t, store)
	job, id := h.importForTest(t, fmt.Sprintf(`{"url":"%s?token=%s"}`, factory.Link("v1.15.0", "amd64"), factorytest.LinkToken))
	factory.Truncate(false)
	if job = h.retryForTest(t, job.ID); job.State != jobs.StateSucceeded {
		t.Fatalf("job = %+v", job)
	}
	if h.nodeImages.latest(id).Link != "" {
		t.Error("the link is still held after the download")
	}
}

func TestStartRemovesOnlyUnusedNodeImageFiles(t *testing.T) {
	store := storagetest.New(t)
	h := newJobsHandler(t, store)
	used, unused, busy := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)
	if err := store.CreateNodeImage(&models.NodeImage{Name: "one", Provider: models.ProviderTalos, Revision: used, Downloaded: true}); err != nil {
		t.Fatal(err)
	}
	writeBootFiles(t, h.nodeImageRoot(), used+"/vmlinuz", unused+"/vmlinuz", busy+"/vmlinuz", "talos/v1.10.5/abc/vmlinuz", "flatcar/current/stable/vmlinuz", "notes/readme")
	defer h.nodeImages.begin(busy)()
	if err := h.StartJobs(); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{used: true, busy: true, unused: false, "talos/v1.10.5/abc": true, "flatcar/current/stable": true, "notes": true} {
		if exists(filepath.Join(h.nodeImageRoot(), name)) != want {
			t.Errorf("%s present = %v", name, !want)
		}
	}
}

func TestRemovingTheEarlierLayoutStaysInsideTheFolder(t *testing.T) {
	store := storagetest.New(t)
	h := newJobsHandler(t, store)
	writeBootFiles(t, h.dataDir, "vmlinuz", "initramfs.xz", "node-images/talos/v1.10.5/other/vmlinuz")
	for _, reference := range []string{"../../..", "."} {
		h.removeEarlierLayout(&models.NodeImage{Provider: models.ProviderTalos, Version: "v1.10.5", ImageRef: reference})
	}
	for _, name := range []string{"vmlinuz", "initramfs.xz", "node-images/talos/v1.10.5/other/vmlinuz"} {
		if _, err := os.Stat(filepath.Join(h.dataDir, name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestNodeImageDownloadCanBeCancelled(t *testing.T) {
	store := storagetest.New(t)
	factory := factorytest.New(t)
	factory.Hold()
	h := newJobsHandler(t, store)
	w := httptest.NewRecorder()
	h.ImportNodeImage(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(fmt.Sprintf(`{"url":%q}`, factory.Link("v1.15.0", "amd64")))))
	job, ok := h.Jobs.Latest(jobNodeImage, "1")
	if !ok || w.Code != http.StatusAccepted {
		t.Fatalf("no job after %d %s", w.Code, w.Body)
	}
	if err := h.Jobs.Cancel(job.ID); err != nil {
		t.Fatal(err)
	}
	if job = h.waitForJob(t, job.ID); job.State != jobs.StateCancelled {
		t.Fatalf("job = %+v", job)
	}
	if entries, _ := os.ReadDir(h.nodeImageRoot()); len(entries) != 0 {
		t.Errorf("files left behind: %v", entries)
	}
}
