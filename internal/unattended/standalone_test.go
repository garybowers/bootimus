package unattended

import (
	"encoding/xml"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"bootimus/internal/models"
)

func standaloneMachine(t *testing.T, distro string) Machine {
	t.Helper()
	m := testMachine(t, distro)
	m.Standalone, m.Hostname = true, "{{INSTALL_HOSTNAME}}"
	m.ServerURL, m.CallbackURL, m.DocumentURL = "http://{{SERVER_ADDR}}:{{SERVER_PORT}}", "{{CALLBACK_URL}}", ""
	return m
}

func TestStandaloneLinuxFilesCarryTheirScripts(t *testing.T) {
	for _, distro := range Distros() {
		if SystemOf(distro) != models.InstallSystemLinux {
			continue
		}
		t.Run(distro, func(t *testing.T) {
			m := standaloneMachine(t, distro)
			content := document(t, m, DocumentAnswer)
			for _, want := range []string{"{{INSTALL_HOSTNAME}}", "{{CALLBACK_URL}}", "add_account", "find_disks", "{{VAR.role}}", m.Setup.Accounts[0].Username} {
				if !strings.Contains(content, want) {
					t.Errorf("the file lacks %q", want)
				}
			}
			if strings.Contains(content, "{{HOSTNAME}}") {
				t.Error("the final commands would get the client name instead of the hostname")
			}
			if strings.Contains(content, "/autoinstall/") {
				t.Error("the file still fetches a script from the server")
			}
		})
	}
}

func TestStandalonePreseedScriptsComeBackWhole(t *testing.T) {
	m := standaloneMachine(t, "debian")
	content := document(t, m, DocumentAnswer)
	m.expand()
	path := filepath.Join(t.TempDir(), "answers")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{DocumentDisk: m.diskScript(), DocumentFinish: m.finishScript(), DocumentFinal: m.finalScript()} {
		out, err := exec.Command("sed", "-n", "s/^#"+name+"|//p", path).Output()
		if err != nil || string(out) != want {
			t.Errorf("%s changed on its way through the preseed file: %v", name, err)
		}
	}
}

func TestStandaloneArchScriptUnpacksItsScripts(t *testing.T) {
	m := standaloneMachine(t, "arch")
	checkShell(t, "bash", "arch", document(t, m, DocumentAnswer))
	placed := m.place(DocumentFinish)
	dir := t.TempDir()
	script := strings.ReplaceAll(placed, "/tmp/bootimus-", dir+"/bootimus-")
	if out, err := exec.Command("sh", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	got, err := os.ReadFile(filepath.Join(dir, "bootimus-"+DocumentFinal))
	if err != nil || string(got) != m.finalScript() {
		t.Errorf("the final script changed on its way through the file: %v", err)
	}
}

func TestStandaloneWindowsFileCarriesItsScript(t *testing.T) {
	m := standaloneMachine(t, "windows")
	m.Setup.Commands = "Write-Output 'a]]>b' {{VAR.role}}\n"
	content := document(t, m, DocumentAnswer)
	var parsed struct {
		Script   string `xml:"Extensions>Script"`
		Commands string `xml:"Extensions>Commands"`
		Command  string `xml:"settings>component>FirstLogonCommands>SynchronousCommand>CommandLine"`
		Name     string `xml:"settings>component>ComputerName"`
	}
	if err := xml.Unmarshal([]byte(content), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Commands != m.Setup.Commands || !strings.Contains(parsed.Script, "$finalCommands") || !strings.Contains(parsed.Script, "{{CALLBACK_URL}}") {
		t.Errorf("script %q, commands %q", parsed.Script, parsed.Commands)
	}
	if parsed.Name != "{{INSTALL_HOSTNAME}}" || len(parsed.Command) > 1024 || strings.Contains(parsed.Command, "/autoinstall/") {
		t.Errorf("name %q, command of %d characters: %s", parsed.Name, len(parsed.Command), parsed.Command)
	}
	m.Standalone = false
	if strings.Contains(document(t, m, DocumentAnswer), "Extensions") {
		t.Error("a one-time install does not need the embedded script")
	}
}
