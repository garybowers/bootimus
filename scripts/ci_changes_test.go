package scripts

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestCIChanges(t *testing.T) {
	for _, tc := range []struct {
		name, event, files string
		want               []string
	}{
		{"documentation", "pull_request", "README.md\ndocs/en/admin.md\nwebsite/src/i18n/en.ts", nil},
		{"web page", "pull_request", "web/static/app.js", []string{"code", "ui"}},
		{"workflow", "pull_request", ".github/workflows/ci.yml", []string{"code"}},
		{"server route", "pull_request", "internal/server/server.go", []string{"code", "database", "ui"}},
		{"boot menu", "pull_request", "README.md\ninternal/server/menu.go", []string{"code", "boot", "database", "ui"}},
		{"bootloader", "pull_request", "bootloaders/default/ipxe.efi", []string{"code", "boot"}},
		{"dependency", "pull_request", "go.sum", []string{"code", "boot", "database", "docker", "ui"}},
		{"appliance", "pull_request", "appliance/build.sh", []string{"code", "appliance"}},
		{"release", "push", "README.md", []string{"code", "boot", "database", "docker", "ui", "appliance"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("bash", "ci-changes.sh")
			cmd.Env = append(os.Environ(), "EVENT_NAME="+tc.event, "CHANGED_FILES="+tc.files)
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, line := range strings.Fields(string(out)) {
				if name, ok := strings.CutSuffix(line, "=true"); ok {
					got = append(got, name)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("jobs = %v, want %v", got, tc.want)
			}
		})
	}
}
