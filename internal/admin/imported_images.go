package admin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	"bootimus/internal/jobs"
	"bootimus/internal/models"
)

const requestedImagesInterval = 15 * time.Second

var (
	errNotWaiting = errors.New("this image is not waiting for its ISO")
	errNoAddress  = errors.New("there is no download address for this ISO; enter one, or copy the file into the ISO folder")
)

type importedImage struct {
	Filename        string `json:"filename"`
	AcceptDifferent bool   `json:"accept_different,omitempty"`
}

func (h *Handler) imagePresent(filename string) bool {
	path, ok := h.imageFilePath(filename)
	return ok && fileExistsOnDisk(path)
}

func (h *Handler) showWantedPaths(images []*models.Image) {
	for _, image := range images {
		if image.Pending == nil || h.imagePresent(image.Filename) {
			continue
		}
		if path, ok := h.imageFilePath(image.Filename); ok {
			image.WantedPath = path
		}
	}
}

func (h *Handler) PrepareImages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}
	var req struct {
		Filename        string `json:"filename"`
		URL             string `json:"url"`
		AcceptDifferent bool   `json:"accept_different"`
		All             bool   `json:"all"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || (req.Filename == "") != req.All {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Send the filename of one image, or all"})
		return
	}
	if !h.jobsReady(w) {
		return
	}
	if req.All {
		h.prepareAllImages(w)
		return
	}
	image, err := h.storage.GetImage(req.Filename)
	if err != nil {
		h.sendJSON(w, http.StatusNotFound, Response{Success: false, Error: "Image not found"})
		return
	}
	job, err := h.prepareImage(image, req.URL, req.AcceptDifferent)
	switch {
	case errors.Is(err, jobs.ErrActive):
		h.sendJSON(w, http.StatusConflict, Response{Success: false, Error: "This ISO is already being prepared", Data: map[string]string{"reason": "in_progress", "job_id": job.ID}})
	case errors.Is(err, errNotWaiting), errors.Is(err, errNoAddress), errors.Is(err, models.ErrSourceAddress):
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: err.Error()})
	case err != nil:
		h.jobError(w, err)
	default:
		h.sendJSON(w, http.StatusAccepted, Response{Success: true, Message: "Started", Data: map[string]string{"job_id": job.ID}})
	}
}

func (h *Handler) prepareAllImages(w http.ResponseWriter) {
	images, err := h.storage.ListImages()
	if err != nil {
		h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: err.Error()})
		return
	}
	started, skipped := 0, []string{}
	for _, image := range images {
		if image.Pending == nil {
			continue
		}
		_, err := h.prepareImage(image, "", false)
		switch {
		case err == nil || errors.Is(err, jobs.ErrActive):
			started++
		case errors.Is(err, errNoAddress):
			skipped = append(skipped, image.Filename)
		default:
			h.jobError(w, err)
			return
		}
	}
	h.sendJSON(w, http.StatusAccepted, Response{Success: true, Message: fmt.Sprintf("%d started", started), Data: map[string]interface{}{"started": started, "without_address": skipped}})
}

func (h *Handler) prepareImage(image *models.Image, address string, acceptDifferent bool) (jobs.Job, error) {
	if image.Pending == nil {
		return jobs.Job{}, errNotWaiting
	}
	for _, kind := range []string{jobImageDownload, jobImportedImage, jobBootFiles} {
		if job, ok := h.Jobs.Latest(kind, image.Filename); ok && job.Active() {
			return job, jobs.ErrActive
		}
	}
	if h.imagePresent(image.Filename) {
		return h.Jobs.Submit(importedImageRequest(image.Filename, acceptDifferent))
	}
	source, err := models.SourceAddress(address)
	if err != nil {
		return jobs.Job{}, err
	}
	if source == "" {
		if address = image.SourceURL; address == "" {
			return jobs.Job{}, errNoAddress
		}
	}
	request := imageDownload{URL: address, Filename: image.Filename, CatalogueID: image.CatalogueID, CatalogueRelease: image.CatalogueRelease}
	if !acceptDifferent {
		request.SHA256 = image.Pending.SHA256
	}
	return h.Jobs.Submit(jobs.Request{Kind: jobImageDownload, Target: image.Filename, Title: image.Filename, Source: jobs.Host(address), Parameters: request})
}

func importedImageRequest(filename string, acceptDifferent bool) jobs.Request {
	return jobs.Request{Kind: jobImportedImage, Target: filename, Title: filename, Parameters: importedImage{Filename: filename, AcceptDifferent: acceptDifferent}}
}

func (h *Handler) runImportedImage(ctx context.Context, run *jobs.Run) error {
	var parameters importedImage
	if err := run.Decode(&parameters); err != nil {
		return err
	}
	image, err := h.storage.GetImage(parameters.Filename)
	if err != nil {
		return errors.New("Image not found")
	}
	if image.Pending == nil {
		return nil
	}
	path, ok := h.imageFilePath(image.Filename)
	if !ok {
		return errors.New("invalid filename")
	}
	info, err := os.Stat(path)
	if err != nil {
		return errors.New("the file is not on this server")
	}
	checksum := ""
	if expected := image.Pending.SHA256; expected != "" {
		run.Stage(stageVerifying)
		if checksum, err = hashFile(ctx, path, info.Size(), run.Progress); err != nil {
			return err
		}
		if checksum != expected && !parameters.AcceptDifferent {
			run.Detail("verification", "mismatch")
			return fmt.Errorf("this is not the ISO from the configuration file: its SHA-256 is %s, but %s was expected", checksum, expected)
		}
		if image, err = h.storage.GetImage(parameters.Filename); err != nil || image.Pending == nil {
			return err
		}
		now := time.Now()
		image.Checksum, image.ChecksumVerified, image.ChecksumCheckedAt = checksum, checksum == expected, &now
	}
	image.Size = info.Size()
	image.Pending.SHA256, image.Pending.Missing, image.Pending.Requested = "", false, false
	image.SettlePending()
	if err := h.storage.UpdateImage(image.Filename, image); err != nil {
		return err
	}
	if image.Pending == nil {
		return nil
	}
	return h.extractImageFiles(ctx, run, image.Filename)
}

func hashFile(ctx context.Context, path string, size int64, progress func(done, total int64)) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	sum := sha256.New()
	buffer := make([]byte, 1<<20)
	var done int64
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := file.Read(buffer)
		sum.Write(buffer[:n])
		done += int64(n)
		progress(done, size)
		if err == io.EOF {
			return hex.EncodeToString(sum.Sum(nil)), nil
		}
		if err != nil {
			return "", err
		}
	}
}

func (h *Handler) continueImportedImage(filename string) error {
	image, err := h.storage.GetImage(filename)
	if err != nil {
		return err
	}
	if image.Pending == nil {
		return nil
	}
	if _, err := h.Jobs.Submit(importedImageRequest(filename, false)); err != nil && !errors.Is(err, jobs.ErrActive) {
		return fmt.Errorf("the file was saved, but its boot files were not extracted: %w", err)
	}
	return nil
}

func keepImportedSettings(image *models.Image, imported models.Image) bool {
	if image.Pending == nil || !image.Pending.Extract {
		return false
	}
	if imported.Distro != "" {
		image.Distro = imported.Distro
	}
	if imported.BootMethod != "" {
		image.BootMethod = imported.BootMethod
	}
	image.BootParams = imported.BootParams
	netboot := image.Pending.Netboot && image.NetbootRequired
	image.Pending.Extract, image.Pending.Netboot, image.Pending.Missing = false, false, false
	image.SettlePending()
	return netboot
}

func (h *Handler) fetchNetbootFiles(image *models.Image) {
	_, err := h.Jobs.Submit(jobs.Request{
		Kind: jobNetbootFiles, Target: image.Filename, Title: image.Filename, Source: jobs.Host(image.NetbootURL), Parameters: jobParameters{Filename: image.Filename},
	})
	if err != nil && !errors.Is(err, jobs.ErrActive) {
		log.Printf("Images: the netboot files of %s were not downloaded: %v", image.Filename, err)
	}
}

func (h *Handler) WatchRequestedImages(ctx context.Context) {
	ticker := time.NewTicker(requestedImagesInterval)
	defer ticker.Stop()
	for {
		h.startRequestedImages()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (h *Handler) startRequestedImages() {
	images, err := h.storage.ListImages()
	if err != nil {
		return
	}
	for _, image := range images {
		if image.Pending == nil || !image.Pending.Requested {
			continue
		}
		if _, err := h.prepareImage(image, "", false); err != nil && !errors.Is(err, jobs.ErrActive) {
			log.Printf("Images: %s was not prepared: %v", image.Filename, err)
			if errors.Is(err, jobs.ErrStopped) {
				return
			}
		}
		current, err := h.storage.GetImage(image.Filename)
		if err != nil || current.Pending == nil || !current.Pending.Requested {
			continue
		}
		current.Pending.Requested = false
		if err := h.storage.UpdateImage(current.Filename, current); err != nil {
			log.Printf("Images: %s could not be updated: %v", current.Filename, err)
		}
	}
}
