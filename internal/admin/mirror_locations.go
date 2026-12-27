package admin

import (
	"log"
	"net/http"

	"bootimus/internal/models"
)

type locationRequest struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	TakeOver bool   `json:"take_over"`
}

func (h *Handler) PackageLocations(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorsReady(w) {
		return
	}
	name := r.URL.Query().Get("name")
	switch r.Method {
	case http.MethodGet:
		locations, err := h.Mirrors.Locations()
		if err != nil {
			h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: err.Error()})
			return
		}
		h.sendJSON(w, http.StatusOK, Response{Success: true, Data: locations})
	case http.MethodPost, http.MethodPut:
		var request locationRequest
		if !h.decodeMirrorBody(w, r, &request) {
			return
		}
		var location *models.PackageLocation
		var err error
		status, message := http.StatusOK, "Storage location updated"
		if r.Method == http.MethodPost {
			status, message = http.StatusCreated, "Storage location added"
			location, err = h.Mirrors.AddLocation(request.Name, request.Path, request.TakeOver)
		} else {
			location, err = h.Mirrors.SetLocationPath(name, request.Path, request.TakeOver)
		}
		if err != nil {
			h.mirrorError(w, err)
			return
		}
		log.Printf("Admin: %s - %s (%s)", message, location.Name, location.Path)
		h.sendJSON(w, status, Response{Success: true, Message: message, Data: location})
	case http.MethodDelete:
		if err := h.Mirrors.RemoveLocation(name); err != nil {
			h.mirrorError(w, err)
			return
		}
		log.Printf("Admin: Storage location removed - %s", name)
		h.sendJSON(w, http.StatusOK, Response{Success: true, Message: "Storage location removed"})
	default:
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
	}
}

func (h *Handler) MovePackageMirror(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorPost(w, r) {
		return
	}
	var target struct {
		Location string `json:"location"`
	}
	if !h.decodeMirrorBody(w, r, &target) {
		return
	}
	name := r.URL.Query().Get("name")
	if err := h.Mirrors.StartMove(name, target.Location); err != nil {
		h.mirrorError(w, err)
		return
	}
	log.Printf("Admin: Package mirror move started - %s to %s", name, target.Location)
	h.sendJSON(w, http.StatusAccepted, Response{Success: true, Message: "Move started"})
}
