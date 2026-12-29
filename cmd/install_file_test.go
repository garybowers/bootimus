package cmd

import (
	"bytes"
	"strings"
	"testing"

	"bootimus/internal/autoinstall"
	"bootimus/internal/models"
	"bootimus/internal/storage/storagetest"
	"bootimus/internal/unattended"
)

func TestInstallFileIsPrintedOrSaved(t *testing.T) {
	store := storagetest.New(t)
	dir := t.TempDir()
	library, err := autoinstall.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	orders := &unattended.Orders{Store: store, ISODir: dir, Library: library, Vault: unattended.NewVault(dir), ServerURL: "http://10.0.0.1:8080"}
	form := unattended.Form{System: "linux", Language: "en_GB", Keyboard: "gb", Timezone: "Europe/London", Accounts: []unattended.AccountForm{{Username: "ops", Admin: true, Password: "correct horse"}}}
	setup, err := form.Setup(nil, orders.Vault)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateImage(&models.Image{Name: "Debian", Filename: "debian.iso", Enabled: true, Distro: "debian"}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateDeploymentProfile(&models.DeploymentProfile{Name: "web", ImageFilename: "debian.iso", Setup: setup}); err != nil {
		t.Fatal(err)
	}
	run := func(flags installFileFlags) (string, string, error) {
		cmd := newInstallFileCmd()
		var out, warnings bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&warnings)
		err := writeInstallFile(cmd, store, orders, "web", &flags)
		return out.String(), warnings.String(), err
	}
	out, warnings, err := run(installFileFlags{})
	if err != nil || !strings.Contains(out, "d-i passwd/root-login") || !strings.Contains(warnings, "password hashes") {
		t.Fatalf("printed %q, %q, %v", out, warnings, err)
	}
	if _, _, err := run(installFileFlags{save: "web.yaml"}); err == nil || !strings.Contains(err.Error(), ".cfg") {
		t.Errorf("a name with the wrong ending gave %v", err)
	}
	if out, _, err := run(installFileFlags{save: "web.cfg"}); err != nil || out != "" {
		t.Fatalf("save: %q, %v", out, err)
	}
	if _, _, err := run(installFileFlags{save: "web.cfg"}); err == nil {
		t.Error("an existing file was replaced without --force")
	}
	settings, err := library.ReadSettings("debian", "web.cfg")
	if err != nil {
		t.Fatal(err)
	}
	if file, err := unattended.OpenAnswerFile(settings.State, orders.Vault); err != nil || file.Setup.Accounts[0].Username != "ops" {
		t.Errorf("the settings did not come back: %v", err)
	}
}
