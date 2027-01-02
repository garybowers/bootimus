package configfile

import (
	"fmt"
	"strings"
)

const (
	NoteAccountPassword    = "account_password"
	NoteProductKey         = "product_key"
	NoteBMCPassword        = "bmc_password"
	NoteCHAPPassword       = "chap_password"
	NoteReverseCHAP        = "reverse_chap_password"
	NoteBootPassword       = "boot_password"
	NoteAutoInstallScript  = "auto_install_script"
	NoteWebhook            = "webhook"
	NoteAutoInstallFile    = "auto_install_file"
	NoteBootloaderSet      = "bootloader_set"
	NoteImageMissing       = "image_missing"
	NoteImageDownload      = "image_download"
	NoteImageUnfinished    = "image_unfinished"
	NoteImageDiffers       = "image_differs"
	NoteDiskImage          = "disk_image"
	NoteToolMissing        = "tool_missing"
	NoteToolUnknown        = "tool_unknown"
	NoteMirrorLocation     = "mirror_location"
	NoteMirrorMoved        = "mirror_moved"
	NoteMirrorSync         = "mirror_sync"
	NoteScheduleSANMissing = "schedule_san_target"
)

type Note struct {
	Item
	Code    string `json:"code"`
	Detail  string `json:"detail,omitempty"`
	Message string `json:"message"`
}

func (n Note) text() string {
	switch n.Code {
	case NoteAccountPassword:
		return fmt.Sprintf("%s: enter the password for %s; the profile cannot install machines until then", n.Name, n.Detail)
	case NoteProductKey:
		return fmt.Sprintf("%s: enter the Windows product key", n.Name)
	case NoteBMCPassword:
		return fmt.Sprintf("%s: enter the remote management password", n.Name)
	case NoteCHAPPassword:
		return fmt.Sprintf("%s: enter the CHAP password", n.Name)
	case NoteReverseCHAP:
		return fmt.Sprintf("%s: enter the reverse CHAP password", n.Name)
	case NoteBootPassword:
		if n.Section == "menu" {
			return "Boot menu: set the boot password; the menu stays locked until then"
		}
		return fmt.Sprintf("%s: set the boot password; the image stays locked until then", n.Name)
	case NoteAutoInstallScript:
		return fmt.Sprintf("%s: add the auto-install script again", n.Name)
	case NoteWebhook:
		return "Set up the webhook again under Settings"
	case NoteAutoInstallFile:
		return fmt.Sprintf("%s: the auto-install file %s is not on this server", n.Name, n.Detail)
	case NoteBootloaderSet:
		return fmt.Sprintf("%s: the bootloader set %s is not on this server", n.Name, n.Detail)
	case NoteImageMissing:
		return fmt.Sprintf("%s: the file is not on this server; copy it into the ISO folder, or enter a download address on the Images page", n.Name)
	case NoteImageDownload:
		return fmt.Sprintf("%s: the file is not on this server; copy it into the ISO folder, or download it from %s", n.Name, n.Detail)
	case NoteImageUnfinished:
		return fmt.Sprintf("%s: the file is here; finish it on the Images page, which checks it and extracts the boot files", n.Name)
	case NoteImageDiffers:
		return fmt.Sprintf("%s: the file on this server is not the same as the one in the configuration file", n.Name)
	case NoteDiskImage:
		return fmt.Sprintf("%s: the disk image %s is not on this server, so the profile does not use it", n.Name, n.Detail)
	case NoteToolMissing:
		return fmt.Sprintf("%s: download the tool, then enable it", n.Name)
	case NoteToolUnknown:
		return fmt.Sprintf("%s: this server does not have this tool, so it was skipped", n.Name)
	case NoteMirrorLocation:
		return fmt.Sprintf("%s: the storage location %s is not on this server, so the mirror was skipped", n.Name, n.Detail)
	case NoteMirrorMoved:
		return fmt.Sprintf("%s: the file stores this mirror in %s; move it under Package Mirrors", n.Name, n.Detail)
	case NoteMirrorSync:
		return fmt.Sprintf("%s: sync the mirror to download its packages", n.Name)
	case NoteScheduleSANMissing:
		return fmt.Sprintf("%s: there is no SAN target called %s", n.Name, n.Detail)
	}
	return n.Name
}

func (im *importer) noteSecrets(after *state) {
	missing := func(code, section, name, detail string, path ...string) {
		if key := strings.Join(path, "/"); im.listed[key] && !after.held[key] {
			im.note(code, section, name, detail)
		}
	}
	d := im.document
	for _, p := range d.DeploymentProfiles {
		if p.Setup == nil {
			continue
		}
		for _, a := range p.Setup.Accounts {
			missing(NoteAccountPassword, "deployment_profiles", p.Name, a.Username, accountSecret(p.Name, a.Username)...)
		}
		missing(NoteProductKey, "deployment_profiles", p.Name, "", "deployment_profiles", p.Name, "product_key")
	}
	for _, c := range d.Clients {
		missing(NoteBMCPassword, "clients", orText(c.Name, c.MAC), "", "clients", c.MAC, "bmc_password")
	}
	for _, g := range d.ClientGroups {
		missing(NoteBMCPassword, "client_groups", g.Name, "", "client_groups", g.Name, "bmc_password")
	}
	for _, t := range d.SANTargets {
		missing(NoteCHAPPassword, "san_targets", t.Name, "", "san_targets", t.Name, "chap_password")
		missing(NoteReverseCHAP, "san_targets", t.Name, "", "san_targets", t.Name, "reverse_chap_password")
	}
	for _, i := range d.Images {
		if i.BootPasswordRequired && !after.held["images/"+i.Filename+"/boot_password"] {
			im.note(NoteBootPassword, "images", orText(i.Name, i.Filename), "")
		}
		missing(NoteAutoInstallScript, "images", orText(i.Name, i.Filename), "", "images", i.Filename, "auto_install_script")
	}
	if d.Menu != nil && d.Menu.BootPasswordRequired && !after.held["menu/boot_password"] {
		im.note(NoteBootPassword, "menu", "menu", "")
	}
	missing(NoteWebhook, "webhook", "webhook", "", "webhook")
}
