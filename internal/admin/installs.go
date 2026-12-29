package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"bootimus/internal/auth"
	"bootimus/internal/jobs"
	"bootimus/internal/models"
	"bootimus/internal/unattended"
)

const (
	installJobsShown = 100
	maxInstallOrders = 1000
)

func (h *Handler) InstallOrders() *unattended.Orders {
	return &unattended.Orders{
		Store: h.storage, ISODir: h.isoDir, Library: h.autoInstallLib, Vault: h.vault,
		ServerURL: fmt.Sprintf("http://%s:%d", h.serverAddr, h.httpPort),
	}
}

type installOrderRequest struct {
	Clients       []string `json:"clients"`
	Groups        []uint   `json:"groups"`
	ProfileID     uint     `json:"profile_id"`
	ImageFilename string   `json:"image_filename"`
	Hostname      string   `json:"hostname"`
	Disk          string   `json:"disk"`
	Start         string   `json:"start"`
}

type installOrderResult struct {
	MAC        string `json:"mac"`
	Name       string `json:"name,omitempty"`
	ID         uint   `json:"id,omitempty"`
	Started    string `json:"started,omitempty"`
	StartError string `json:"start_error,omitempty"`
	Error      string `json:"error,omitempty"`
}

func (h *Handler) OrderInstalls(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}
	var request installOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Invalid request body"})
		return
	}
	if request.Start == "" {
		request.Start = unattended.StartWait
	}
	if request.Start != unattended.StartNow && request.Start != unattended.StartWait {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "start must be now or wait"})
		return
	}
	macs, err := h.installTargets(request)
	if err == nil && len(macs) > 1 && (request.Hostname != "" || request.Disk != "") {
		err = errors.New("a hostname or disk can only be set when installing one machine")
	}
	if err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: err.Error()})
		return
	}
	orders, user := h.InstallOrders(), auth.UsernameFromContext(r.Context())
	results := make([]installOrderResult, len(macs))
	placed := 0
	for i, mac := range macs {
		results[i] = h.orderInstall(r.Context(), orders, mac, user, request)
		if results[i].Error == "" {
			placed++
		}
	}
	if placed == 0 {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: results[0].Error, Data: results})
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Message: fmt.Sprintf("Install ready for %d of %d machine(s)", placed, len(macs)), Data: results})
}

func (h *Handler) installTargets(request installOrderRequest) ([]string, error) {
	var macs []string
	add := func(mac string) {
		if mac = normaliseMAC(mac); mac != "" && !slices.Contains(macs, mac) {
			macs = append(macs, mac)
		}
	}
	for _, mac := range request.Clients {
		add(mac)
	}
	for _, id := range request.Groups {
		if _, err := h.storage.GetClientGroup(id); err != nil {
			return nil, fmt.Errorf("client group %d was not found", id)
		}
		members, err := h.storage.ListClientsInGroup(id)
		if err != nil {
			return nil, err
		}
		for _, member := range members {
			if member.Enabled {
				add(member.MACAddress)
			}
		}
	}
	if len(macs) == 0 {
		return nil, errors.New("choose at least one machine to install")
	}
	if len(macs) > maxInstallOrders {
		return nil, fmt.Errorf("at most %d machines can be installed at once", maxInstallOrders)
	}
	return macs, nil
}

func (h *Handler) orderInstall(ctx context.Context, orders *unattended.Orders, mac, user string, request installOrderRequest) installOrderResult {
	result := installOrderResult{MAC: mac}
	if client, err := h.storage.GetClient(mac); err == nil {
		result.Name = client.Name
	}
	record, err := orders.Place(unattended.Request{
		MAC: mac, ProfileID: request.ProfileID, Image: request.ImageFilename, Hostname: request.Hostname, Disk: request.Disk, RequestedBy: user,
	})
	if err != nil {
		result.Error = err.Error()
		return result
	}
	result.ID, result.Started = record.ID, unattended.StartedWaiting
	log.Printf("Admin: unattended install of %s ordered for %s (profile: %s)", record.ImageName, mac, record.ProfileName)
	if request.Start == unattended.StartNow {
		started, err := orders.Start(ctx, mac, h.wolBroadcastAddr)
		if err != nil {
			result.StartError = err.Error()
			log.Printf("Admin: could not start %s for its install: %v", mac, err)
			return result
		}
		result.Started = started
	}
	return result
}

func (h *Handler) CancelInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}
	id, err := strconv.ParseUint(r.URL.Query().Get("id"), 10, 32)
	if err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Invalid install ID"})
		return
	}
	record, err := h.InstallOrders().Cancel(uint(id), auth.UsernameFromContext(r.Context()))
	if err != nil {
		h.sendJSON(w, http.StatusConflict, Response{Success: false, Error: err.Error()})
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Message: "Install cancelled", Data: record})
}

type installImageOption struct {
	Filename string               `json:"filename"`
	Name     string               `json:"name"`
	System   string               `json:"system"`
	Distro   string               `json:"distro"`
	Problem  string               `json:"problem,omitempty"`
	Editions []unattended.Edition `json:"editions,omitempty"`
}

type installMirrorOption struct {
	Name     string   `json:"name"`
	Format   string   `json:"format"`
	Channels []string `json:"channels"`
}

func (h *Handler) InstallOptions(w http.ResponseWriter, r *http.Request) {
	images, err := h.storage.ListImages()
	if err != nil {
		h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: err.Error()})
		return
	}
	imageOptions := []installImageOption{}
	for _, image := range images {
		system := unattended.SystemOf(image.Distro)
		option := installImageOption{
			Filename: image.Filename, Name: image.Name, System: system, Distro: image.Distro,
		}
		if err := unattended.CheckImage(image); err != nil {
			option.Problem = err.Error()
		}
		if system == models.InstallSystemWindows {
			folder := strings.TrimSuffix(image.Filename, filepath.Ext(image.Filename))
			option.Editions = unattended.ReadMedia(image.Distro, filepath.Join(h.isoDir, folder, "iso")).Editions
		}
		imageOptions = append(imageOptions, option)
	}
	mirrors, err := h.installMirrors()
	if err != nil {
		h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: err.Error()})
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Data: map[string]any{
		"languages": unattended.Languages(), "keyboards": unattended.Keyboards(), "windows_timezones": unattended.WindowsTimezones(),
		"distros": unattended.Distros(), "images": imageOptions, "mirrors": mirrors,
	}})
}

func (h *Handler) installMirrors() ([]installMirrorOption, error) {
	list := []installMirrorOption{}
	mirrors, err := h.storage.ListPackageMirrors()
	if err != nil {
		return nil, err
	}
	for _, mirror := range mirrors {
		if !mirror.Enabled {
			continue
		}
		channels, err := h.storage.ListPackageChannels(mirror.ID)
		if err != nil {
			return nil, err
		}
		option := installMirrorOption{Name: mirror.Name, Format: mirror.Format, Channels: []string{}}
		for _, channel := range channels {
			if channel.SnapshotID != nil {
				option.Channels = append(option.Channels, channel.Name)
			}
		}
		if len(option.Channels) > 0 {
			list = append(list, option)
		}
	}
	return list, nil
}

func (h *Handler) PreviewInstallSetup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}
	var request struct {
		Setup         *unattended.Form `json:"setup"`
		ImageFilename string           `json:"image_filename"`
		MAC           string           `json:"mac"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Setup == nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Invalid request body"})
		return
	}
	var previous *models.InstallSetup
	if id, err := strconv.ParseUint(r.URL.Query().Get("copy_from"), 10, 32); err == nil {
		if saved, err := h.storage.GetDeploymentProfile(uint(id)); err == nil {
			previous = saved.Setup
		}
	}
	setup, err := request.Setup.Setup(previous, h.vault)
	if err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: err.Error()})
		return
	}
	image, err := h.storage.GetImage(request.ImageFilename)
	if err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Choose an image to see its answer file"})
		return
	}
	var client *models.Client
	if request.MAC != "" {
		if client, err = h.storage.GetClient(normaliseMAC(request.MAC)); err != nil {
			h.sendJSON(w, http.StatusNotFound, Response{Success: false, Error: "Client not found"})
			return
		}
	}
	content, err := h.InstallOrders().Preview(setup, image, client)
	if err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: err.Error()})
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Data: map[string]string{"content": content}})
}

type InstallJobs struct {
	Orders *unattended.Orders
}

var installJobStates = map[string]string{
	models.InstallStateWaiting:    jobs.StateQueued,
	models.InstallStateBooted:     jobs.StateRunning,
	models.InstallStateInstalling: jobs.StateRunning,
	models.InstallStateCompleted:  jobs.StateSucceeded,
	models.InstallStateFailed:     jobs.StateFailed,
	models.InstallStateCancelled:  jobs.StateCancelled,
}

func (s InstallJobs) Jobs() ([]jobs.Job, error) {
	records, err := s.Orders.Store.ListInstallRecords("", installJobsShown)
	if err != nil {
		return nil, err
	}
	clients, err := s.Orders.Store.ListClients()
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(clients))
	for _, client := range clients {
		names[client.MACAddress] = client.Name
	}
	list := []jobs.Job{}
	for _, record := range records {
		if !record.Ordered {
			continue
		}
		job := jobs.Job{
			ID: strconv.FormatUint(uint64(record.ID), 10), Kind: "install", Target: record.MACAddress, Title: record.ImageName,
			Source: names[record.MACAddress], State: installJobStates[record.State], CreatedAt: record.CreatedAt, FinishedAt: record.FinishedAt,
			CanCancel: record.Open(),
		}
		if job.Source == "" {
			job.Source = record.MACAddress
		}
		if record.State != models.InstallStateWaiting {
			job.StartedAt = &record.BootedAt
		}
		switch record.State {
		case models.InstallStateWaiting:
			job.Stage = "waiting_for_client"
		case models.InstallStateBooted:
			job.Stage = "starting_installer"
		case models.InstallStateInstalling:
			job.Stage = "installing"
		case models.InstallStateCompleted:
			job.Percent = 100
		case models.InstallStateFailed:
			job.Error = record.Message
		}
		if !record.Open() && job.FinishedAt == nil {
			job.FinishedAt = &record.CreatedAt
		}
		list = append(list, job)
	}
	return list, nil
}

func (s InstallJobs) Cancel(id string) error {
	number, err := strconv.ParseUint(id, 10, 32)
	if err != nil {
		return jobs.ErrNotFound
	}
	if _, err := s.Orders.Cancel(uint(number), ""); err != nil {
		return jobs.ErrNotActive
	}
	return nil
}

func (InstallJobs) Retry(string) error { return jobs.ErrNotRetryable }
