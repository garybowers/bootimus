package admin

import (
	"encoding/json"
	"net/http"
	"strconv"

	"bootimus/internal/autoinstall"
	"bootimus/internal/models"
	"bootimus/internal/unattended"
)

type answerFileView struct {
	Distro        string                `json:"distro"`
	Filename      string                `json:"filename"`
	Content       string                `json:"content"`
	State         string                `json:"state,omitempty"`
	Setup         *unattended.Form      `json:"setup,omitempty"`
	ImageFilename string                `json:"image_filename,omitempty"`
	Firmware      string                `json:"firmware,omitempty"`
	Edited        bool                  `json:"edited"`
	Secrets       string                `json:"secrets,omitempty"`
	Extension     string                `json:"extension,omitempty"`
	Conflicts     []unattended.Conflict `json:"conflicts,omitempty"`
	SettingsError string                `json:"settings_error,omitempty"`
}

func (v *answerFileView) describe(file *unattended.AnswerFile, state string) {
	v.Distro, v.State, v.Setup, v.ImageFilename, v.Firmware = file.Distro, state, unattended.FormOf(file.Setup), file.Image, file.Firmware
	v.Edited, v.Secrets, v.Extension = v.Content != file.Generated, file.Secrets(), file.Extension()
}

func (h *Handler) answerFileView(distro, filename, content string) answerFileView {
	view := answerFileView{Distro: distro, Filename: filename, Content: content}
	settings, err := h.autoInstallLib.ReadSettings(distro, filename)
	if err == nil && settings.State == "" {
		return view
	}
	var file *unattended.AnswerFile
	if err == nil {
		file, err = unattended.OpenAnswerFile(settings.State, h.vault)
	}
	if err != nil {
		view.SettingsError = err.Error()
		return view
	}
	view.describe(file, settings.State)
	view.Distro = distro
	return view
}

func (h *Handler) answerFileSettings(distro, filename, state string) (autoinstall.Settings, error) {
	file, err := unattended.OpenAnswerFile(state, h.vault)
	if err != nil {
		return autoinstall.Settings{}, err
	}
	return autoinstall.Settings{State: state, Secrets: file.Secrets()}, file.CheckName(distro, filename)
}

func (h *Handler) BuildAutoInstallFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}
	var request struct {
		Setup         *unattended.Form `json:"setup"`
		ImageFilename string           `json:"image_filename"`
		Firmware      string           `json:"firmware"`
		Content       string           `json:"content"`
		State         string           `json:"state"`
		Prefer        string           `json:"prefer"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Setup == nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Invalid request body"})
		return
	}
	fail := func(err error) {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: err.Error()})
	}
	var before *unattended.AnswerFile
	var previous *models.InstallSetup
	if request.State != "" {
		var err error
		if before, err = unattended.OpenAnswerFile(request.State, h.vault); err != nil {
			fail(err)
			return
		}
		previous = before.Setup
	} else if id, err := strconv.ParseUint(r.URL.Query().Get("copy_from"), 10, 32); err == nil {
		if saved, err := h.storage.GetDeploymentProfile(uint(id)); err == nil {
			previous = saved.Setup
		}
	}
	setup, err := request.Setup.Setup(previous, h.vault)
	if err != nil {
		fail(err)
		return
	}
	image, err := h.storage.GetImage(request.ImageFilename)
	if err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Choose the image this file is for"})
		return
	}
	file, err := h.InstallOrders().AnswerFile(setup, image, request.Firmware)
	if err != nil {
		fail(err)
		return
	}
	state, err := file.Seal(h.vault)
	if err != nil {
		h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: err.Error()})
		return
	}
	view := answerFileView{Content: file.Generated}
	if before != nil && before.Distro == file.Distro {
		view.Content, view.Conflicts = unattended.Merge(before.Generated, request.Content, file.Generated, request.Prefer)
	}
	view.describe(file, state)
	w.Header().Set("Cache-Control", "no-store")
	h.sendJSON(w, http.StatusOK, Response{Success: true, Data: view})
}
