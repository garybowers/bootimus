package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	"bootimus/internal/auth"
	"bootimus/internal/mirror"
	"bootimus/internal/models"
)

type mirrorSummary struct {
	*models.PackageMirror
	Channels     []*models.PackageChannel `json:"channels"`
	DiskBytes    int64                    `json:"disk_bytes"`
	StorageError string                   `json:"storage_error,omitempty"`
}

type mirrorDetail struct {
	mirrorSummary
	Snapshots []*models.PackageSnapshot `json:"snapshots"`
	Pins      []*models.PackagePin      `json:"pins"`
	Warnings  []string                  `json:"warnings"`
}

const mirrorSearchLimit = 50

type mirrorTarget struct {
	Channel  string `json:"channel"`
	Snapshot string `json:"snapshot"`
	Follow   bool   `json:"follow"`
	Force    bool   `json:"force"`
}

func (h *Handler) usageDirs() []string {
	dirs := []string{h.isoDir, h.bootDir}
	if h.Mirrors != nil {
		dirs = append(dirs, h.Mirrors.Paths()...)
	}
	return dirs
}

func (h *Handler) mirrorsReady(w http.ResponseWriter) bool {
	if h.Mirrors == nil {
		h.sendJSON(w, http.StatusServiceUnavailable, Response{Success: false, Error: "Package mirrors are not available"})
		return false
	}
	return true
}

func (h *Handler) mirrorError(w http.ResponseWriter, err error) {
	var blocked *mirror.BlockedError
	if errors.As(err, &blocked) {
		h.sendJSON(w, http.StatusConflict, Response{Success: false, Error: err.Error(), Data: blocked.Report})
		return
	}
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, mirror.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, mirror.ErrBusy), errors.Is(err, mirror.ErrInUse), errors.Is(err, mirror.ErrUnavailable), errors.Is(err, mirror.ErrClaimed):
		status = http.StatusConflict
	}
	h.sendJSON(w, status, Response{Success: false, Error: err.Error()})
}

func (h *Handler) mirrorPost(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return false
	}
	return h.mirrorsReady(w)
}

func (h *Handler) mirrorGet(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return false
	}
	return h.mirrorsReady(w)
}

func (h *Handler) decodeMirrorBody(w http.ResponseWriter, r *http.Request, target interface{}) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(target); err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Invalid request body"})
		return false
	}
	return true
}

func (h *Handler) summariseMirror(m *models.PackageMirror) (mirrorSummary, error) {
	channels, err := h.Mirrors.Channels(m.Name)
	if err != nil {
		return mirrorSummary{}, err
	}
	return mirrorSummary{PackageMirror: m, Channels: channels, DiskBytes: h.Mirrors.Usage(m.Name), StorageError: h.Mirrors.StorageError(m)}, nil
}

func (h *Handler) PackageMirrors(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorsReady(w) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		h.listPackageMirrors(w)
	case http.MethodPost:
		created := mirror.FromPreset(models.PackageMirrorPreset{}, "")
		if !h.decodeMirrorBody(w, r, created) {
			return
		}
		if err := h.Mirrors.Create(created, r.URL.Query().Get("approval") == "manual"); err != nil {
			h.mirrorError(w, err)
			return
		}
		log.Printf("Admin: Package mirror added - %s", created.Name)
		h.sendJSON(w, http.StatusCreated, Response{Success: true, Message: "Mirror added", Data: created})
	case http.MethodPut:
		h.updatePackageMirror(w, r)
	case http.MethodDelete:
		name := r.URL.Query().Get("name")
		if err := h.Mirrors.Remove(name, r.URL.Query().Get("force") == "true"); err != nil {
			h.mirrorError(w, err)
			return
		}
		log.Printf("Admin: Package mirror removed - %s", name)
		h.sendJSON(w, http.StatusOK, Response{Success: true, Message: "Mirror removed"})
	default:
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
	}
}

func (h *Handler) listPackageMirrors(w http.ResponseWriter) {
	mirrors, err := h.Mirrors.List()
	if err != nil {
		h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: err.Error()})
		return
	}
	list := make([]mirrorSummary, 0, len(mirrors))
	for _, m := range mirrors {
		summary, err := h.summariseMirror(m)
		if err != nil {
			h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: err.Error()})
			return
		}
		list = append(list, summary)
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Data: list})
}

func (h *Handler) updatePackageMirror(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	existing, err := h.Mirrors.Get(name)
	if err != nil {
		h.mirrorError(w, err)
		return
	}
	if !h.decodeMirrorBody(w, r, existing) {
		return
	}
	existing.Name = name
	if err := h.Mirrors.Update(existing); err != nil {
		h.mirrorError(w, err)
		return
	}
	log.Printf("Admin: Package mirror updated - %s", name)
	h.sendJSON(w, http.StatusOK, Response{Success: true, Message: "Mirror updated", Data: existing})
}

func (h *Handler) PackageMirrorDetail(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorGet(w, r) {
		return
	}
	m, err := h.Mirrors.Get(r.URL.Query().Get("name"))
	if err != nil {
		h.mirrorError(w, err)
		return
	}
	summary, err := h.summariseMirror(m)
	if err != nil {
		h.mirrorError(w, err)
		return
	}
	snapshots, err := h.Mirrors.Snapshots(m.Name)
	if err != nil {
		h.mirrorError(w, err)
		return
	}
	pins, err := h.Mirrors.Pins(m.Name)
	if err != nil {
		h.mirrorError(w, err)
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Data: mirrorDetail{mirrorSummary: summary, Snapshots: snapshots, Pins: pins, Warnings: mirror.Warnings(m)}})
}

func (h *Handler) PackageMirrorPresets(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorGet(w, r) {
		return
	}
	presets, err := h.profileManager.PackageMirrorPresets()
	if err != nil {
		h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: err.Error()})
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Data: presets})
}

func (h *Handler) PackageMirrorPlan(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorPost(w, r) {
		return
	}
	planned := mirror.FromPreset(models.PackageMirrorPreset{}, "")
	name := r.URL.Query().Get("name")
	if name != "" {
		existing, err := h.Mirrors.Get(name)
		if err != nil {
			h.mirrorError(w, err)
			return
		}
		planned = existing
	}
	if r.ContentLength != 0 {
		id := planned.ID
		if !h.decodeMirrorBody(w, r, planned) {
			return
		}
		planned.ID = id
	}
	if name != "" {
		planned.Name = name
	}
	preview, err := h.Mirrors.Preview(r.Context(), planned)
	if errors.Is(err, context.Canceled) {
		return
	}
	if err != nil {
		h.mirrorError(w, err)
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Data: preview})
}

func (h *Handler) SyncPackageMirror(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorPost(w, r) {
		return
	}
	name := r.URL.Query().Get("name")
	if err := h.Mirrors.StartSync(name); err != nil {
		h.mirrorError(w, err)
		return
	}
	log.Printf("Admin: Package mirror sync started - %s", name)
	h.sendJSON(w, http.StatusAccepted, Response{Success: true, Message: "Sync started"})
}

func (h *Handler) CancelPackageMirrorSync(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorPost(w, r) {
		return
	}
	if err := h.Mirrors.CancelSync(r.URL.Query().Get("name")); err != nil {
		h.sendJSON(w, http.StatusConflict, Response{Success: false, Error: err.Error()})
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Message: "Stopping the sync"})
}

func (h *Handler) ComparePackageSnapshots(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorGet(w, r) {
		return
	}
	q := r.URL.Query()
	changes, err := h.Mirrors.Compare(q.Get("name"), q.Get("from"), q.Get("to"))
	if err != nil {
		h.mirrorError(w, err)
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Data: changes})
}

func (h *Handler) PromotePackageChannel(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorPost(w, r) {
		return
	}
	var target mirrorTarget
	if !h.decodeMirrorBody(w, r, &target) {
		return
	}
	name := r.URL.Query().Get("name")
	channel, err := h.Mirrors.PromoteWith(r.Context(), name, target.Channel, target.Snapshot, target.Force)
	if err != nil {
		h.mirrorError(w, err)
		return
	}
	log.Printf("Admin: Package mirror %s - channel %s now uses snapshot %d", name, channel.Name, *channel.SnapshotID)
	h.sendJSON(w, http.StatusOK, Response{Success: true, Message: fmt.Sprintf("Channel %s now uses snapshot %d", channel.Name, *channel.SnapshotID), Data: channel})
}

func (h *Handler) RollbackPackageChannel(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorPost(w, r) {
		return
	}
	var target mirrorTarget
	if !h.decodeMirrorBody(w, r, &target) {
		return
	}
	name := r.URL.Query().Get("name")
	channel, err := h.Mirrors.RollbackWith(r.Context(), name, target.Channel, target.Force)
	if err != nil {
		h.mirrorError(w, err)
		return
	}
	log.Printf("Admin: Package mirror %s - channel %s rolled back to snapshot %d", name, channel.Name, *channel.SnapshotID)
	h.sendJSON(w, http.StatusOK, Response{Success: true, Message: fmt.Sprintf("Channel %s is back on snapshot %d", channel.Name, *channel.SnapshotID), Data: channel})
}

func (h *Handler) PackageChannels(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorsReady(w) {
		return
	}
	name := r.URL.Query().Get("name")
	switch r.Method {
	case http.MethodPost:
		var target mirrorTarget
		if !h.decodeMirrorBody(w, r, &target) {
			return
		}
		channel, err := h.Mirrors.SaveChannel(name, target.Channel, target.Follow)
		if err != nil {
			h.mirrorError(w, err)
			return
		}
		h.sendJSON(w, http.StatusOK, Response{Success: true, Message: "Channel saved", Data: channel})
	case http.MethodDelete:
		if err := h.Mirrors.DeleteChannel(name, r.URL.Query().Get("channel")); err != nil {
			h.mirrorError(w, err)
			return
		}
		h.sendJSON(w, http.StatusOK, Response{Success: true, Message: "Channel deleted"})
	default:
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
	}
}

func (h *Handler) FindMirrorPackages(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorGet(w, r) {
		return
	}
	q := r.URL.Query()
	found, err := h.Mirrors.FindPackages(q.Get("name"), "latest", q.Get("q"), mirrorSearchLimit)
	if err != nil {
		h.mirrorError(w, err)
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Data: append([]mirror.Package{}, found...)})
}

func (h *Handler) MirrorPackageVersions(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorGet(w, r) {
		return
	}
	versions, err := h.Mirrors.PackageVersions(r.Context(), r.URL.Query().Get("name"), r.URL.Query().Get("package"))
	if errors.Is(err, context.Canceled) {
		return
	}
	if err != nil {
		h.mirrorError(w, err)
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Data: versions})
}

func (h *Handler) MirrorPins(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorsReady(w) {
		return
	}
	q := r.URL.Query()
	name := q.Get("name")
	switch r.Method {
	case http.MethodPost:
		var req mirror.PinRequest
		if !h.decodeMirrorBody(w, r, &req) {
			return
		}
		req.By = auth.UsernameFromContext(r.Context())
		report, err := h.Mirrors.Pin(r.Context(), name, req)
		if errors.Is(err, context.Canceled) {
			return
		}
		if err != nil {
			h.mirrorError(w, err)
			return
		}
		if !req.Check {
			log.Printf("Admin: Package mirror %s - %s %d package(s) in %s", name, req.Kind, len(report.Packages), strings.Join(req.Channels, ", "))
		}
		h.sendJSON(w, http.StatusOK, Response{Success: true, Message: "Packages saved", Data: report})
	case http.MethodDelete:
		if err := h.Mirrors.Unpin(r.Context(), name, q.Get("channel"), q["package"], q.Get("force") == "true"); err != nil {
			h.mirrorError(w, err)
			return
		}
		log.Printf("Admin: Package mirror %s - %s follows %s again", name, strings.Join(q["package"], ", "), q.Get("channel"))
		h.sendJSON(w, http.StatusOK, Response{Success: true, Message: "Packages released"})
	default:
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
	}
}

func (h *Handler) DeletePackageSnapshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}
	if !h.mirrorsReady(w) {
		return
	}
	id, err := strconv.ParseUint(r.URL.Query().Get("id"), 10, 32)
	if err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Invalid snapshot ID"})
		return
	}
	freed, err := h.Mirrors.DeleteSnapshot(r.URL.Query().Get("name"), uint(id))
	if err != nil {
		h.mirrorError(w, err)
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Message: fmt.Sprintf("Snapshot %d deleted, %s freed", id, mirror.FormatBytes(freed)), Data: map[string]int64{"freed_bytes": freed}})
}

func (h *Handler) PrunePackageMirror(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorPost(w, r) {
		return
	}
	freed, err := h.Mirrors.Prune(r.URL.Query().Get("name"))
	if err != nil {
		h.mirrorError(w, err)
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Message: mirror.FormatBytes(freed) + " freed", Data: map[string]int64{"freed_bytes": freed}})
}

func (h *Handler) PackageMirrorClientConfig(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorGet(w, r) {
		return
	}
	m, err := h.Mirrors.Get(r.URL.Query().Get("name"))
	if err != nil {
		h.mirrorError(w, err)
		return
	}
	channel := r.URL.Query().Get("channel")
	if !mirror.ValidName(channel) {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Invalid channel"})
		return
	}
	pins, err := h.Mirrors.Pins(m.Name)
	if err != nil {
		h.mirrorError(w, err)
		return
	}
	address := fmt.Sprintf("http://%s:%d", h.serverAddr, h.httpPort)
	h.sendJSON(w, http.StatusOK, Response{Success: true, Data: mirror.ClientConfig(m, channel, address, pins...)})
}

func (h *Handler) ExportPackageMirror(w http.ResponseWriter, r *http.Request) {
	if !h.mirrorGet(w, r) {
		return
	}
	m, err := h.Mirrors.Get(r.URL.Query().Get("name"))
	if err != nil {
		h.mirrorError(w, err)
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Data: mirror.ToPreset(m)})
}
