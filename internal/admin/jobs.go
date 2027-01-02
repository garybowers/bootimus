package admin

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bootimus/internal/download"
	"bootimus/internal/jobs"
	"bootimus/internal/models"
)

const (
	jobImageDownload = "image_download"
	jobBootFiles     = "boot_files"
	jobNetbootFiles  = "netboot_files"
	jobToolDownload  = "tool_download"
	jobNodeImage     = "node_image_download"
	jobImportedImage = "imported_image"

	queueImages     = "images"
	queueAssets     = "assets"
	queueExtraction = "extraction"

	stageChecksum    = "checksum"
	stageDownloading = "downloading"
	stageVerifying   = "verifying"
	stageExtracting  = "extracting"
	stageSaving      = "saving"

	simultaneousJobs = 2
	sharedLeftovers  = 24 * time.Hour
)

type jobParameters struct {
	Filename string `json:"filename,omitempty"`
	Name     string `json:"name,omitempty"`
}

func (h *Handler) StartJobs() error {
	for _, queue := range []string{queueImages, queueAssets, queueExtraction} {
		h.Jobs.Limit(queue, simultaneousJobs)
	}
	removeWorkFile := func(job *models.Job) {
		if filepath.Dir(job.WorkPath) == filepath.Clean(h.isoDir) {
			download.RemoveWorkFile(job.WorkPath)
		}
	}
	h.Jobs.Register(jobImageDownload, jobs.Definition{Queue: queueImages, Run: h.runImageDownload, Interrupted: removeWorkFile})
	h.Jobs.Register(jobNetbootFiles, jobs.Definition{Queue: queueAssets, Run: h.runNetbootDownload, Interrupted: removeWorkFile})
	h.Jobs.Register(jobToolDownload, jobs.Definition{Queue: queueAssets, Run: h.runToolDownload})
	h.Jobs.Register(jobNodeImage, jobs.Definition{Queue: queueAssets, Run: h.runNodeImageDownload})
	discardExtraction := func(job *models.Job) {
		if job.WorkPath != "" {
			h.discardPartialExtraction(job.Target, job.WorkPath)
		}
	}
	h.Jobs.Register(jobBootFiles, jobs.Definition{Queue: queueExtraction, Run: h.runExtraction, Interrupted: discardExtraction})
	h.Jobs.Register(jobImportedImage, jobs.Definition{Queue: queueExtraction, Run: h.runImportedImage, Interrupted: discardExtraction})
	if h.Mirrors != nil {
		h.Jobs.AddSource("mirror", MirrorJobs{h.Mirrors})
	}
	if h.DiskImaging != nil {
		h.Jobs.AddSource("disk", DiskImageJobs{h.DiskImaging})
	}
	h.Jobs.AddSource("install", InstallJobs{h.InstallOrders()})
	if err := h.Jobs.Start(); err != nil {
		return err
	}
	h.removeUnusedRevisions()
	download.RemoveLeftovers(h.isoDir, sharedLeftovers)
	if h.toolsManager != nil {
		download.RemoveLeftovers(h.toolsManager.ToolsDir(), 0)
	}
	return nil
}

func (h *Handler) jobsReady(w http.ResponseWriter) bool {
	if h.Jobs == nil {
		h.sendJSON(w, http.StatusServiceUnavailable, Response{Success: false, Error: "Background jobs need a database"})
		return false
	}
	return true
}

func (h *Handler) jobActive(kind, target string) bool {
	if h.Jobs == nil {
		return false
	}
	job, ok := h.Jobs.Latest(kind, target)
	return ok && job.Active()
}

func (h *Handler) runJob(ctx context.Context, request jobs.Request) (jobs.Job, error) {
	job, err := h.Jobs.Submit(request)
	if err != nil && !errors.Is(err, jobs.ErrActive) {
		return job, err
	}
	job, err = h.Jobs.Wait(ctx, job.ID)
	if err != nil {
		return job, err
	}
	if message := jobFailure(job); message != "" {
		return job, errors.New(message)
	}
	return job, nil
}

func jobFailure(job jobs.Job) string {
	switch job.State {
	case jobs.StateFailed:
		return job.Error
	case jobs.StateCancelled:
		return "This was cancelled"
	case jobs.StateInterrupted:
		return "This was interrupted because Bootimus stopped"
	}
	return ""
}

func (h *Handler) jobError(w http.ResponseWriter, err error) {
	status := http.StatusConflict
	switch {
	case errors.Is(err, jobs.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, jobs.ErrStopped):
		status = http.StatusServiceUnavailable
	case errors.Is(err, jobs.ErrStorage):
		status = http.StatusInternalServerError
	}
	h.sendJSON(w, status, Response{Success: false, Error: jobs.Redact(err.Error())})
}

func (h *Handler) ListJobs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}
	if !h.jobsReady(w) {
		return
	}
	list, err := h.Jobs.List()
	if err != nil {
		h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: err.Error()})
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Data: list})
}

func (h *Handler) changeJob(w http.ResponseWriter, r *http.Request, change func(id string) error, message string) {
	if r.Method != http.MethodPost {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}
	if !h.jobsReady(w) {
		return
	}
	id := r.URL.Query().Get("id")
	if id == "" {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Missing id parameter"})
		return
	}
	if err := change(id); err != nil {
		h.jobError(w, err)
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Message: message})
}

func (h *Handler) CancelJob(w http.ResponseWriter, r *http.Request) {
	h.changeJob(w, r, func(id string) error { return h.Jobs.Cancel(id) }, "Cancelling the job")
}

func (h *Handler) RetryJob(w http.ResponseWriter, r *http.Request) {
	h.changeJob(w, r, func(id string) error { return h.Jobs.Retry(id) }, "Job started again")
}

func (h *Handler) DismissJob(w http.ResponseWriter, r *http.Request) {
	h.changeJob(w, r, func(id string) error { return h.Jobs.Dismiss(id) }, "Job removed from the list")
}

func (h *Handler) ClearJobs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}
	if !h.jobsReady(w) {
		return
	}
	cleared, err := h.Jobs.ClearFinished()
	if err != nil {
		h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: err.Error()})
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Message: fmt.Sprintf("%d finished jobs cleared", cleared), Data: map[string]int{"cleared": cleared}})
}

func (h *Handler) runToolDownload(ctx context.Context, run *jobs.Run) error {
	var parameters jobParameters
	if err := run.Decode(&parameters); err != nil {
		return err
	}
	return h.toolsManager.Download(ctx, parameters.Name, func(status string, done, total int64) {
		run.Stage(status)
		run.Progress(done, total)
	})
}

func extractionRequest(filename string) jobs.Request {
	return jobs.Request{Kind: jobBootFiles, Target: filename, Title: filename, Parameters: jobParameters{Filename: filename}}
}

func (h *Handler) runExtraction(ctx context.Context, run *jobs.Run) error {
	var parameters jobParameters
	if err := run.Decode(&parameters); err != nil {
		return err
	}
	return h.extractImageFiles(ctx, run, parameters.Filename)
}

func (h *Handler) bootFilesDir(filename string) string {
	return filepath.Join(h.isoDir, strings.TrimSuffix(filename, filepath.Ext(filename)))
}

func (h *Handler) extractedTree(filename string) string {
	return filepath.Join(h.bootFilesDir(filename), "iso")
}

func (h *Handler) discardPartialExtraction(filename, workPath string) {
	dir := h.bootFilesDir(filename)
	if !insideDir(h.isoDir, dir) {
		return
	}
	for _, name := range []string{"vmlinuz", "initrd"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
			log.Printf("Failed to remove partly extracted %s of %s: %v", name, filename, err)
		}
	}
	if tree := h.extractedTree(filename); workPath == tree {
		if err := os.RemoveAll(tree); err != nil {
			log.Printf("Failed to remove partly extracted files of %s: %v", filename, err)
		}
		os.Remove(dir)
	}
	image, err := h.storage.GetImage(filename)
	if err != nil {
		return
	}
	if image.BootMethod == "kernel" && !image.Unfinished() {
		image.BootMethod = "sanboot"
	}
	image.Extracted = false
	image.KernelPath = ""
	image.InitrdPath = ""
	image.SquashfsPath = ""
	image.ShimPath = ""
	image.NetbootAvailable = false
	image.ExtractedAt = nil
	image.ExtractionError = "The extraction did not finish. Extract the image again."
	if err := h.storage.UpdateImage(filename, image); err != nil {
		log.Printf("Failed to reset %s after an unfinished extraction: %v", filename, err)
	}
}

func insideDir(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}
