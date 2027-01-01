package admin

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"bootimus/bootloaders"
	"bootimus/internal/configfile"
)

func (h *Handler) ExportConfiguration(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}
	document, err := configfile.Export(h.storage, configfile.ExportOptions{
		AutoInstall: r.URL.Query().Get("auto_install") == "true", Library: h.autoInstallLib,
	})
	if err != nil {
		h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: err.Error()})
		return
	}
	data, err := document.Marshal()
	if err != nil {
		h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/yaml")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, configfile.Filename))
	w.Header().Set("Cache-Control", "no-store")
	if _, err := w.Write(data); err != nil {
		log.Printf("Configuration export was not sent completely: %v", err)
	}
}

func (h *Handler) PreviewConfigurationImport(w http.ResponseWriter, r *http.Request) {
	h.importConfiguration(w, r, false)
}

func (h *Handler) ImportConfiguration(w http.ResponseWriter, r *http.Request) {
	h.importConfiguration(w, r, true)
}

func (h *Handler) importConfiguration(w http.ResponseWriter, r *http.Request, apply bool) {
	if r.Method != http.MethodPost {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}
	data, err := uploadedConfiguration(w, r)
	if err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: err.Error()})
		return
	}
	document, err := configfile.Parse(data)
	if err != nil {
		h.sendImportError(w, err)
		return
	}
	result, err := configfile.Import(h.storage, document, configfile.ImportOptions{
		Library: h.autoInstallLib, Vault: h.vault, ISODir: h.isoDir, BootloaderSetKnown: h.bootloaderSetKnown,
		Prune: r.URL.Query().Get("prune") == "true", Apply: apply, Revision: r.URL.Query().Get("revision"),
	})
	if result != nil && result.Applied {
		h.configurationImported(result)
	}
	if err != nil {
		h.sendImportError(w, err)
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Data: result})
}

func uploadedConfiguration(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, configfile.MaxBytes+1<<20)
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, errors.New("upload the file in the form field config")
	}
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			return nil, errors.New("upload the file in the form field config")
		}
		if err != nil {
			return nil, fmt.Errorf("read the upload: %w", err)
		}
		if part.FormName() != "config" {
			continue
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return nil, fmt.Errorf("read the upload: %w", err)
		}
		return data, nil
	}
}

func (h *Handler) sendImportError(w http.ResponseWriter, err error) {
	var invalid *configfile.InvalidError
	switch {
	case errors.As(err, &invalid):
		h.sendJSON(w, http.StatusUnprocessableEntity, Response{Success: false, Error: err.Error(), Data: map[string]interface{}{"problems": invalid.Problems}})
	case errors.Is(err, configfile.ErrChanged):
		h.sendJSON(w, http.StatusConflict, Response{Success: false, Error: err.Error()})
	default:
		h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: err.Error()})
	}
}

func (h *Handler) configurationImported(result *configfile.Result) {
	log.Printf("Configuration imported: %d added, %d changed, %d deleted",
		result.Count(configfile.ActionAdd), result.Count(configfile.ActionChange), result.Count(configfile.ActionDelete))
	if h.SchedulerReload != nil {
		if err := h.SchedulerReload(); err != nil {
			log.Printf("Failed to reload the schedules after the import: %v", err)
		}
	}
	if h.Mirrors != nil {
		for _, item := range result.Touches("mirrors") {
			h.Mirrors.SettingsChanged(item.Key)
		}
	}
}

func (h *Handler) bootloaderSetKnown(name string) bool {
	if bootloaders.IsBuiltIn(name) {
		return true
	}
	info, err := os.Stat(filepath.Join(h.bootDir, name))
	return err == nil && info.IsDir()
}
