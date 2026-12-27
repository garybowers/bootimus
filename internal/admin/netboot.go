package admin

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"bootimus/internal/download"
	"bootimus/internal/jobs"
)

func (h *Handler) DownloadNetboot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}

	filename := r.URL.Query().Get("filename")
	if filename == "" {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Missing filename parameter"})
		return
	}

	image, err := h.storage.GetImage(filename)
	if err != nil {
		h.sendJSON(w, http.StatusNotFound, Response{Success: false, Error: "Image not found"})
		return
	}

	if !image.NetbootRequired {
		h.sendJSON(w, http.StatusBadRequest, Response{
			Success: false,
			Error:   "Netboot download not required for this image",
		})
		return
	}

	if image.NetbootURL == "" {
		h.sendJSON(w, http.StatusBadRequest, Response{
			Success: false,
			Error:   "No netboot URL configured for this image",
		})
		return
	}

	if !h.jobsReady(w) {
		return
	}
	job, err := h.runJob(r.Context(), jobs.Request{
		Kind:       jobNetbootFiles,
		Target:     filename,
		Title:      filename,
		Source:     jobs.Host(image.NetbootURL),
		Parameters: jobParameters{Filename: filename},
	})
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: err.Error()})
		return
	}

	filesExtracted, _ := strconv.Atoi(job.Details["files_extracted"])
	h.sendJSON(w, http.StatusOK, Response{
		Success: true,
		Message: fmt.Sprintf("Netboot files downloaded and extracted successfully (%d files)", filesExtracted),
		Data: map[string]interface{}{
			"files_extracted":   filesExtracted,
			"netboot_available": true,
		},
	})
}

func (h *Handler) runNetbootDownload(ctx context.Context, run *jobs.Run) error {
	var parameters jobParameters
	if err := run.Decode(&parameters); err != nil {
		return err
	}
	filename := parameters.Filename
	image, err := h.storage.GetImage(filename)
	if err != nil {
		return errors.New("Image not found")
	}
	if image.NetbootURL == "" {
		return errors.New("No netboot URL configured for this image")
	}

	run.Stage(stageDownloading)
	log.Printf("Downloading netboot tarball from: %s", jobs.Redact(image.NetbootURL))
	workFile := download.WorkFile(h.isoDir)
	if err := run.WorkPath(workFile); err != nil {
		return err
	}
	defer download.RemoveWorkFile(workFile)
	if _, err := download.ToFile(ctx, image.NetbootURL, workFile, download.Options{StallTimeout: h.stallTimeout, Progress: run.Progress}); err != nil {
		return fmt.Errorf("Failed to download netboot tarball: %w", err)
	}

	run.Stage(stageExtracting)
	imageDir := h.bootFilesDir(filename) + "-netboot"
	if err := os.MkdirAll(imageDir, 0755); err != nil {
		return fmt.Errorf("Failed to create netboot directory: %w", err)
	}
	filesExtracted, err := extractTarball(ctx, workFile, imageDir)
	if err != nil {
		return err
	}
	log.Printf("Extracted %d files from netboot tarball to %s", filesExtracted, imageDir)
	run.Detail("files_extracted", strconv.Itoa(filesExtracted))

	run.Stage(stageSaving)
	return h.installNetbootFiles(filename, imageDir)
}

func extractTarball(ctx context.Context, path, destDir string) (int, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	gzReader, err := gzip.NewReader(file)
	if err != nil {
		return 0, fmt.Errorf("Failed to create gzip reader: %w", err)
	}
	defer gzReader.Close()

	tarReader := tar.NewReader(gzReader)
	extracted := 0
	for {
		if err := ctx.Err(); err != nil {
			return extracted, err
		}
		header, err := tarReader.Next()
		if err == io.EOF {
			return extracted, nil
		}
		if err != nil {
			return extracted, fmt.Errorf("Failed to read tar: %w", err)
		}
		targetPath := filepath.Join(destDir, header.Name)
		if !insideDir(destDir, targetPath) {
			log.Printf("Warning: Skipping file outside target directory: %s", header.Name)
			continue
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(targetPath, 0755); err != nil {
				return extracted, fmt.Errorf("Failed to create directory %s: %w", header.Name, err)
			}
		case tar.TypeReg:
			if err := writeTarFile(tarReader, targetPath, os.FileMode(header.Mode).Perm()); err != nil {
				return extracted, fmt.Errorf("Failed to write file %s: %w", header.Name, err)
			}
			extracted++
		}
	}
}

func writeTarFile(source io.Reader, path string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, source)
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := os.Chmod(path, mode); err != nil {
		log.Printf("Warning: Failed to set permissions on %s: %v", path, err)
	}
	return nil
}

func (h *Handler) installNetbootFiles(filename, imageDir string) error {
	var vmlinuzPath, initrdPath string
	filepath.Walk(imageDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			return nil
		}

		name := info.Name()
		if strings.Contains(name, "vmlinuz") || name == "linux" {
			vmlinuzPath = path
		} else if strings.Contains(name, "initrd") {
			initrdPath = path
		}
		return nil
	})
	if vmlinuzPath == "" || initrdPath == "" {
		return errors.New("Netboot files downloaded but vmlinuz/initrd not found in tarball")
	}

	mu := h.bootWimLock(filename)
	mu.Lock()
	defer mu.Unlock()
	bootDir := h.bootFilesDir(filename)
	if err := os.MkdirAll(bootDir, 0755); err != nil {
		return fmt.Errorf("Failed to create boot file directory: %w", err)
	}
	if err := copyFile(vmlinuzPath, filepath.Join(bootDir, "vmlinuz")); err != nil {
		return fmt.Errorf("Failed to copy vmlinuz: %w", err)
	}
	if err := copyFile(initrdPath, filepath.Join(bootDir, "initrd")); err != nil {
		return fmt.Errorf("Failed to copy initrd: %w", err)
	}

	image, err := h.storage.GetImage(filename)
	if err != nil {
		return fmt.Errorf("Failed to read image: %w", err)
	}
	image.NetbootAvailable = true
	if err := h.storage.UpdateImage(filename, image); err != nil {
		return fmt.Errorf("Failed to update image netboot status: %w", err)
	}
	return nil
}

func copyFile(src, dst string) error {
	sourceFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sourceFile.Close()

	destFile, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer destFile.Close()

	if _, err = io.Copy(destFile, sourceFile); err != nil {
		return err
	}

	return destFile.Sync()
}
