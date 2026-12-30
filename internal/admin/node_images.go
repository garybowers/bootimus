package admin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"bootimus/internal/auth"
	"bootimus/internal/download"
	"bootimus/internal/jobs"
	"bootimus/internal/kubernetes"
	"bootimus/internal/models"
	"bootimus/internal/pathsafe"
	"bootimus/internal/storage"
	"bootimus/internal/unattended"
	"bootimus/internal/webhook"
	"bootimus/internal/wol"

	"gorm.io/gorm"
)

const (
	nodeImageStall     = 5 * time.Minute
	nodeImageFileLimit = 4 << 30
	importBodyLimit    = 64 << 10
)

var (
	revisionPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

	errNodeImageGone = errors.New("the node image no longer exists")
)

const diskJobRefusal = nodeRefusal("A disk imaging job is waiting or running on this machine; cancel it first")

type nodeRefusal string

func (reason nodeRefusal) Error() string { return string(reason) }

type nodeImageView struct {
	ID          uint      `json:"id"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	Name        string    `json:"name"`
	Provider    string    `json:"provider"`
	Version     string    `json:"version"`
	ImageRef    string    `json:"image_ref"`
	Arch        string    `json:"arch,omitempty"`
	Factory     string    `json:"factory,omitempty"`
	SelfJoining bool      `json:"self_joining"`
	Downloaded  bool      `json:"downloaded"`
	NodeCount   int       `json:"node_count"`
}

func (h *Handler) shownNodeImage(r *http.Request, image *models.NodeImage, nodes int) nodeImageView {
	view := nodeImageViewOf(image, nodes)
	if !h.OpenAccess && !auth.IsAdminFromContext(r.Context()) && !kubernetes.PublicReference(image) {
		view.ImageRef = ""
	}
	return view
}

func nodeImageViewOf(image *models.NodeImage, nodes int) nodeImageView {
	view := nodeImageView{
		ID: image.ID, CreatedAt: image.CreatedAt, UpdatedAt: image.UpdatedAt, Name: image.Name, Provider: image.Provider,
		Version: image.Version, ImageRef: image.ImageRef, Arch: image.Arch, Factory: image.Factory,
		SelfJoining: image.SelfJoining, Downloaded: image.Downloaded, NodeCount: nodes,
	}
	if image.SelfJoining {
		view.ImageRef = ""
	}
	return view
}

type nodeImageJob struct {
	ImageID   uint   `json:"image_id"`
	Link      string `json:"link,omitempty"`
	NeedsLink bool   `json:"needs_link,omitempty"`
}

type pendingLink struct {
	job    nodeImageJob
	linked *kubernetes.LinkedImage
}

type nodeImageLinks struct {
	mu        sync.Mutex
	pending   map[uint]pendingLink
	revisions map[string]bool
}

func (l *nodeImageLinks) remember(job nodeImageJob, linked *kubernetes.LinkedImage) (restore func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.pending == nil {
		l.pending = map[uint]pendingLink{}
	}
	previous, existed := l.pending[job.ImageID]
	l.pending[job.ImageID] = pendingLink{job, linked}
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if !existed {
			delete(l.pending, job.ImageID)
			return
		}
		l.pending[job.ImageID] = previous
	}
}

func (l *nodeImageLinks) forget(imageID uint) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.pending, imageID)
}

func (l *nodeImageLinks) latest(imageID uint) nodeImageJob {
	l.mu.Lock()
	defer l.mu.Unlock()
	if pending, ok := l.pending[imageID]; ok {
		return pending.job
	}
	return nodeImageJob{ImageID: imageID}
}

func (l *nodeImageLinks) find(job nodeImageJob) *kubernetes.LinkedImage {
	l.mu.Lock()
	defer l.mu.Unlock()
	if pending, ok := l.pending[job.ImageID]; ok && job.Link != "" && pending.job.Link == job.Link {
		return pending.linked
	}
	return nil
}

func (l *nodeImageLinks) begin(revision string) (end func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.revisions == nil {
		l.revisions = map[string]bool{}
	}
	l.revisions[revision] = true
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.revisions, revision)
	}
}

func (l *nodeImageLinks) unfinished() map[string]bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	revisions := make(map[string]bool, len(l.revisions))
	for revision := range l.revisions {
		revisions[revision] = true
	}
	return revisions
}

func randomName() (string, error) {
	name := make([]byte, 16)
	if _, err := rand.Read(name); err != nil {
		return "", err
	}
	return hex.EncodeToString(name), nil
}

func (h *Handler) nodeImageRoot() string {
	return filepath.Join(h.dataDir, "node-images")
}

func (h *Handler) ImportNodeImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}
	var req struct {
		URL  string `json:"url"`
		Name string `json:"name"`
		ID   uint   `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, importBodyLimit)).Decode(&req); err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Invalid JSON body"})
		return
	}
	if !h.jobsReady(w) {
		return
	}
	var existing *models.NodeImage
	if req.ID != 0 {
		var err error
		if existing, err = h.storage.GetNodeImage(req.ID); err != nil {
			h.sendJSON(w, http.StatusNotFound, Response{Success: false, Error: "Node image not found"})
			return
		}
		if job, ok := h.Jobs.Latest(jobNodeImage, nodeImageTarget(req.ID)); ok && job.Active() {
			h.nodeImageBusy(w, job)
			return
		}
	}
	linked, err := kubernetes.ReadLink(r.Context(), req.URL)
	if err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: capitalise(err.Error())})
		return
	}
	image, err := h.prepareNodeImage(existing, linked, strings.TrimSpace(req.Name))
	if err != nil {
		status := http.StatusInternalServerError
		var refused nodeRefusal
		if errors.As(err, &refused) {
			status = http.StatusBadRequest
		}
		h.sendJSON(w, status, Response{Success: false, Error: err.Error()})
		return
	}
	link, err := randomName()
	if err != nil {
		h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: "Failed to prepare the download"})
		return
	}
	request := nodeImageJob{ImageID: image.ID, Link: link, NeedsLink: linked.Authenticated || image.Downloaded}
	restore := h.nodeImages.remember(request, linked)
	job, err := h.submitNodeImage(image, linked.Image.Factory, request)
	if err != nil {
		restore()
		if existing == nil {
			if deleteErr := h.storage.DeleteNodeImage(image.ID); deleteErr != nil {
				log.Printf("Admin: Could not remove node image %s after its download failed to start: %v", image.Name, deleteErr)
			}
		}
		h.nodeImageSubmitError(w, job, err)
		return
	}
	log.Printf("Admin: Node image %s added from a link (%s %s)", image.Name, image.Provider, linked.Image.Version)
	h.sendJSON(w, http.StatusAccepted, Response{Success: true, Message: "Download started", Data: map[string]interface{}{
		"image": nodeImageViewOf(image, h.nodeImageNodeCount(image.ID)), "job_id": job.ID,
	}})
}

func (h *Handler) nodeImageNodeCount(id uint) int {
	counts, err := h.storage.CountNodeImageNodes()
	if err != nil {
		return 0
	}
	return counts[id]
}

func (h *Handler) prepareNodeImage(existing *models.NodeImage, linked *kubernetes.LinkedImage, name string) (*models.NodeImage, error) {
	images, err := h.storage.ListNodeImages()
	if err != nil {
		return nil, err
	}
	taken := func(name string) bool {
		return slices.ContainsFunc(images, func(image *models.NodeImage) bool {
			return image.Name == name && (existing == nil || image.ID != existing.ID)
		})
	}
	if name != "" && taken(name) {
		return nil, nodeRefusal("Another node image already has this name")
	}
	if existing == nil {
		image := linked.Image
		if image.Name = name; name == "" {
			provider, ok := kubernetes.GetLinkProvider(image.Provider)
			if !ok {
				return nil, kubernetes.ErrLinkUnsupported
			}
			base := provider.DefaultName(&image)
			image.Name = base
			for number := 2; taken(image.Name); number++ {
				image.Name = fmt.Sprintf("%s %d", base, number)
			}
		}
		return &image, h.storage.CreateNodeImage(&image)
	}

	if existing.Provider != linked.Image.Provider {
		return nil, nodeRefusal("This link is for another kind of node image; add it as a new image")
	}
	if existing.Downloaded {
		if kubernetes.Arch(existing) != kubernetes.Arch(&linked.Image) {
			return nil, nodeRefusal("This link is for another type of processor; add it as a new image")
		}
		if existing.SelfJoining && !linked.Image.SelfJoining {
			return nil, nodeRefusal("This link holds no join settings, but the image it would replace does; add it as a new image")
		}
		if name == "" || name == existing.Name {
			return existing, nil
		}
		existing.Name = name
		return existing, h.storage.UpdateNodeImage(existing)
	}
	image := linked.Image
	image.ID, image.Name, image.CreatedAt = existing.ID, existing.Name, existing.CreatedAt
	if name != "" {
		image.Name = name
	}
	return &image, h.storage.UpdateNodeImage(&image)
}

func capitalise(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

func nodeImageTarget(id uint) string {
	return strconv.FormatUint(uint64(id), 10)
}

func (h *Handler) submitNodeImage(image *models.NodeImage, factory string, request nodeImageJob) (jobs.Job, error) {
	return h.Jobs.Submit(jobs.Request{
		Kind: jobNodeImage, Target: nodeImageTarget(image.ID), Title: image.Name, Source: jobs.Host(factory), Parameters: request,
	})
}

func (h *Handler) nodeImageBusy(w http.ResponseWriter, job jobs.Job) {
	h.sendJSON(w, http.StatusConflict, Response{
		Success: false, Error: "This node image is already being downloaded", Data: map[string]string{"reason": "in_progress", "job_id": job.ID},
	})
}

func (h *Handler) nodeImageSubmitError(w http.ResponseWriter, job jobs.Job, err error) {
	if errors.Is(err, jobs.ErrActive) {
		h.nodeImageBusy(w, job)
		return
	}
	h.jobError(w, err)
}

func (h *Handler) DownloadNodeImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}
	image, ok := h.nodeImageFromQuery(w, r)
	if !ok || !h.jobsReady(w) {
		return
	}
	source, err := nodeImageSource(image)
	if err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: err.Error()})
		return
	}
	request := nodeImageJob{ImageID: image.ID}
	if !image.Downloaded {
		request = h.nodeImages.latest(image.ID)
	}
	job, err := h.submitNodeImage(image, source, request)
	if err != nil {
		h.nodeImageSubmitError(w, job, err)
		return
	}
	h.sendJSON(w, http.StatusAccepted, Response{Success: true, Message: "Download started", Data: map[string]string{"job_id": job.ID}})
}

func nodeImageSource(image *models.NodeImage) (string, error) {
	provider, err := kubernetes.GetProvider(image.Provider)
	if err != nil {
		return "", err
	}
	assets, err := provider.Assets(image)
	if err != nil {
		return "", err
	}
	if linked, ok := kubernetes.GetLinkProvider(image.Provider); ok {
		return linked.Address(image), nil
	}
	return assets[0].URL, nil
}

func (h *Handler) runNodeImageDownload(ctx context.Context, run *jobs.Run) error {
	var request nodeImageJob
	if err := run.Decode(&request); err != nil {
		return errors.New("the download settings cannot be read")
	}
	image, err := h.storage.GetNodeImage(request.ImageID)
	if err != nil {
		return errNodeImageGone
	}
	run.Stage(stageDownloading)
	linked, err := h.linkedNodeImage(ctx, image, request)
	if err != nil {
		return err
	}
	revision, err := randomName()
	if err != nil {
		return err
	}
	directory := filepath.Join(h.nodeImageRoot(), revision)
	defer h.nodeImages.begin(revision)()
	log.Printf("Admin: Downloading node image %s", image.Name)
	if err := h.fetchNodeImage(ctx, run, linked, directory); err != nil {
		removeRevision(directory)
		return nodeImageFailure(ctx, err, linked.Authenticated)
	}

	run.Stage(stageSaving)
	if err := h.activateNodeImage(ctx, request.ImageID, revision, linked); err != nil {
		removeRevision(directory)
		return err
	}
	h.nodeImages.forget(request.ImageID)
	log.Printf("Admin: Node image %s is ready", image.Name)
	return nil
}

func (h *Handler) linkedNodeImage(ctx context.Context, image *models.NodeImage, request nodeImageJob) (*kubernetes.LinkedImage, error) {
	if linked := h.nodeImages.find(request); linked != nil {
		return linked, nil
	}
	if request.NeedsLink {
		return nil, errors.New("the link is not kept; paste the link again")
	}
	if provider, ok := kubernetes.GetLinkProvider(image.Provider); ok {
		return provider.ReadImage(ctx, image)
	}
	provider, err := kubernetes.GetProvider(image.Provider)
	if err != nil {
		return nil, err
	}
	assets, err := provider.Assets(image)
	if err != nil {
		return nil, err
	}
	linked := &kubernetes.LinkedImage{Image: *image}
	for _, asset := range assets {
		linked.Assets = append(linked.Assets, kubernetes.Asset{URL: asset.URL, Path: path.Base(asset.Path)})
	}
	return linked, nil
}

type sharedProgress struct {
	mu     sync.Mutex
	done   []int64
	total  []int64
	report func(done, total int64)
}

func (p *sharedProgress) of(file int) func(done, total int64) {
	return func(done, total int64) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.done[file], p.total[file] = done, total
		var sumDone, sumTotal int64
		known := true
		for i := range p.done {
			sumDone += p.done[i]
			sumTotal += p.total[i]
			known = known && p.total[i] > 0
		}
		if !known {
			sumTotal = 0
		}
		p.report(sumDone, sumTotal)
	}
}

func (h *Handler) fetchNodeImage(ctx context.Context, run *jobs.Run, linked *kubernetes.LinkedImage, directory string) error {
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return err
	}
	stall := h.stallTimeout
	if stall <= 0 {
		stall = nodeImageStall
	}
	parent := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	progress := &sharedProgress{done: make([]int64, len(linked.Assets)), total: make([]int64, len(linked.Assets)), report: run.Progress}
	results := make(chan error, len(linked.Assets))
	for i, asset := range linked.Assets {
		go func() {
			result, err := download.ToFile(ctx, asset.URL, filepath.Join(directory, asset.Path), download.Options{
				StallTimeout: stall, Progress: progress.of(i), Limit: nodeImageFileLimit, RefuseHTML: true, Redirect: download.SafeRedirect,
			})
			if err == nil && result.Bytes == 0 {
				err = download.ErrIncomplete
			}
			results <- err
		}()
	}
	var failure error
	for range linked.Assets {
		if err := <-results; err != nil && failure == nil {
			failure = err
			cancel()
		}
	}
	if parent.Err() != nil {
		return parent.Err()
	}
	return failure
}

func nodeImageFailure(ctx context.Context, err error, authenticated bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	for _, known := range []error{download.ErrStalled, download.ErrIncomplete, download.ErrNoSpace, download.ErrTooLarge, download.ErrWebPage, download.ErrUnsafeRedirect} {
		if errors.Is(err, known) {
			return err
		}
	}
	var status *download.StatusError
	if errors.As(err, &status) {
		if authenticated && (status.Code == http.StatusUnauthorized || status.Code == http.StatusForbidden) {
			return kubernetes.ErrLinkRefused
		}
		return fmt.Errorf("the image files could not be downloaded: HTTP %d", status.Code)
	}
	var file *fs.PathError
	if errors.As(err, &file) {
		return fmt.Errorf("the image files could not be saved: %w", file.Err)
	}
	var network net.Error
	if errors.As(err, &network) {
		return errors.New("the server holding the image files cannot be reached")
	}
	return errors.New("the image files could not be downloaded")
}

func (h *Handler) activateNodeImage(ctx context.Context, id uint, revision string, linked *kubernetes.LinkedImage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	image, err := h.storage.GetNodeImage(id)
	if err != nil {
		return errNodeImageGone
	}
	previous := *image
	image.Version, image.ImageRef, image.Arch, image.Factory = linked.Image.Version, linked.Image.ImageRef, linked.Image.Arch, linked.Image.Factory
	image.SelfJoining, image.KernelArgs = linked.Image.SelfJoining, linked.Image.KernelArgs
	image.Revision, image.Downloaded = revision, true
	image.Name = h.renamedNodeImage(&previous, image)
	if err := h.storage.UpdateNodeImage(image); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errNodeImageGone
		}
		log.Printf("Admin: Node image %s could not be saved: %v", previous.Name, err)
		return errors.New("the node image could not be saved")
	}
	h.removeUnusedRevisions()
	h.removeEarlierLayout(&previous)
	return nil
}

func (h *Handler) renamedNodeImage(previous, image *models.NodeImage) string {
	provider, ok := kubernetes.GetLinkProvider(image.Provider)
	if !ok || previous.Version == image.Version {
		return previous.Name
	}
	number, automatic := strings.CutPrefix(previous.Name, provider.DefaultName(previous))
	if !automatic {
		return previous.Name
	}
	name := provider.DefaultName(image) + number
	images, err := h.storage.ListNodeImages()
	if err != nil || slices.ContainsFunc(images, func(other *models.NodeImage) bool { return other.Name == name }) {
		return previous.Name
	}
	return name
}

func removeRevision(directory string) {
	if !revisionPattern.MatchString(filepath.Base(directory)) {
		return
	}
	if err := os.RemoveAll(directory); err != nil {
		log.Printf("Node images: could not remove unused files: %v", pathProblem(err))
	}
}

func pathProblem(err error) error {
	var file *fs.PathError
	if errors.As(err, &file) {
		return file.Err
	}
	return err
}

func (h *Handler) removeUnusedRevisions() {
	entries, err := os.ReadDir(h.nodeImageRoot())
	if err != nil {
		return
	}
	used := h.nodeImages.unfinished()
	images, err := h.storage.ListNodeImages()
	if err != nil {
		log.Printf("Node images: could not look for unused files: %v", err)
		return
	}
	for _, image := range images {
		used[image.Revision] = true
	}
	for _, entry := range entries {
		if entry.IsDir() && revisionPattern.MatchString(entry.Name()) && !used[entry.Name()] {
			removeRevision(filepath.Join(h.nodeImageRoot(), entry.Name()))
		}
	}
}

func (h *Handler) removeEarlierLayout(image *models.NodeImage) {
	if image.Revision != "" {
		return
	}
	provider, err := kubernetes.GetProvider(image.Provider)
	if err != nil {
		return
	}
	assets, err := provider.Assets(image)
	if err != nil {
		return
	}
	images, err := h.storage.ListNodeImages()
	if err != nil {
		return
	}
	for _, other := range images {
		if other.Revision == "" && other.Provider == image.Provider && other.Version == image.Version && other.ImageRef == image.ImageRef {
			return
		}
	}
	for _, asset := range assets {
		file, ok := pathsafe.Join(h.nodeImageRoot(), asset.Path)
		if !ok {
			return
		}
		for _, leftover := range []string{file, file + ".partial"} {
			if err := os.Remove(leftover); err != nil && !os.IsNotExist(err) {
				log.Printf("Node images: could not remove unused files: %v", pathProblem(err))
			}
		}
	}
	directory, ok := pathsafe.Join(h.nodeImageRoot(), path.Dir(assets[0].Path))
	for ok && directory != filepath.Clean(h.nodeImageRoot()) && os.Remove(directory) == nil {
		directory = filepath.Dir(directory)
	}
}

func (h *Handler) DeleteNodeImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete && r.Method != http.MethodPost {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}
	image, ok := h.nodeImageFromQuery(w, r)
	if !ok {
		return
	}
	if err := h.storage.DeleteNodeImage(image.ID); err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: capitalise(err.Error())})
		return
	}
	h.nodeImages.forget(image.ID)
	if h.Jobs != nil {
		if job, ok := h.Jobs.Latest(jobNodeImage, nodeImageTarget(image.ID)); ok {
			if job.Active() {
				h.Jobs.Cancel(job.ID)
			} else {
				h.Jobs.Dismiss(job.ID)
			}
		}
	}
	h.removeUnusedRevisions()
	h.removeEarlierLayout(image)
	log.Printf("Admin: Node image deleted - %s", image.Name)
	h.sendJSON(w, http.StatusOK, Response{Success: true, Message: "Node image deleted"})
}

func (h *Handler) NodeImageNodes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}
	var id uint
	if r.URL.Query().Get("id") != "" {
		image, ok := h.nodeImageFromQuery(w, r)
		if !ok {
			return
		}
		id = image.ID
	}
	nodes, err := h.storage.ListNodeImageNodes(id)
	if err != nil {
		h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: err.Error()})
		return
	}
	h.sendJSON(w, http.StatusOK, Response{Success: true, Data: nodes})
}

type nodeAssignment struct {
	MAC   string `json:"mac"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

func (h *Handler) AssignNodesToImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}
	var req struct {
		NodeImageID uint     `json:"node_image_id"`
		MACs        []string `json:"macs"`
		Reboot      bool     `json:"reboot"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Invalid JSON body"})
		return
	}
	image, err := h.storage.GetNodeImage(req.NodeImageID)
	if err != nil {
		h.sendJSON(w, http.StatusNotFound, Response{Success: false, Error: "Node image not found"})
		return
	}
	var macs []string
	for _, mac := range req.MACs {
		if mac = normaliseMAC(mac); mac != "" && !slices.Contains(macs, mac) {
			macs = append(macs, mac)
		}
	}
	if len(macs) == 0 || len(macs) > maxInstallOrders {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: fmt.Sprintf("Choose between 1 and %d machines", maxInstallOrders)})
		return
	}
	if err := bootableNodeImage(image); err != nil {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: err.Error()})
		return
	}
	results := make([]nodeAssignment, 0, len(macs))
	assigned := 0
	for _, mac := range macs {
		result := nodeAssignment{MAC: mac}
		if err := h.assignNodeToImage(mac, image); err != nil {
			result.Error = err.Error()
		} else {
			result.OK = true
			assigned++
			if req.Reboot {
				if err := wol.SendMagicPacket(mac, h.wolBroadcastAddr); err != nil {
					result.Error = fmt.Sprintf("Assigned, but Wake-on-LAN failed: %v", err)
				}
			}
		}
		results = append(results, result)
	}
	h.sendJSON(w, http.StatusOK, Response{
		Success: true,
		Message: fmt.Sprintf("%d of %d machine(s) will boot this image on their next network boot", assigned, len(macs)),
		Data:    map[string]interface{}{"results": results},
	})
}

func bootableNodeImage(image *models.NodeImage) error {
	if !image.Downloaded {
		return nodeRefusal("Download this node image first")
	}
	if !image.SelfJoining {
		return nodeRefusal("This node image holds no join settings; use it with a cluster")
	}
	return nil
}

func (h *Handler) assignNodeToImage(mac string, image *models.NodeImage) error {
	if address, err := net.ParseMAC(mac); err != nil || len(address) != 6 {
		return nodeRefusal("This is not a valid MAC address")
	}
	client, err := h.storage.GetClient(mac)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		client = &models.Client{MACAddress: mac, Enabled: true, ShowPublicImages: true}
		err = h.storage.CreateClient(client)
	}
	if err != nil {
		log.Printf("Admin: Node image assignment could not read client %s: %v", mac, err)
		return errors.New("The client could not be read or created")
	}
	if err := h.nodeImageRefusal(client); err != nil {
		return err
	}
	token, err := kubernetes.GenerateToken()
	if err != nil {
		return errors.New("Failed to generate node token")
	}
	err = h.storage.AssignNodeToImage(mac, image.ID, token, time.Now().Add(kubernetes.DefaultTokenTTL))
	switch {
	case errors.Is(err, storage.ErrDiskJobActive):
		return diskJobRefusal
	case errors.Is(err, storage.ErrNodeImageNotReady):
		return nodeRefusal("Download this node image first")
	case errors.Is(err, gorm.ErrRecordNotFound):
		return nodeRefusal("This machine changed in the meantime; try again")
	case err != nil:
		return err
	}
	log.Printf("Admin: Node %s will boot node image %s", mac, image.Name)
	h.fireEnrollmentEvent(webhook.EventNodeApproved, mac, client.Name, map[string]string{"node_image": image.Name})
	return nil
}

func (h *Handler) nodeImageRefusal(client *models.Client) error {
	if client.ClusterID != nil {
		return nodeRefusal("This machine belongs to a cluster; remove it from the cluster first")
	}
	if !client.Enabled {
		return nodeRefusal("This client is disabled")
	}
	order, err := h.storage.LatestInstallOrder(client.MACAddress)
	if err != nil {
		return err
	}
	if order != nil && order.Open() && (order.State != models.InstallStateWaiting || time.Since(order.CreatedAt) <= unattended.OrderLifetime) {
		return nodeRefusal("An unattended install is ordered or running on this machine; cancel it first")
	}
	return nil
}

func (h *Handler) bootNodeImageAgain(client *models.Client) (string, error) {
	image, err := h.storage.GetNodeImage(*client.NodeImageID)
	if err != nil {
		return "", nodeRefusal("The node image of this machine was not found")
	}
	if err := bootableNodeImage(image); err != nil {
		return "", err
	}
	if err := h.assignNodeToImage(client.MACAddress, image); err != nil {
		return "", err
	}
	return "The machine boots its node image again on its next network boot", nil
}
