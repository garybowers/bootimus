package unattended

import (
	"encoding/json"
	"strings"
	"testing"

	"bootimus/internal/models"
)

const testKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGPKSBJm3gwfEc7jkWKOZT3KCHCXLe1sQTXEUmHyjhcl lab"

func linuxForm() Form {
	return Form{
		System: models.InstallSystemLinux, Language: "en_GB", Keyboard: "gb", Timezone: "Europe/London",
		Accounts: []AccountForm{{Username: "ops", Admin: true, SSHKeys: []string{testKey}}, {Username: "student", Password: "pa'ss w$rd"}},
	}
}

func windowsForm() Form {
	return Form{
		System: models.InstallSystemWindows, Language: "en_GB", Keyboard: "gb", Timezone: "Europe/London", ProductKey: "abcde-fghij-klmno-pqrst-uvwxy",
		Accounts: []AccountForm{{Username: "Office Admin", Admin: true, Password: `p<a&s"s`}},
	}
}

func mustSetup(t *testing.T, form Form, vault *Vault) *models.InstallSetup {
	t.Helper()
	setup, err := form.Setup(nil, vault)
	if err != nil {
		t.Fatal(err)
	}
	return setup
}

func TestSetupNeverKeepsPasswordsAsText(t *testing.T) {
	vault := NewVault(t.TempDir())
	for name, tc := range map[string]struct {
		form   Form
		secret string
	}{
		"linux":   {linuxForm(), "pa'ss"},
		"windows": {windowsForm(), "p<a&s"},
	} {
		setup := mustSetup(t, tc.form, vault)
		saved, _ := json.Marshal(setup)
		shown, _ := json.Marshal(FormOf(setup))
		for _, secret := range []string{tc.secret, "FGHIJ"} {
			if strings.Contains(string(saved), secret) || strings.Contains(string(shown), secret) {
				t.Errorf("%s shows a secret:\n%s\n%s", name, saved, shown)
			}
		}
		for _, account := range setup.Accounts {
			if account.HasPassword() && (strings.Contains(string(shown), account.PasswordHash) && account.PasswordHash != "") {
				t.Errorf("%s returns the password hash of %s", name, account.Username)
			}
		}
	}
}

func TestSetupKeepsSavedPasswords(t *testing.T) {
	vault := NewVault(t.TempDir())
	saved := mustSetup(t, windowsForm(), vault)
	form := FormOf(saved)
	form.Commands = "Get-Date"
	again, err := form.Setup(saved, vault)
	if err != nil {
		t.Fatal(err)
	}
	if again.Accounts[0].SealedPassword != saved.Accounts[0].SealedPassword || again.ProductKey != saved.ProductKey {
		t.Error("an edit without a new password must keep the saved one")
	}
	if _, err := form.Setup(nil, vault); err == nil || !strings.Contains(err.Error(), "enter the password") {
		t.Errorf("a claimed password without a saved one = %v", err)
	}
	form.Accounts[0].Username = "someone"
	if _, err := form.Setup(saved, vault); err == nil {
		t.Error("a renamed account must not inherit another account's password")
	}
	form = FormOf(saved)
	form.HasProductKey = false
	if again, err = form.Setup(saved, vault); err != nil || again.ProductKey != "" {
		t.Errorf("product key not removed: %v", err)
	}
}

func TestSetupRejectsBadInput(t *testing.T) {
	cases := map[string]struct {
		change func(*Form)
		want   string
	}{
		"no accounts":       {func(f *Form) { f.Accounts = nil }, "at least one account"},
		"no administrator":  {func(f *Form) { f.Accounts[0].Admin = false }, "administrator"},
		"no way in":         {func(f *Form) { f.Accounts[0].SSHKeys = nil }, "password or an SSH key"},
		"root":              {func(f *Form) { f.Accounts[0].Username = "root" }, "reserved"},
		"shell in username": {func(f *Form) { f.Accounts[0].Username = "a;reboot" }, "cannot be a username"},
		"twice":             {func(f *Form) { f.Accounts[1].Username = "ops" }, "twice"},
		"private key":       {func(f *Form) { f.Accounts[0].SSHKeys = []string{"-----BEGIN OPENSSH PRIVATE KEY-----"} }, "private key"},
		"not a key":         {func(f *Form) { f.Accounts[0].SSHKeys = []string{"hello"} }, "not a public key"},
		"two keys in one":   {func(f *Form) { f.Accounts[0].SSHKeys = []string{testKey + "\nssh-rsa x"} }, "own line"},
		"disk":              {func(f *Form) { f.DiskChoice, f.Disk = "named", "/dev/sda; reboot" }, "device path"},
		"disk traversal":    {func(f *Form) { f.DiskChoice, f.Disk = "named", "/dev/../etc" }, "device path"},
		"language":          {func(f *Form) { f.Language = "xx" }, "language"},
		"keyboard":          {func(f *Form) { f.Keyboard = "zz" }, "keyboard"},
		"time zone":         {func(f *Form) { f.Timezone = "Mars/Base" }, "time zone"},
		"package":           {func(f *Form) { f.Packages = []string{"--installroot=/"} }, "package name"},
		"channel":           {func(f *Form) { f.Mirror = "debian" }, "channel"},
		"full name":         {func(f *Form) { f.Accounts[0].FullName = "a:b" }, "full name"},
		"layout":            {func(f *Form) { f.Layout = "zfs" }, "layout"},
		"system":            {func(f *Form) { f.System = "bsd" }, "system"},
	}
	for name, tc := range cases {
		form := linuxForm()
		tc.change(&form)
		if _, err := form.Setup(nil, NewVault(t.TempDir())); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want one about %q", name, err, tc.want)
		}
	}
	windows := map[string]struct {
		change func(*Form)
		want   string
	}{
		"password": {func(f *Form) { f.Accounts[0].Password = "" }, "password"},
		"username": {func(f *Form) { f.Accounts[0].Username = `a\b` }, "Windows username"},
		"reserved": {func(f *Form) { f.Accounts[0].Username = "Administrator" }, "reserved"},
		"key":      {func(f *Form) { f.ProductKey = "123" }, "product key"},
		"disk":     {func(f *Form) { f.DiskChoice, f.Disk = "named", "/dev/sda" }, "number"},
		"zone":     {func(f *Form) { f.Timezone = "Antarctica/Troll" }, "time zone"},
	}
	for name, tc := range windows {
		form := windowsForm()
		tc.change(&form)
		if _, err := form.Setup(nil, NewVault(t.TempDir())); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("windows %s: error = %v, want one about %q", name, err, tc.want)
		}
	}
}

func TestHostnames(t *testing.T) {
	for name, want := range map[string]string{
		"Web Server 01": "web-server-01", "": "host-dd-ee-ff", "12345": "host-dd-ee-ff", "--x--": "x", "Büro": "b-ro",
	} {
		want = strings.Replace(want, "dd-ee-ff", "ddeeff", 1)
		if got := Hostname(name, "aa:bb:cc:dd:ee:ff"); got != want {
			t.Errorf("Hostname(%q) = %q, want %q", name, got, want)
		}
	}
	if got := windowsHostname("a-very-long-machine-name", "aa:bb:cc:dd:ee:ff"); len(got) > 15 || !strings.HasSuffix(got, "-ddeeff") {
		t.Errorf("windowsHostname = %q", got)
	}
}

func TestCheckImageSaysWhatToFix(t *testing.T) {
	for want, image := range map[string]models.Image{
		"extract the boot files": {Name: "Ubuntu", Enabled: true, Distro: "ubuntu", BootMethod: "sanboot"},
		"boot method":            {Name: "Ubuntu", Enabled: true, Distro: "ubuntu", BootMethod: "nfs", Extracted: true},
		"is not ready":           {Name: "Ubuntu", Enabled: true, Distro: "ubuntu", BootMethod: "kernel", Pending: &models.PendingImage{Missing: true}},
	} {
		if err := CheckImage(&image); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s image = %v, want %q", image.BootMethod, err, want)
		}
	}
}
