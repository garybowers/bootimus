package unattended

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"bootimus/internal/autoinstall"
	"bootimus/internal/deployment"
	"bootimus/internal/models"
	"bootimus/internal/storage"
)

const (
	OrderLifetime = 24 * time.Hour
	FirstBoot     = "first boot"
	previewToken  = "preview"
)

type Orders struct {
	Store     storage.Storage
	ISODir    string
	ServerURL string
	Library   *autoinstall.Library
	Vault     *Vault
}

type Request struct {
	MAC         string
	ProfileID   uint
	Image       string
	Hostname    string
	Disk        string
	RequestedBy string
}

func (o *Orders) Place(request Request) (*models.InstallRecord, error) {
	client, err := o.Store.GetClient(request.MAC)
	if err != nil {
		return nil, fmt.Errorf("%s is not a known client", request.MAC)
	}
	if !client.Enabled {
		return nil, errors.New("this client is disabled")
	}
	if client.ClusterID != nil {
		return nil, errors.New("this machine belongs to a Kubernetes cluster; reinstall it from the Kubernetes page")
	}
	if client.NodeImageID != nil {
		return nil, errors.New("this machine boots a node image; remove it from the Kubernetes page first")
	}
	if request.RequestedBy == FirstBoot && !client.FirstBootPending() {
		return nil, errors.New("the first boot of this machine is already used")
	}
	group := o.group(client)
	effective := deployment.Resolve(client, group, o.Store.GetDeploymentProfile)
	profile := effective.ActiveProfile()
	if request.ProfileID != 0 {
		if profile, err = o.Store.GetDeploymentProfile(request.ProfileID); err != nil {
			return nil, errors.New("the deployment profile was not found")
		}
	}
	filename := request.Image
	if filename == "" && profile != nil {
		filename = profile.ImageFilename
	}
	if filename == "" {
		return nil, errors.New("choose an image; the profile does not name one")
	}
	image, err := o.Store.GetImage(filename)
	if err != nil {
		return nil, fmt.Errorf("the image %s was not found", filename)
	}
	record := &models.InstallRecord{
		MACAddress: client.MACAddress, ImageFilename: image.Filename, ImageName: image.Name, Token: newToken(),
		State: models.InstallStateWaiting, BootedAt: time.Now(), Ordered: true, RequestedBy: request.RequestedBy,
		Hostname: strings.TrimSpace(request.Hostname), Disk: strings.TrimSpace(request.Disk),
	}
	if profile != nil {
		record.ProfileID, record.ProfileName = &profile.ID, profile.Name
	}
	if err := o.check(record, profile, image, client, group); err != nil {
		return nil, err
	}
	if err := o.Store.PlaceInstallOrder(record); err != nil {
		return nil, err
	}
	return record, nil
}

func (o *Orders) check(record *models.InstallRecord, profile *models.DeploymentProfile, image *models.Image, client *models.Client, group *models.ClientGroup) error {
	if err := CheckImage(image); err != nil {
		return err
	}
	if profile == nil || profile.Setup == nil {
		if record.Hostname != "" || record.Disk != "" {
			return errors.New("the hostname and disk can only be set for a profile that uses the install settings")
		}
		return o.checkFile(profile, image, client, group)
	}
	if err := CheckHostname(record.Hostname); err != nil {
		return err
	}
	if record.Disk != "" {
		if err := CheckDisk(profile.Setup.System, record.Disk); err != nil {
			return err
		}
	}
	machine, err := o.Machine(record, profile, image, client, group)
	if err != nil {
		return err
	}
	_, err = machine.Document(DocumentAnswer)
	return err
}

func CheckImage(image *models.Image) error {
	switch {
	case !image.Enabled:
		return fmt.Errorf("the image %s is disabled", image.Name)
	case image.Unfinished():
		return fmt.Errorf("the ISO of %s is not ready; finish it on the Images page first", image.Name)
	case image.BootMethod != "kernel" && image.Extracted:
		return fmt.Errorf("set the boot method of %s to Kernel/Initrd first; an unattended install needs it", image.Name)
	case image.BootMethod != "kernel":
		return fmt.Errorf("extract the boot files of %s first; an unattended install needs them", image.Name)
	case image.NetbootRequired && !image.NetbootAvailable:
		return fmt.Errorf("download the network boot files of %s first, on the Images page", image.Name)
	case SystemOf(image.Distro) == models.InstallSystemWindows && !image.SMBInstallEnabled:
		return fmt.Errorf("prepare %s for network installs first, with Patch SMB on the Images page", image.Name)
	}
	return nil
}

func (o *Orders) checkFile(profile *models.DeploymentProfile, image *models.Image, client *models.Client, group *models.ClientGroup) error {
	if profile != nil && profile.AutoInstallFile != "" {
		if o.Library == nil {
			return errors.New("the auto-install library is not available")
		}
		if _, err := o.Library.ReadPath(profile.AutoInstallFile); err != nil {
			return fmt.Errorf("the auto-install file %s of this profile was not found", profile.AutoInstallFile)
		}
		return nil
	}
	if client.AutoInstallFile != "" || image.AutoInstallFile != "" || (group != nil && group.AutoInstallFile != "") || (image.AutoInstallEnabled && image.AutoInstallScript != "") {
		return nil
	}
	return errors.New("nothing says how to install this machine; choose a profile with install settings or an auto-install file")
}

func (o *Orders) group(client *models.Client) *models.ClientGroup {
	if client.ClientGroupID == nil {
		return nil
	}
	group, err := o.Store.GetClientGroup(*client.ClientGroupID)
	if err != nil {
		return nil
	}
	return group
}

func (o *Orders) Machine(record *models.InstallRecord, profile *models.DeploymentProfile, image *models.Image, client *models.Client, group *models.ClientGroup) (Machine, error) {
	context := autoinstall.Context{MAC: record.MACAddress, Image: image, Client: client, Group: group}
	hostname := record.Hostname
	if hostname == "" {
		name := ""
		if client != nil {
			name = client.Name
		}
		hostname = Hostname(name, record.MACAddress)
	}
	variables := context.Variables()
	variables["HOSTNAME"] = hostname
	variables["SERVER_URL"] = o.ServerURL
	if address, err := url.Parse(o.ServerURL); err == nil {
		variables["SERVER_ADDR"], variables["SERVER_PORT"] = address.Hostname(), address.Port()
	}
	path := (&url.URL{Path: image.Filename}).EscapedPath()
	variables["IMAGE_URL"] = o.ServerURL + "/isos/" + path
	machine := Machine{
		Setup: profile.Setup, Distro: image.Distro, Hostname: hostname, Disk: record.Disk, ServerURL: o.ServerURL,
		DocumentURL: o.ServerURL + "/autoinstall/" + path + "/mac/" + record.MACAddress + "/",
		CallbackURL: o.ServerURL + "/install/callback?token=" + record.Token,
		Media:       ReadMedia(image.Distro, filepath.Join(o.ISODir, strings.TrimSuffix(image.Filename, filepath.Ext(image.Filename)), "iso")),
		UEFI:        true, Variables: variables, Vault: o.Vault,
	}
	if profile.Setup.Mirror == "" {
		return machine, nil
	}
	mirror, err := o.Store.GetPackageMirror(profile.Setup.Mirror)
	if err != nil {
		return machine, fmt.Errorf("the package mirror %s was not found", profile.Setup.Mirror)
	}
	channels, err := o.Store.ListPackageChannels(mirror.ID)
	if err != nil {
		return machine, err
	}
	if !mirror.Enabled || !slices.ContainsFunc(channels, func(c *models.PackageChannel) bool {
		return c.Name == profile.Setup.MirrorChannel && c.SnapshotID != nil
	}) {
		return machine, fmt.Errorf("the package mirror %s has nothing in its %s channel yet; sync the mirror and promote a snapshot to the channel", mirror.Name, profile.Setup.MirrorChannel)
	}
	if machine.Held, err = o.Store.ListPackagePins(mirror.ID); err != nil {
		return machine, err
	}
	machine.Mirror = mirror
	return machine, nil
}

func (o *Orders) Preview(setup *models.InstallSetup, image *models.Image, client *models.Client) (string, error) {
	record := &models.InstallRecord{MACAddress: "00:00:00:00:00:00", Token: previewToken}
	var group *models.ClientGroup
	if client != nil {
		record.MACAddress = client.MACAddress
		group = o.group(client)
	}
	machine, err := o.Machine(record, &models.DeploymentProfile{Setup: setup}, image, client, group)
	if err != nil {
		return "", err
	}
	machine.Masked = true
	return machine.Document(DocumentAnswer)
}

func (o *Orders) Cancel(id uint, by string) (*models.InstallRecord, error) {
	record, err := o.Store.GetInstallRecord(id)
	if err != nil || !record.Ordered {
		return nil, errors.New("the install was not found")
	}
	now := time.Now()
	record.State, record.FinishedAt, record.Message = models.InstallStateCancelled, &now, "cancelled"
	if by != "" {
		record.Message += " by " + by
	}
	changed, err := o.Store.ChangeInstallState(record, models.InstallStateWaiting, models.InstallStateBooted, models.InstallStateInstalling)
	if err != nil {
		return nil, err
	}
	if !changed {
		return nil, errors.New("this install has already finished")
	}
	return record, o.Store.SetClientInstallStatus(record.MACAddress, record.State, record.ImageName, now)
}

func newToken() string {
	random := make([]byte, 16)
	rand.Read(random)
	return hex.EncodeToString(random)
}
