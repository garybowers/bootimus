package server

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"bootimus/internal/autoinstall"
	"bootimus/internal/deployment"
	"bootimus/internal/models"
	"bootimus/internal/unattended"
)

const (
	installNoticeMs = 10000
	runningNoticeMs = 5000
)

func (s *Server) installOrders() *unattended.Orders {
	return &unattended.Orders{
		Store: s.config.Storage, ISODir: s.config.ISODir, Library: s.autoInstallLib, Vault: unattended.NewVault(s.config.DataDir),
		ServerURL: fmt.Sprintf("http://%s:%d", s.config.ServerAddr, s.config.HTTPPort),
	}
}

func (s *Server) latestOrder(client *models.Client) *models.InstallRecord {
	if client == nil || client.ID == 0 || s.config.Storage == nil {
		return nil
	}
	order, err := s.config.Storage.LatestInstallOrder(client.MACAddress)
	if err != nil {
		log.Printf("Unattended installs: cannot read the install of %s: %v", client.MACAddress, err)
		return nil
	}
	return order
}

func (s *Server) openOrder(client *models.Client, image *models.Image) *models.InstallRecord {
	order := s.latestOrder(client)
	if order == nil || !order.Open() || image == nil || order.ImageFilename != image.Filename {
		return nil
	}
	if order.State == models.InstallStateWaiting && time.Since(order.CreatedAt) > unattended.OrderLifetime {
		return nil
	}
	return order
}

func (s *Server) orderProfile(order *models.InstallRecord) (*models.DeploymentProfile, error) {
	if order.ProfileID == nil {
		return nil, nil
	}
	profile, err := s.config.Storage.GetDeploymentProfile(*order.ProfileID)
	if err != nil {
		return nil, errors.New("the deployment profile of this install no longer exists")
	}
	return profile, nil
}

func (s *Server) resolveOrder(order *models.InstallRecord, image *models.Image) (script, scriptType, source string, handled bool, err error) {
	profile, err := s.orderProfile(order)
	if err != nil {
		return "", "", "", true, err
	}
	if profile == nil {
		return "", "", "", false, nil
	}
	source = "profile:" + profile.Name
	if profile.Setup != nil {
		return "", unattended.AnswerType(image.Distro), source, true, nil
	}
	if profile.AutoInstallFile == "" || s.autoInstallLib == nil {
		return "", "", "", false, nil
	}
	script, err = s.autoInstallLib.ReadPath(profile.AutoInstallFile)
	return script, autoinstall.PathType(profile.AutoInstallFile), source, true, err
}

func (s *Server) serveSetupDocument(w http.ResponseWriter, r *http.Request, client *models.Client, image *models.Image, document string) bool {
	order := s.openOrder(client, image)
	if order == nil {
		return false
	}
	profile, err := s.orderProfile(order)
	if err != nil || profile == nil || profile.Setup == nil {
		return false
	}
	machine, err := s.installOrders().Machine(order, profile, image, client, s.clientGroupOf(client))
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return true
	}
	machine.UEFI = r.URL.Query().Get("platform") != "pcbios"
	content, err := machine.Document(document)
	if errors.Is(err, unattended.ErrNoDocument) {
		http.Error(w, "Unknown document", http.StatusNotFound)
		return true
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return true
	}
	contentType := "text/plain; charset=utf-8"
	if document == unattended.DocumentAnswer {
		contentType = autoinstall.ContentType(unattended.AnswerType(image.Distro))
		if r.Method != http.MethodHead {
			s.noteAutoInstallFetch(client.MACAddress, image)
		}
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprint(w, content)
	log.Printf("Unattended installs: served %s for %s to %s (profile: %s)", document, image.Filename, client.MACAddress, profile.Name)
	return true
}

func (s *Server) ensureFirstBootInstall(client *models.Client, eff deployment.Effective) {
	profile := eff.ActiveProfile()
	if !client.FirstBootPending() || !client.Enabled || profile == nil || profile.Setup == nil || eff.FirstBootAction != models.FirstBootActionInstall {
		return
	}
	placed, err := s.config.Storage.CountInstallOrders(client.MACAddress, profile.ID)
	if err != nil || placed > 0 {
		return
	}
	if _, err := s.installOrders().Place(unattended.Request{MAC: client.MACAddress, ProfileID: profile.ID, RequestedBy: unattended.FirstBoot}); err != nil {
		log.Printf("Unattended installs: first-boot install of %s not started: %v", client.MACAddress, err)
		return
	}
	s.logAndBroadcast("Client %s: deployment profile %s starts its first-boot install", client.MACAddress, profile.Name)
}

func (s *Server) installedByOrder(client *models.Client) bool {
	order := s.latestOrder(client)
	return order != nil && order.Started()
}

func (s *Server) dropsBootParam(order *models.InstallRecord, image *models.Image, client *models.Client) func(string) bool {
	profile, err := s.orderProfile(order)
	if err != nil || profile == nil || profile.Setup == nil {
		return nil
	}
	machine, err := s.installOrders().Machine(order, profile, image, client, nil)
	if err != nil {
		return nil
	}
	return machine.DropsBootParam
}

func (s *Server) bootOrder(mac string, commit bool) *models.InstallRecord {
	if s.config.Storage == nil {
		return nil
	}
	client, err := s.config.Storage.GetClient(mac)
	if err != nil {
		return nil
	}
	if commit {
		eff, _ := s.effectiveFor(client)
		s.ensureFirstBootInstall(client, eff)
	}
	order := s.latestOrder(client)
	if order == nil || !order.Open() || (order.State == models.InstallStateWaiting && time.Since(order.CreatedAt) > unattended.OrderLifetime) {
		return nil
	}
	return order
}

func (s *Server) renderInstall(result bootMenuRender, order *models.InstallRecord, remoteAddr string, commit bool) bootMenuRender {
	result.KnownClient, result.Kind, result.Profile = true, "unattended", order.ProfileName
	if client, err := s.config.Storage.GetClient(order.MACAddress); err == nil {
		result.ClientName = client.Name
	}
	image, err := s.config.Storage.GetImage(order.ImageFilename)
	if err != nil || !image.Enabled || image.BootMethod != "kernel" {
		if commit {
			s.finishInstall(order, models.InstallStateFailed, "the image was removed, disabled or lost its boot files before the install started", "")
		}
		result.Script = "#!ipxe\necho This install cannot start: its image is not available.\nsleep 5\nexit\n"
		return result
	}
	if commit {
		s.logAndBroadcast("Client %s: starting the unattended install of %s", order.MACAddress, image.Name)
	}
	script := s.generateIPXEMenuWithAccess([]models.Image{*image}, order.MACAddress, image.ID, 0, bootMenuAccess{imageID: image.ID})
	result.Script = installMenu(order, script)
	return result
}

func installMenu(order *models.InstallRecord, script string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "menu Unattended install - %s\n", ipxeText(order.ImageName))
	if order.ProfileName != "" {
		fmt.Fprintf(&sb, "item --gap -- Profile: %s\n", ipxeText(order.ProfileName))
	}
	sb.WriteString("item --gap -- This erases the disk of this machine.\n")
	sb.WriteString("item bootimus_install Install now\nitem bootimus_disk Not now, boot from the local disk\n")
	fmt.Fprintf(&sb, "choose --default bootimus_install --timeout %d bootimus_next || goto bootimus_disk\n", installNoticeMs)
	sb.WriteString("goto ${bootimus_next}\n" + localDiskSection + ":bootimus_install\n")
	return prependScript(sb.String(), script)
}

func runningMenu(order *models.InstallRecord, script string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "menu %s was installed on this machine or is being installed\n", ipxeText(order.ImageName))
	sb.WriteString("item bootimus_disk Continue from the local disk\nitem bootimus_menu Open the boot menu\n")
	fmt.Fprintf(&sb, "choose --default bootimus_disk --timeout %d bootimus_next || goto bootimus_disk\n", runningNoticeMs)
	sb.WriteString("goto ${bootimus_next}\n" + localDiskSection + ":bootimus_menu\n")
	return prependScript(sb.String(), script)
}

const localDiskSection = `:bootimus_disk
echo Booting from local disk...
set localboot 1
iseq ${platform} pcbios && sanboot --no-describe --drive 0x80 ||
exit
`

func prependScript(prefix, script string) string {
	return "#!ipxe\n\n" + prefix + strings.TrimPrefix(script, "#!ipxe\n")
}
