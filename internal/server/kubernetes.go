package server

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"bootimus/internal/kubernetes"
	"bootimus/internal/models"

	_ "bootimus/internal/kubernetes/flatcar"
	_ "bootimus/internal/kubernetes/talos"
	"bootimus/internal/webhook"
)

const hiddenFromPreview = "hidden"

func (s *Server) provisionAssetDir() string {
	return filepath.Join(s.config.DataDir, "node-images")
}

func (s *Server) provisionBootContext(client *models.Client) kubernetes.BootContext {
	base := fmt.Sprintf("http://%s:%d", s.config.ServerAddr, s.config.HTTPPort)
	retry := fmt.Sprintf("%s/menu.ipxe?mac=%s", base, client.MACAddress)
	if client.NodeImageID != nil {
		retry = base + "/node-boot" + nodeQuery(client)
	}
	return kubernetes.BootContext{
		AssetBaseURL: base + "/node-images",
		AssetQuery:   nodeQuery(client),
		ConfigURL:    fmt.Sprintf("%s/machineconfig?m=${net0/mac}&u=${uuid}&t=%s", base, client.EnrollmentToken),
		RetryURL:     retry,
	}
}

func nodeQuery(client *models.Client) string {
	return fmt.Sprintf("?m=%s&t=%s", client.MACAddress, client.EnrollmentToken)
}

func (s *Server) nodeImageOf(client *models.Client) (*models.NodeImage, *models.Cluster, error) {
	if client.NodeImageID != nil {
		image, err := s.config.Storage.GetNodeImage(*client.NodeImageID)
		if err != nil {
			return nil, nil, fmt.Errorf("node image lookup failed: %w", err)
		}
		return image, nil, nil
	}
	if client.ClusterID == nil {
		return nil, nil, errors.New("client has no cluster or node image")
	}
	cluster, err := s.config.Storage.GetCluster(*client.ClusterID)
	if err != nil {
		return nil, nil, fmt.Errorf("cluster lookup failed: %w", err)
	}
	if cluster.NodeImageID == nil {
		return nil, nil, fmt.Errorf("cluster %s has no node image", cluster.Name)
	}
	image, err := s.config.Storage.GetNodeImage(*cluster.NodeImageID)
	if err != nil {
		return nil, nil, fmt.Errorf("node image lookup failed: %w", err)
	}
	return image, cluster, nil
}

func (s *Server) provisionInstallScriptFor(client *models.Client) (string, bool) {
	return s.nodeScript(client, false)
}

func isNode(client *models.Client) bool {
	return client != nil && (client.ClusterID != nil || client.NodeImageID != nil)
}

func (s *Server) nodeScript(client *models.Client, preview bool) (string, bool) {
	if s.config.Storage == nil || !isNode(client) {
		return "", false
	}
	skip := func(reason error) (string, bool) {
		log.Printf("Provision boot for %s skipped: %v", client.MACAddress, reason)
		return "", false
	}
	if err := validateNodeBoot(client, client.EnrollmentToken); err != nil {
		return skip(err)
	}
	image, cluster, err := s.nodeImageOf(client)
	if err != nil {
		return skip(err)
	}
	if !image.Downloaded {
		return skip(fmt.Errorf("node image %s not downloaded", image.Name))
	}
	if preview {
		client, image = withoutNodeSecrets(client, image)
	}
	var script string
	if cluster == nil {
		provider, ok := kubernetes.GetLinkProvider(image.Provider)
		if !ok {
			return skip(fmt.Errorf("node image %s needs a cluster", image.Name))
		}
		script, err = provider.JoinScript(image, client, s.provisionBootContext(client))
	} else {
		var provider kubernetes.Provider
		if provider, err = kubernetes.GetProvider(image.Provider); err == nil {
			script, err = provider.InstallScript(image, cluster, client, s.provisionBootContext(client))
		}
	}
	if err != nil {
		return skip(err)
	}
	return script, true
}

func withoutNodeSecrets(client *models.Client, image *models.NodeImage) (*models.Client, *models.NodeImage) {
	shownClient, shownImage := *client, *image
	shownClient.EnrollmentToken = hiddenFromPreview
	if shownImage.Revision != "" {
		shownImage.Revision = hiddenFromPreview
	}
	if shownImage.SelfJoining {
		shownImage.KernelArgs = hiddenFromPreview
	}
	if !kubernetes.PublicReference(&shownImage) {
		shownImage.ImageRef = hiddenFromPreview
	}
	return &shownClient, &shownImage
}

func validateNodeBoot(client *models.Client, token string) error {
	if client == nil || client.NodeImageID == nil {
		return kubernetes.ValidateToken(client, token, time.Now())
	}
	if !client.Enabled {
		return errors.New("client is disabled")
	}
	booting := *client
	if booting.EnrollmentState == models.EnrollmentStateInstalled {
		booting.EnrollmentState = models.EnrollmentStateInstalling
	}
	return kubernetes.ValidateToken(&booting, token, time.Now())
}

func (s *Server) nodeRequest(w http.ResponseWriter, r *http.Request) *models.Client {
	if s.config.Storage == nil {
		http.NotFound(w, r)
		return nil
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return nil
	}
	mac := normaliseMenuMAC(r.URL.Query().Get("m"))
	client, err := s.config.Storage.GetClient(mac)
	if err == nil {
		err = validateNodeBoot(client, r.URL.Query().Get("t"))
	} else {
		err = errors.New("unknown client")
	}
	if err != nil {
		log.Printf("Node images: DENIED request for mac=%q from %s: %v", mac, r.RemoteAddr, err)
		http.Error(w, "Forbidden", http.StatusForbidden)
		return nil
	}
	return client
}

func (s *Server) handleNodeImageFile(w http.ResponseWriter, r *http.Request) {
	client := s.nodeRequest(w, r)
	if client == nil {
		return
	}
	image, cluster, err := s.nodeImageOf(client)
	if err != nil || !image.Downloaded {
		http.NotFound(w, r)
		return
	}
	provider, err := kubernetes.GetProvider(image.Provider)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	assets, err := provider.Assets(image)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	requested := strings.TrimPrefix(r.URL.Path, "/node-images/")
	position := slices.IndexFunc(assets, func(asset kubernetes.Asset) bool { return asset.Path == requested })
	if position < 0 {
		log.Printf("Node images: %s asked for a file that is not part of node image %s", client.MACAddress, image.Name)
		http.NotFound(w, r)
		return
	}
	name := path.Base(requested)
	fullPath, ok := pathWithin(s.provisionAssetDir(), requested)
	if !ok {
		http.NotFound(w, r)
		return
	}
	file, err := os.Open(fullPath)
	if err != nil {
		log.Printf("Node images: %s of node image %s is missing; download the image again", name, image.Name)
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("Range") == "" && r.Method == http.MethodGet {
		s.logAndBroadcast("Node images: serving %s of %s (%d MB) to %s (IP: %s)", name, image.Name, info.Size()>>20, client.MACAddress, r.RemoteAddr)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	sent := &sentCounter{ResponseWriter: w}
	http.ServeContent(sent, r, "", info.ModTime(), file)
	if cluster == nil && position == len(assets)-1 && r.Method == http.MethodGet && sent.reachedEnd(info.Size()) {
		s.nodeImageSent(client, image, r.RemoteAddr)
	}
}

type sentCounter struct {
	http.ResponseWriter
	status int
	sent   int64
	failed bool
}

func (c *sentCounter) WriteHeader(status int) {
	c.status = status
	c.ResponseWriter.WriteHeader(status)
}

func (c *sentCounter) Write(data []byte) (int, error) {
	written, err := c.ResponseWriter.Write(data)
	c.sent += int64(written)
	c.failed = c.failed || err != nil
	return written, err
}

func (c *sentCounter) ReadFrom(source io.Reader) (int64, error) {
	written, err := io.Copy(c.ResponseWriter, source)
	c.sent += written
	c.failed = c.failed || err != nil
	return written, err
}

func (c *sentCounter) reachedEnd(size int64) bool {
	if c.failed || size == 0 {
		return false
	}
	if err := http.NewResponseController(c.ResponseWriter).Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return false
	}
	switch c.status {
	case http.StatusOK:
		return c.sent == size
	case http.StatusPartialContent:
		var first, last, total int64
		_, err := fmt.Sscanf(c.Header().Get("Content-Range"), "bytes %d-%d/%d", &first, &last, &total)
		return err == nil && last == size-1 && c.sent == last-first+1
	}
	return false
}

func (s *Server) nodeImageSent(client *models.Client, image *models.NodeImage, remoteAddr string) {
	for _, from := range []string{models.EnrollmentStateApproved, models.EnrollmentStateInstalled} {
		changed, err := s.config.Storage.AdvanceNodeInstall(client.MACAddress, client.EnrollmentToken, from, models.EnrollmentStateInstalling)
		if err != nil {
			log.Printf("Node images: failed to mark %s installing: %v", client.MACAddress, err)
			return
		}
		if changed {
			s.logAndBroadcast("Client %s: node image %s was sent completely", client.MACAddress, image.Name)
			s.webhookNotifier.Fire(webhook.Event{
				Event: webhook.EventInstallStarted, MAC: client.MACAddress, ClientName: client.Name, IP: remoteAddr,
				Metadata: map[string]string{"node_image": image.Name},
			})
			return
		}
	}
}

func (s *Server) handleNodeBoot(w http.ResponseWriter, r *http.Request) {
	client := s.nodeRequest(w, r)
	if client == nil {
		return
	}
	if client.NodeImageID == nil {
		http.NotFound(w, r)
		return
	}
	script, ok := s.nodeScript(client, false)
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.logAndBroadcast("Client %s: serving its node image again", client.MACAddress)
	s.recordBoot(client.MACAddress, s.nodeBootName(client), nil, r.RemoteAddr)
	w.Header().Set("Content-Type", "text/plain")
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, script)
}

func (s *Server) nodeBootName(client *models.Client) string {
	if client.NodeImageID == nil {
		return "Cluster node install"
	}
	image, _, err := s.nodeImageOf(client)
	if err != nil {
		return "Node image"
	}
	return image.Name
}

func (s *Server) diskFallbackURL(client *models.Client, preview bool) string {
	if client == nil || client.NodeImageID == nil || client.EnrollmentState == models.EnrollmentStateApproved || validateNodeBoot(client, client.EnrollmentToken) != nil {
		return ""
	}
	if preview {
		shown := *client
		shown.EnrollmentToken = hiddenFromPreview
		client = &shown
	}
	return fmt.Sprintf("http://%s:%d/node-boot%s", s.config.ServerAddr, s.config.HTTPPort, nodeQuery(client))
}

func diskFallbackCommand(address string) string {
	if address == "" {
		return ""
	}
	return fmt.Sprintf("iseq ${platform} pcbios && chain --replace %s ||\n", address)
}

func (s *Server) renderNode(result *bootMenuRender, client *models.Client, remoteAddr string, commit bool) bool {
	if client == nil || client.EnrollmentState != models.EnrollmentStateApproved {
		return false
	}
	script, ok := s.nodeScript(client, !commit)
	if !ok {
		return false
	}
	if commit {
		s.logAndBroadcast("Client %s: approved node - serving install boot", client.MACAddress)
		s.recordBoot(client.MACAddress, s.nodeBootName(client), nil, remoteAddr)
	}
	effective, _ := s.effectiveFor(client)
	if profile := effective.ActiveProfile(); profile != nil {
		result.Profile = profile.Name
	}
	result.KnownClient, result.ClientName, result.Kind, result.Script = true, client.Name, "install", script
	return true
}

func (s *Server) finishNodeInstall(client *models.Client, remoteAddr string) {
	metadata := map[string]string{}
	changed, err := false, error(nil)
	if client.NodeImageID != nil {
		changed, err = s.config.Storage.AdvanceNodeInstall(client.MACAddress, client.EnrollmentToken, models.EnrollmentStateInstalling, models.EnrollmentStateInstalled)
		metadata["node_image"] = s.nodeBootName(client)
	} else {
		err = s.config.Storage.SetClientEnrollmentState(client.MACAddress, models.EnrollmentStateInstalled)
		changed = err == nil
	}
	if err != nil || !changed {
		return
	}
	s.logAndBroadcast("Client %s: install complete - node will default to local boot", client.MACAddress)
	s.webhookNotifier.Fire(webhook.Event{
		Event: webhook.EventInstallCompleted, MAC: client.MACAddress, ClientName: client.Name, IP: remoteAddr, Metadata: metadata,
	})
}

func (s *Server) approvedInventory(client *models.Client) (*models.HardwareInventory, error) {
	if client.ApprovedAt == nil {
		return s.config.Storage.GetLatestHardwareInventory(client.MACAddress)
	}
	return s.config.Storage.GetApprovedHardwareInventory(client.MACAddress, *client.ApprovedAt)
}

func (s *Server) handleMachineConfig(w http.ResponseWriter, r *http.Request) {
	if s.config.Storage == nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}

	mac := strings.ToLower(strings.ReplaceAll(r.URL.Query().Get("m"), "-", ":"))
	token := r.URL.Query().Get("t")
	uuid := r.URL.Query().Get("u")

	deny := func(reason string) {
		log.Printf("machineconfig: DENIED request for mac=%q from %s: %s", mac, r.RemoteAddr, reason)
		http.Error(w, "Forbidden", http.StatusForbidden)
	}

	client, err := s.config.Storage.GetClient(mac)
	if err != nil {
		deny("unknown client")
		return
	}
	if err := kubernetes.ValidateToken(client, token, time.Now()); err != nil {
		deny(err.Error())
		return
	}
	if inv, err := s.approvedInventory(client); err == nil && inv != nil {
		if err := kubernetes.ValidateUUID(inv.UUID, uuid); err != nil {
			deny(fmt.Sprintf("%v (expected inventory uuid, got %q)", err, uuid))
			return
		}
	}
	if client.ClusterID == nil {
		deny("client has no cluster assignment")
		return
	}
	cluster, err := s.config.Storage.GetCluster(*client.ClusterID)
	if err != nil {
		deny("cluster not found")
		return
	}
	if cluster.NodeImageID == nil {
		deny("cluster has no node image")
		return
	}
	nodeImage, err := s.config.Storage.GetNodeImage(*cluster.NodeImageID)
	if err != nil {
		deny("cluster node image not found")
		return
	}
	provider, err := kubernetes.GetProvider(nodeImage.Provider)
	if err != nil {
		deny(err.Error())
		return
	}

	rendered, contentType, err := provider.RenderConfig(cluster, client, s.config.ServerAddr)
	if err != nil {
		log.Printf("machineconfig: render failed for %s: %v", mac, err)
		http.Error(w, "Machine config render failed", http.StatusInternalServerError)
		return
	}

	if client.EnrollmentState == models.EnrollmentStateApproved {
		if err := s.config.Storage.SetClientEnrollmentState(mac, models.EnrollmentStateInstalling); err != nil {
			log.Printf("machineconfig: failed to mark %s installing: %v", mac, err)
		} else {
			s.webhookNotifier.Fire(webhook.Event{
				Event:      webhook.EventInstallStarted,
				MAC:        mac,
				ClientName: client.Name,
				IP:         r.RemoteAddr,
				Metadata:   map[string]string{"cluster": cluster.Name, "role": client.ClusterRole},
			})
		}
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(rendered)))
	w.Write(rendered)
	s.logAndBroadcast("Served machine config to %s (cluster: %s, role: %s, provider: %s)", mac, cluster.Name, client.ClusterRole, provider.Name())
}
