package unattended

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"bootimus/internal/autoinstall"
	"bootimus/internal/models"
)

const (
	FirmwareUEFI = "uefi"
	FirmwareBIOS = "bios"

	SecretsNone      = ""
	SecretsHashed    = "hashed"
	SecretsPasswords = "passwords"

	hostnameVariable = "INSTALL_HOSTNAME"
)

var (
	ErrNoSettings     = errors.New("this file has no saved settings, so it can only be edited as a file")
	ErrLockedSettings = errors.New("the settings of this file cannot be read on this server, so it can only be edited as a file")
)

var answerExtensions = map[string]string{
	autoinstall.TypeAutoinstall: ".yaml", autoinstall.TypePreseed: ".cfg", autoinstall.TypeKickstart: ".ks",
	autoinstall.TypeScript: ".sh", autoinstall.TypeAutounattend: ".xml",
}

type AnswerFile struct {
	Setup     *models.InstallSetup `json:"setup"`
	Image     string               `json:"image"`
	Distro    string               `json:"distro"`
	Firmware  string               `json:"firmware,omitempty"`
	Generated string               `json:"generated"`
}

func (o *Orders) AnswerFile(setup *models.InstallSetup, image *models.Image, firmware string) (*AnswerFile, error) {
	if setup.System != models.InstallSystemWindows {
		firmware = ""
	} else if firmware == "" {
		firmware = FirmwareUEFI
	} else if firmware != FirmwareUEFI && firmware != FirmwareBIOS {
		return nil, fmt.Errorf("firmware must be %s or %s", FirmwareUEFI, FirmwareBIOS)
	}
	machine, err := o.Machine(&models.InstallRecord{}, &models.DeploymentProfile{Setup: setup}, image, nil, nil)
	if err != nil {
		return nil, err
	}
	machine.Standalone, machine.UEFI = true, firmware != FirmwareBIOS
	machine.Hostname, machine.CallbackURL, machine.DocumentURL = "{{"+hostnameVariable+"}}", "{{CALLBACK_URL}}", ""
	machine.ServerURL = "http://{{SERVER_ADDR}}:{{SERVER_PORT}}"
	content, err := machine.Document(DocumentAnswer)
	if err != nil {
		return nil, err
	}
	return &AnswerFile{Setup: setup, Image: image.Filename, Distro: image.Distro, Firmware: firmware, Generated: content}, nil
}

func (f *AnswerFile) Seal(vault *Vault) (string, error) {
	data, err := json.Marshal(f)
	if err != nil {
		return "", err
	}
	return vault.Seal(string(data))
}

func OpenAnswerFile(state string, vault *Vault) (*AnswerFile, error) {
	if state == "" {
		return nil, ErrNoSettings
	}
	data, err := vault.Open(state)
	if err != nil {
		return nil, ErrLockedSettings
	}
	var file AnswerFile
	if err := json.Unmarshal([]byte(data), &file); err != nil || file.Setup == nil {
		return nil, ErrLockedSettings
	}
	return &file, nil
}

func (f *AnswerFile) Secrets() string {
	secrets := SecretsNone
	if f.Setup.ProductKey != "" {
		secrets = SecretsPasswords
	}
	for _, account := range f.Setup.Accounts {
		if account.SealedPassword != "" {
			return SecretsPasswords
		}
		if account.PasswordHash != "" {
			secrets = SecretsHashed
		}
	}
	return secrets
}

func (f *AnswerFile) Extension() string {
	return answerExtensions[AnswerType(f.Distro)]
}

func (f *AnswerFile) CheckName(distro, filename string) error {
	if distro != f.Distro {
		return fmt.Errorf("these settings are for %s, not %s", f.Distro, distro)
	}
	if autoinstall.FileType(distro, filename) != AnswerType(distro) {
		return fmt.Errorf("the name of this file must end in %s", f.Extension())
	}
	return nil
}

func AddHostname(variables map[string]string, image *models.Image, client *models.Client, mac string) {
	name, distro := "", ""
	if client != nil {
		name = client.Name
	}
	if image != nil {
		distro = image.Distro
	}
	if mac != "" || name != "" {
		variables[hostnameVariable] = InstallHostname(distro, name, mac)
	}
}

func (o *Orders) FileDropsBootParam(image *models.Image, script string) func(string) bool {
	media := ReadMedia(image.Distro, filepath.Join(o.ISODir, strings.TrimSuffix(image.Filename, filepath.Ext(image.Filename)), "iso"))
	if !media.HasInstaller {
		return nil
	}
	namesSource := strings.Contains("\n"+script, "\nurl ")
	return func(param string) bool {
		if strings.HasPrefix(param, "inst.repo=") {
			return namesSource
		}
		return strings.HasPrefix(param, "root=live:") || param == "rd.live.image"
	}
}
