package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bootimus/internal/checksums"
	"bootimus/internal/download"
	"bootimus/internal/imagescan"
	"bootimus/internal/jobs"
	"bootimus/internal/models"
	"bootimus/internal/pathsafe"
	"bootimus/internal/uki"
)

const checksumTimeout = 2 * time.Minute

type DownloadProgress struct {
	JobID           string    `json:"job_id"`
	URL             string    `json:"url"`
	Filename        string    `json:"filename"`
	TotalBytes      int64     `json:"total_bytes"`
	DownloadedBytes int64     `json:"downloaded_bytes"`
	Percentage      float64   `json:"percentage"`
	Speed           string    `json:"speed"`
	Status          string    `json:"status"`
	State           string    `json:"state"`
	Error           string    `json:"error,omitempty"`
	StartTime       time.Time `json:"start_time"`
	Verification    string    `json:"verification,omitempty"`
	Checksum        string    `json:"checksum,omitempty"`
}

type imageDownload struct {
	URL              string `json:"url"`
	Filename         string `json:"filename"`
	Description      string `json:"description,omitempty"`
	SHA256           string `json:"sha256,omitempty"`
	ChecksumURL      string `json:"checksum_url,omitempty"`
	CatalogueID      string `json:"catalogue_id,omitempty"`
	CatalogueRelease string `json:"catalogue_release,omitempty"`
}

func isoDownloadFilename(rawURL, requested string) (string, error) {
	if requested == "" {
		filename := filepath.Base(rawURL)
		if !pathsafe.Segment(filename) || !imagescan.IsSupportedFilename(filename) {
			return "", fmt.Errorf("URL must point to an .iso file or a unified kernel image (.efi)")
		}
		return filename, nil
	}
	if !pathsafe.Segment(requested) {
		return "", fmt.Errorf("filename must be a plain file name without directories")
	}
	if !imagescan.IsSupportedFilename(requested) {
		return "", fmt.Errorf("filename must end in .iso or .efi")
	}
	return requested, nil
}

func (h *Handler) DownloadISO(w http.ResponseWriter, r *http.Request) {
	var req imageDownload
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Invalid request"})
		return
	}

	if req.URL == "" {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "URL is required"})
		return
	}

	req.ChecksumURL = checksums.ChecksumURLFor(req.URL, req.ChecksumURL)
	if req.SHA256 != "" {
		sum, err := checksums.NormaliseSHA256(req.SHA256)
		if err != nil {
			h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: err.Error()})
			return
		}
		req.SHA256 = sum
	}

	filename, err := isoDownloadFilename(req.URL, req.Filename)
	if err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: err.Error()})
		return
	}
	req.Filename = filename
	destPath, ok := h.imageFilePath(filename)
	if !ok {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Invalid filename"})
		return
	}

	if !h.jobsReady(w) {
		return
	}
	if !h.jobActive(jobImageDownload, filename) {
		if _, err := os.Stat(destPath); err == nil {
			h.sendJSON(w, http.StatusConflict, Response{
				Success: false,
				Error:   "File already exists",
				Data:    map[string]string{"filename": filename, "reason": "exists"},
			})
			return
		}
	}

	job, err := h.Jobs.Submit(jobs.Request{
		Kind:       jobImageDownload,
		Target:     filename,
		Title:      filename,
		Source:     jobs.Host(req.URL),
		Parameters: req,
	})
	if errors.Is(err, jobs.ErrActive) {
		h.sendJSON(w, http.StatusConflict, Response{
			Success: false,
			Error:   "Download already in progress",
			Data:    map[string]string{"filename": filename, "reason": "in_progress", "job_id": job.ID},
		})
		return
	}
	if err != nil {
		h.jobError(w, err)
		return
	}

	h.sendJSON(w, http.StatusAccepted, Response{
		Success: true,
		Message: "Download started",
		Data: map[string]string{
			"filename": filename,
			"url":      req.URL,
			"job_id":   job.ID,
		},
	})
}

func resolveExpectedChecksum(ctx context.Context, req imageDownload) (string, string, error) {
	if req.SHA256 != "" {
		return req.SHA256, "request", nil
	}
	ctx, cancel := context.WithTimeout(ctx, checksumTimeout)
	defer cancel()
	if req.ChecksumURL != "" {
		sum, err := checksums.FetchChecksum(ctx, req.ChecksumURL, req.Filename)
		if err != nil {
			log.Printf("Checksum for %s not available from %s: %s", req.Filename, jobs.Redact(req.ChecksumURL), jobs.Redact(err.Error()))
			if checksums.IsChecksumMissing(err) && strings.HasPrefix(strings.ToLower(req.ChecksumURL), "https://") {
				return "", "", nil
			}
			return "", "", fmt.Errorf("the checksum could not be fetched, so the image was not downloaded: %s", jobs.Redact(err.Error()))
		}
		return sum, jobs.Redact(req.ChecksumURL), nil
	}
	if req.CatalogueID == "" {
		return "", "", nil
	}
	sum, source, err := checksums.DiscoverChecksum(ctx, req.URL, req.Filename)
	if err != nil {
		log.Printf("No published checksum found next to %s: %s", jobs.Redact(req.URL), jobs.Redact(err.Error()))
		return "", "", nil
	}
	return sum, jobs.Redact(source), nil
}

func (h *Handler) runImageDownload(ctx context.Context, run *jobs.Run) error {
	var req imageDownload
	if err := run.Decode(&req); err != nil {
		return err
	}
	run.Detail("url", jobs.Redact(req.URL))
	destPath, ok := h.imageFilePath(req.Filename)
	if !ok {
		return errors.New("invalid filename")
	}
	if _, err := os.Lstat(destPath); err == nil {
		return download.ErrExists
	}

	run.Stage(stageChecksum)
	expected, checksumSource, err := resolveExpectedChecksum(ctx, req)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	run.Detail("verification", "unverified")
	if expected != "" {
		log.Printf("Verifying %s against SHA-256 from %s", req.Filename, checksumSource)
		run.Detail("verification", "pending")
		run.Detail("checksum", expected)
	}

	run.Stage(stageDownloading)
	log.Printf("Starting ISO download: %s from %s", req.Filename, jobs.Redact(req.URL))
	workFile := download.WorkFile(h.isoDir)
	if err := run.WorkPath(workFile); err != nil {
		return err
	}
	defer download.RemoveWorkFile(workFile)
	result, err := download.ToFile(ctx, req.URL, workFile, download.Options{StallTimeout: h.stallTimeout, Progress: run.Progress})
	if err != nil {
		return err
	}

	run.Stage(stageVerifying)
	if expected != "" && result.SHA256 != expected {
		run.Detail("verification", "mismatch")
		return fmt.Errorf("SHA-256 mismatch: expected %s but the download hashed to %s; the file has been removed", expected, result.SHA256)
	}
	if expected != "" {
		run.Detail("verification", "verified")
	}

	syncFile := models.SyncFile{Name: strings.TrimSuffix(req.Filename, filepath.Ext(req.Filename)), Filename: req.Filename, Size: result.Bytes}
	if strings.EqualFold(filepath.Ext(req.Filename), ".efi") {
		img, err := uki.Inspect(workFile)
		if err != nil {
			log.Printf("Downloaded %s is not a unified kernel image: %v", req.Filename, err)
			return errors.New("not a unified kernel image")
		}
		syncFile.BootMethod = imagescan.BootMethodUKI
		syncFile.BootParams = img.Cmdline
	}

	run.Stage(stageSaving)
	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return err
	}
	if err := download.Commit(workFile, destPath); err != nil {
		return err
	}
	log.Printf("Completed ISO download: %s (%d bytes)", req.Filename, result.Bytes)
	if err := h.registerDownload(req, syncFile, result.SHA256, expected != ""); err != nil {
		return fmt.Errorf("the file was saved but could not be added to the library: %w", err)
	}
	return h.continueImportedImage(req.Filename)
}

func (h *Handler) registerDownload(req imageDownload, file models.SyncFile, checksum string, verified bool) error {
	if err := h.storage.SyncImages([]models.SyncFile{file}); err != nil {
		return err
	}
	image, err := h.storage.GetImage(req.Filename)
	if err != nil {
		return err
	}
	now := time.Now()
	image.Checksum = checksum
	image.ChecksumVerified = verified
	image.ChecksumCheckedAt = &now
	image.CatalogueID = req.CatalogueID
	image.CatalogueRelease = req.CatalogueRelease
	image.UpdateAvailable = false
	image.UpdateVersion = ""
	image.UpdateFilename = ""
	image.UpdateURL = ""
	if source, err := models.SourceAddress(req.URL); err == nil {
		image.SourceURL = source
	}
	if image.Pending != nil {
		image.Pending.SHA256, image.Pending.Missing, image.Pending.Requested = "", false, false
		image.SettlePending()
	}
	if req.Description != "" {
		image.Description = req.Description
	}
	if file.BootMethod == "" {
		h.detectAndSetDistro(image)
	}
	return h.storage.UpdateImage(req.Filename, image)
}

func downloadProgress(job jobs.Job) DownloadProgress {
	progress := DownloadProgress{
		JobID:           job.ID,
		URL:             job.Details["url"],
		Filename:        job.Target,
		TotalBytes:      job.BytesTotal,
		DownloadedBytes: job.BytesDone,
		Percentage:      job.Percent,
		Status:          "downloading",
		State:           job.State,
		StartTime:       job.CreatedAt,
		Verification:    job.Details["verification"],
		Checksum:        job.Details["checksum"],
	}
	if job.StartedAt != nil {
		progress.StartTime = *job.StartedAt
	}
	if job.BytesPerSecond > 0 {
		progress.Speed = formatBytes(job.BytesPerSecond) + "/s"
	}
	if job.State == jobs.StateSucceeded {
		progress.Status = "completed"
	} else if message := jobFailure(job); message != "" {
		progress.Status, progress.Error = "error", message
	}
	return progress
}

func (h *Handler) GetDownloadProgress(w http.ResponseWriter, r *http.Request) {
	filename := r.URL.Query().Get("filename")
	if filename == "" {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Filename required"})
		return
	}
	if !h.jobsReady(w) {
		return
	}
	job, ok := h.Jobs.Latest(jobImageDownload, filename)
	if !ok {
		h.sendJSON(w, http.StatusNotFound, Response{Success: false, Error: "Download not found"})
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Data: downloadProgress(job)})
}

func (h *Handler) ListDownloads(w http.ResponseWriter, r *http.Request) {
	if !h.jobsReady(w) {
		return
	}
	list, err := h.Jobs.ListKind(jobImageDownload)
	if err != nil {
		h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: err.Error()})
		return
	}
	downloads := make([]DownloadProgress, 0, len(list))
	for _, job := range list {
		downloads = append(downloads, downloadProgress(job))
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Data: downloads})
}
