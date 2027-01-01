package unattended

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"bootimus/internal/autoinstall"
	"bootimus/internal/models"
)

const (
	DocumentAnswer = "user-data"
	DocumentDisk   = "disk.sh"
	DocumentFinish = "finish.sh"
	DocumentFinal  = "final.sh"
	DocumentLogon  = "final.ps1"

	maxHostname        = 63
	maxWindowsHostname = 15
)

var ErrNoDocument = errors.New("this install has no such document")

type Machine struct {
	Setup       *models.InstallSetup
	Distro      string
	Hostname    string
	Disk        string
	ServerURL   string
	DocumentURL string
	CallbackURL string
	Mirror      *models.PackageMirror
	Held        []*models.PackagePin
	Media       Media
	UEFI        bool
	Variables   map[string]string
	Vault       *Vault
	Masked      bool
	Standalone  bool
}

type generator struct {
	system     string
	answerType string
}

var generators = map[string]generator{
	"ubuntu":  {models.InstallSystemLinux, autoinstall.TypeAutoinstall},
	"debian":  {models.InstallSystemLinux, autoinstall.TypePreseed},
	"fedora":  {models.InstallSystemLinux, autoinstall.TypeKickstart},
	"rocky":   {models.InstallSystemLinux, autoinstall.TypeKickstart},
	"alma":    {models.InstallSystemLinux, autoinstall.TypeKickstart},
	"centos":  {models.InstallSystemLinux, autoinstall.TypeKickstart},
	"arch":    {models.InstallSystemLinux, autoinstall.TypeScript},
	"windows": {models.InstallSystemWindows, autoinstall.TypeAutounattend},
}

func SystemOf(distro string) string {
	return generators[distro].system
}

func AnswerType(distro string) string {
	return generators[distro].answerType
}

func Distros() []string {
	list := make([]string, 0, len(generators))
	for distro := range generators {
		list = append(list, distro)
	}
	slices.Sort(list)
	return list
}

func (m Machine) Document(name string) (string, error) {
	g, ok := generators[m.Distro]
	if !ok {
		return "", fmt.Errorf("a profile cannot install %s yet; use your own answer file", orUnknown(m.Distro))
	}
	if m.Setup == nil || m.Setup.System != g.system {
		return "", fmt.Errorf("this profile is not for %s", m.Distro)
	}
	if !m.Masked {
		for _, account := range m.Setup.Accounts {
			if account.PasswordMissing {
				return "", fmt.Errorf("the password for %s is not on this server; enter it in the deployment profile", account.Username)
			}
		}
	}
	m.expand()
	if name == DocumentAnswer {
		return m.answer(g.answerType)
	}
	if g.system == models.InstallSystemWindows {
		if name == DocumentLogon {
			return m.logonScript(), nil
		}
		return "", ErrNoDocument
	}
	switch name {
	case DocumentDisk:
		return m.diskScript(), nil
	case DocumentFinish:
		return m.finishScript(), nil
	case DocumentFinal:
		return m.finalScript(), nil
	}
	return "", ErrNoDocument
}

func (m Machine) answer(kind string) (string, error) {
	switch kind {
	case autoinstall.TypeAutoinstall:
		return ubuntuAnswer(m)
	case autoinstall.TypePreseed:
		return debianAnswer(m)
	case autoinstall.TypeKickstart:
		return kickstartAnswer(m)
	case autoinstall.TypeScript:
		return archAnswer(m)
	}
	return windowsAnswer(m)
}

func (m *Machine) expand() {
	setup := *m.Setup
	if m.Standalone {
		setup.Commands = strings.ReplaceAll(setup.Commands, "{{HOSTNAME}}", m.Hostname)
	} else {
		setup.Commands, _ = autoinstall.Render(setup.Commands, m.Variables)
	}
	if m.Masked {
		setup.Accounts = slices.Clone(setup.Accounts)
		for i := range setup.Accounts {
			if setup.Accounts[i].PasswordHash != "" {
				setup.Accounts[i].PasswordHash = "********"
			}
		}
	}
	m.Setup = &setup
}

func (m Machine) disk() (string, string) {
	if m.Disk != "" {
		return models.InstallDiskNamed, m.Disk
	}
	return m.Setup.DiskChoice, m.Setup.Disk
}

func (m Machine) mirrorBase() string {
	if m.Mirror == nil {
		return ""
	}
	return strings.TrimRight(m.ServerURL, "/") + "/mirror/" + m.Setup.Mirror + "/" + m.Setup.MirrorChannel
}

func (m Machine) locale() string { return m.Setup.Language + ".UTF-8" }

func (m Machine) wantsSSH() bool {
	return slices.ContainsFunc(m.Setup.Accounts, func(a models.InstallAccount) bool { return len(a.SSHKeys) > 0 })
}

func orUnknown(distro string) string {
	if distro == "" {
		return "an image whose distribution is not known"
	}
	return distro
}

var notInHostname = regexp.MustCompile(`[^a-z0-9-]+`)

func Hostname(name, mac string) string {
	host := strings.Trim(notInHostname.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-"), "-")
	if len(host) > maxHostname {
		host = strings.Trim(host[:maxHostname], "-")
	}
	if host != "" && strings.Trim(host, "0123456789") != "" {
		return host
	}
	return "host-" + shortMAC(mac)
}

func windowsHostname(host, mac string) string {
	if len(host) <= maxWindowsHostname {
		return host
	}
	return strings.Trim(host[:maxWindowsHostname-7], "-") + "-" + shortMAC(mac)
}

func InstallHostname(distro, name, mac string) string {
	host := Hostname(name, mac)
	if SystemOf(distro) == models.InstallSystemWindows {
		return windowsHostname(host, mac)
	}
	return host
}

func shortMAC(mac string) string {
	digits := strings.ReplaceAll(strings.ToLower(mac), ":", "")
	if len(digits) > 6 {
		digits = digits[len(digits)-6:]
	}
	return digits
}

func CheckHostname(name string) error {
	if name == "" || (len(name) <= maxHostname && Hostname(name, "") == name) {
		return nil
	}
	return errors.New("a hostname can only use lower-case letters, digits and hyphens")
}
