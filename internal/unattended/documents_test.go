package unattended

import (
	"encoding/binary"
	"encoding/xml"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf16"

	"bootimus/internal/models"

	yaml "go.yaml.in/yaml/v3"
)

func testMachine(t *testing.T, distro string) Machine {
	t.Helper()
	vault := NewVault(t.TempDir())
	form := linuxForm()
	if SystemOf(distro) == models.InstallSystemWindows {
		form = windowsForm()
	}
	form.Commands = "echo '{{HOSTNAME}}' $HOME \"{{VAR.role}}\"\n"
	return Machine{
		Setup: mustSetup(t, form, vault), Distro: distro, Hostname: "web-01", ServerURL: "http://10.0.0.1:8080",
		DocumentURL: "http://10.0.0.1:8080/autoinstall/a%20b.iso/mac/aa:bb:cc:dd:ee:ff/", CallbackURL: "http://10.0.0.1:8080/install/callback?token=abc",
		Media: Media{HasInstaller: true, HasPackages: true, Version: "10.3", Language: "en-US", Editions: []Edition{{Index: 1, Name: "Pro"}}}, UEFI: true,
		Variables: map[string]string{"HOSTNAME": "web-01", "MAC": "aa:bb:cc:dd:ee:ff", "VAR.role": "db"}, Vault: vault,
	}
}

func document(t *testing.T, m Machine, name string) string {
	t.Helper()
	content, err := m.Document(name)
	if err != nil {
		t.Fatalf("%s %s: %v", m.Distro, name, err)
	}
	return content
}

func checkShell(t *testing.T, shell, name, script string) {
	t.Helper()
	path, err := exec.LookPath(shell)
	if err != nil {
		t.Skipf("%s is not installed", shell)
	}
	command := exec.Command(path, "-n")
	command.Stdin = strings.NewReader(script)
	if out, err := command.CombinedOutput(); err != nil {
		t.Errorf("%s is not a valid script: %v\n%s\n%s", name, err, out, script)
	}
}

func TestEveryLinuxDocumentIsValid(t *testing.T) {
	for _, distro := range Distros() {
		if SystemOf(distro) != models.InstallSystemLinux {
			continue
		}
		m := testMachine(t, distro)
		answer := document(t, m, DocumentAnswer)
		for _, want := range []string{"web-01", "Europe/London", m.DocumentURL + DocumentDisk, m.DocumentURL + DocumentFinish} {
			if !strings.Contains(answer, want) {
				t.Errorf("%s answer lacks %q:\n%s", distro, want, answer)
			}
		}
		if strings.Contains(answer, "pa'ss") || strings.Contains(answer, "$6$") {
			t.Errorf("%s answer holds a password", distro)
		}
		if distro == "arch" {
			checkShell(t, "bash", "arch answer", answer)
		}
		if distro == "ubuntu" {
			var parsed struct {
				Autoinstall map[string]any `yaml:"autoinstall"`
			}
			if err := yaml.Unmarshal([]byte(answer), &parsed); err != nil || parsed.Autoinstall["version"] != 1 {
				t.Errorf("ubuntu answer = %v, %v", parsed, err)
			}
		}
		for _, name := range []string{DocumentDisk, DocumentFinish, DocumentFinal} {
			checkShell(t, "sh", distro+" "+name, document(t, m, name))
		}
		final := document(t, m, DocumentFinal)
		if !strings.Contains(final, "echo web-01 >/etc/hostname") {
			t.Errorf("%s: the installer may set the hostname too early, so the last script must set it", distro)
		}
		if !strings.Contains(final, "zone='Europe/London'") {
			t.Errorf("%s: Ubuntu does not apply the time zone itself, so the last script must set it", distro)
		}
		if !strings.Contains(final, `echo 'web-01' $HOME "db"`) {
			t.Errorf("%s commands were not filled in:\n%s", distro, final)
		}
	}
}

func TestWindowsDiskCheckCommands(t *testing.T) {
	answer := document(t, testMachine(t, "windows"), DocumentAnswer)
	commands := regexp.MustCompile(`<Path>(.*?)</Path>`).FindAllStringSubmatch(answer, -1)
	if len(commands) != 2 {
		t.Fatalf("found %d commands", len(commands))
	}
	for _, command := range commands {
		text := html.UnescapeString(command[1])
		if len(text) > 259 {
			t.Errorf("Windows Setup allows 259 characters, this has %d: %s", len(text), text)
		}
		if regexp.MustCompile(`[0-9]>`).MatchString(text) {
			t.Errorf("a digit right before > is read as a stream number, not as text: %s", text)
		}
	}
}

func TestUbuntuLVMUsesTheWholeDisk(t *testing.T) {
	m := testMachine(t, "ubuntu")
	if strings.Contains(document(t, m, DocumentAnswer), "sizing-policy") {
		t.Error("only LVM has a sizing policy")
	}
	m.Setup.Layout = models.InstallLayoutLVM
	if answer := document(t, m, DocumentAnswer); !strings.Contains(answer, "sizing-policy: all") {
		t.Errorf("LVM would leave part of the disk unused:\n%s", answer)
	}
}

func TestDiskChoices(t *testing.T) {
	m := testMachine(t, "debian")
	if script := document(t, m, DocumentDisk); !strings.Contains(script, "more than one disk") {
		t.Error("the default must refuse to guess between disks")
	}
	m.Setup.DiskChoice = models.InstallDiskFirst
	if script := document(t, m, DocumentDisk); strings.Contains(script, "more than one disk") {
		t.Error("choosing the first disk must not stop on several")
	}
	m.Disk = "/dev/nvme0n1"
	if script := document(t, m, DocumentDisk); !strings.Contains(script, "wanted='/dev/nvme0n1'") || strings.Contains(script, "/sys/block") {
		t.Error("a disk set for one machine must win over the profile")
	}
}

func TestNetworkMediaGetsAPackageSource(t *testing.T) {
	m := testMachine(t, "rocky")
	if m.DropsBootParam("inst.repo=http://x") || strings.Contains(document(t, m, DocumentAnswer), "url --") {
		t.Error("an image with packages must install from itself")
	}
	m.Media.HasPackages = false
	if !m.DropsBootParam("inst.repo=http://x") || !m.DropsBootParam("root=live:http://x") || m.DropsBootParam("inst.stage2=http://x") || !strings.Contains(document(t, m, DocumentAnswer), "repo=BaseOS-10.3") {
		t.Error("a network image must install from the distribution")
	}
	m.Media.HasInstaller = false
	if _, err := m.Document(DocumentAnswer); err == nil || !strings.Contains(err.Error(), "live") {
		t.Errorf("a live image = %v", err)
	}
	m.Media.HasInstaller = true
	m.Mirror = &models.PackageMirror{Name: "rocky", PackageMirrorConfig: models.PackageMirrorConfig{Format: "rpm", Repositories: []string{"BaseOS/{arch}/os", "AppStream/{arch}/os"}}}
	m.Setup.Mirror, m.Setup.MirrorChannel = "rocky", "stable"
	answer := document(t, m, DocumentAnswer)
	if !strings.Contains(answer, "url --url=http://10.0.0.1:8080/mirror/rocky/stable/BaseOS/x86_64/os/") || !strings.Contains(answer, "AppStream/x86_64/os/") {
		t.Errorf("mirror is not used:\n%s", answer)
	}
	m.Distro = "ubuntu"
	if _, err := m.Document(DocumentAnswer); err == nil {
		t.Error("an rpm mirror was accepted for Ubuntu")
	}
}

func TestHeldDebianPackagesReachTheInstalledSystem(t *testing.T) {
	m := testMachine(t, "debian")
	m.Mirror = &models.PackageMirror{Name: "debian", PackageMirrorConfig: models.PackageMirrorConfig{Format: "apt", Repositories: []string{"trixie"}, Components: []string{"main"}}}
	m.Setup.Mirror, m.Setup.MirrorChannel = "debian", "stable"
	if strings.Contains(m.repositoryScript(), "/etc/apt") {
		t.Error("package settings were written without a held package")
	}
	m.Held = []*models.PackagePin{{Channel: "stable", Name: "curl", Version: "8.1-2"}, {Channel: "testing", Name: "wget", Version: "1"}}
	if script := m.repositoryScript(); !strings.Contains(script, ">'/etc/apt/preferences.d/debian-holds'") || !strings.Contains(script, "Pin: version 8.1-2") || strings.Contains(script, "wget") {
		t.Errorf("script = %s", script)
	}
}

func TestWindowsAnswer(t *testing.T) {
	m := testMachine(t, "windows")
	answer := document(t, m, DocumentAnswer)
	if err := xml.Unmarshal([]byte(answer), new(struct{})); err != nil {
		t.Fatalf("not valid XML: %v\n%s", err, answer)
	}
	for _, want := range []string{
		"<ComputerName>web-01</ComputerName>", "<TimeZone>GMT Standard Time</TimeZone>", "<Name>Office Admin</Name>", "ABCDE-FGHIJ-KLMNO-PQRST-UVWXY",
		encodeWindowsPassword(`p<a&s"s`), "<Type>EFI</Type>", "echo select disk 1 &gt;", "|| exit 0)",
	} {
		if !strings.Contains(answer, want) {
			t.Errorf("answer lacks %q", want)
		}
	}
	m.UEFI = false
	m.Disk = "1"
	answer = document(t, m, DocumentAnswer)
	if strings.Contains(answer, "<Type>EFI</Type>") || !strings.Contains(answer, "<DiskID>1</DiskID>") || strings.Contains(answer, "select disk") {
		t.Error("BIOS answer or chosen disk is wrong")
	}
	m.Masked = true
	if answer = document(t, m, DocumentAnswer); strings.Contains(answer, "ABCDE-") || strings.Contains(answer, encodeWindowsPassword(`p<a&s"s`)) {
		t.Error("a preview shows secrets")
	}
	m.Media.Editions = []Edition{{Index: 1, Name: "Home"}, {Index: 6, Name: "Pro"}}
	if _, err := m.Document(DocumentAnswer); err == nil || !strings.Contains(err.Error(), "Home, Pro") {
		t.Errorf("an ambiguous edition = %v", err)
	}
	m.Setup.Edition = "pro"
	if answer = document(t, m, DocumentAnswer); !strings.Contains(answer, "<Value>6</Value>") {
		t.Error("the chosen edition is not used")
	}
	if _, err := m.Document(DocumentFinal); err != ErrNoDocument {
		t.Errorf("Linux script for Windows = %v", err)
	}
}

func TestReadMedia(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".treeinfo"), []byte("[general]\nfamily = Rocky Linux\nversion = 10.3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if media := ReadMedia("rocky", dir); media.HasPackages || media.Version != "10.3" {
		t.Errorf("media = %+v", media)
	}
	sources := filepath.Join(dir, "SOURCES")
	if err := os.Mkdir(sources, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sources, "LANG.INI"), []byte("[Available UI Languages]\r\nde-de = 3\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	units := utf16.Encode([]rune("\ufeff<WIM><IMAGE INDEX=\"1\"><NAME>Windows 11 Home</NAME></IMAGE><IMAGE INDEX=\"6\"><NAME>Windows 11 Pro</NAME><WINDOWS><EDITIONID>Professional</EDITIONID></WINDOWS></IMAGE></WIM>"))
	image := make([]byte, wimHeaderSize)
	copy(image, "MSWIM\x00\x00\x00")
	binary.LittleEndian.PutUint64(image[wimXMLOffset:], uint64(2*len(units))|2<<56)
	binary.LittleEndian.PutUint64(image[wimXMLOffset+8:], wimHeaderSize)
	for _, unit := range units {
		image = binary.LittleEndian.AppendUint16(image, unit)
	}
	if err := os.WriteFile(filepath.Join(sources, "INSTALL.WIM"), image, 0o644); err != nil {
		t.Fatal(err)
	}
	retail, volume := "AAAAA-AAAAA-AAAAA-AAAAA-AAAAA", "BBBBB-BBBBB-BBBBB-BBBBB-BBBBB"
	if err := os.WriteFile(filepath.Join(sources, "product.ini"), []byte("[cmi]\r\nprofessional="+retail+"\r\ngvlkprofessional="+volume+"\r\n[BuildInfo]\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	media := ReadMedia("windows", dir)
	if media.Language != "de-DE" || len(media.Editions) != 2 || media.Editions[0].SetupKey != "" ||
		media.Editions[1] != (Edition{Index: 6, Name: "Windows 11 Pro", ID: "Professional", SetupKey: retail}) {
		t.Errorf("media = %+v", media)
	}
	if err := os.WriteFile(filepath.Join(sources, "EI.CFG"), []byte("[Channel]\r\nvolume\r\n\r\n[VL]\r\n1\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	media = ReadMedia("windows", dir)
	if media.Editions[1].SetupKey != volume {
		t.Errorf("a volume image must use its volume setup key: %+v", media.Editions[1])
	}
	m := testMachine(t, "windows")
	m.Media, m.Setup.Edition, m.Setup.ProductKey = media, "Windows 11 Pro", ""
	if answer := document(t, m, DocumentAnswer); !strings.Contains(answer, "<Key>"+volume+"</Key>") {
		t.Errorf("without a key, Setup asks which edition to install:\n%s", answer)
	}
}

func TestInstallNeedsThePasswordsLeftOutOfAConfigurationFile(t *testing.T) {
	m := testMachine(t, "debian")
	m.Setup.Accounts[0].PasswordHash, m.Setup.Accounts[0].SealedPassword, m.Setup.Accounts[0].PasswordMissing = "", "", true
	if _, err := m.Document(DocumentAnswer); err == nil || !strings.Contains(err.Error(), "enter it in the deployment profile") {
		t.Errorf("Document without the password = %v", err)
	}
	m.Masked = true
	if _, err := m.Document(DocumentAnswer); err != nil {
		t.Errorf("preview without the password: %v", err)
	}
}
