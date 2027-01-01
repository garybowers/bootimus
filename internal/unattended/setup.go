package unattended

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode"

	"bootimus/internal/models"

	"golang.org/x/crypto/ssh"
)

const (
	maxAccounts      = 20
	maxKeys          = 20
	maxPackages      = 500
	maxCommandsBytes = 64 << 10
	maxPassword      = 127
)

var (
	linuxUsername    = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	windowsForbidden = regexp.MustCompile(`["/\\\[\]:;|=,+*?<>@%]`)
	linuxDisk        = regexp.MustCompile(`^/dev/[A-Za-z0-9][A-Za-z0-9/_.:-]*$`)
	windowsDisk      = regexp.MustCompile(`^[0-9]{1,2}$`)
	packageName      = regexp.MustCompile(`^[A-Za-z0-9@^][A-Za-z0-9@^+._:~=/-]*$`)
	mirrorPart       = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	productKey       = regexp.MustCompile(`^[A-Z0-9]{5}(-[A-Z0-9]{5}){4}$`)
)

var reservedAccounts = map[string][]string{
	models.InstallSystemLinux: {
		"root", "daemon", "bin", "sys", "sync", "games", "man", "lp", "mail", "news", "uucp", "proxy", "www-data", "backup", "list", "irc", "nobody",
		"adm", "sudo", "wheel", "users", "disk", "tty", "ssh", "sshd", "operator", "halt", "shutdown",
	},
	models.InstallSystemWindows: {"administrator", "guest", "defaultaccount", "system", "wdagutilityaccount", "none"},
}

type AccountForm struct {
	Username    string   `json:"username"`
	FullName    string   `json:"full_name"`
	Admin       bool     `json:"admin"`
	SSHKeys     []string `json:"ssh_keys"`
	Password    string   `json:"password,omitempty"`
	HasPassword bool     `json:"has_password"`

	AllowMissingPassword bool `json:"-"`
}

type Form struct {
	System        string        `json:"system"`
	Accounts      []AccountForm `json:"accounts"`
	DiskChoice    string        `json:"disk_choice"`
	Disk          string        `json:"disk"`
	Layout        string        `json:"layout"`
	Language      string        `json:"language"`
	Keyboard      string        `json:"keyboard"`
	Timezone      string        `json:"timezone"`
	Packages      []string      `json:"packages"`
	Mirror        string        `json:"mirror"`
	MirrorChannel string        `json:"mirror_channel"`
	Commands      string        `json:"commands"`
	Edition       string        `json:"edition"`
	ProductKey    string        `json:"product_key,omitempty"`
	HasProductKey bool          `json:"has_product_key"`
}

func FormOf(setup *models.InstallSetup) *Form {
	if setup == nil {
		return nil
	}
	form := &Form{
		System: setup.System, Accounts: []AccountForm{}, DiskChoice: setup.DiskChoice, Disk: setup.Disk, Layout: setup.Layout,
		Language: setup.Language, Keyboard: setup.Keyboard, Timezone: setup.Timezone, Packages: append([]string{}, setup.Packages...),
		Mirror: setup.Mirror, MirrorChannel: setup.MirrorChannel, Commands: setup.Commands, Edition: setup.Edition,
		HasProductKey: setup.ProductKey != "",
	}
	for _, account := range setup.Accounts {
		form.Accounts = append(form.Accounts, AccountForm{
			Username: account.Username, FullName: account.FullName, Admin: account.Admin,
			SSHKeys: append([]string{}, account.SSHKeys...), HasPassword: account.HasPassword(),
		})
	}
	return form
}

func (f *Form) Setup(previous *models.InstallSetup, vault *Vault) (*models.InstallSetup, error) {
	setup := &models.InstallSetup{
		System: strings.TrimSpace(f.System), DiskChoice: strings.TrimSpace(f.DiskChoice), Layout: strings.TrimSpace(f.Layout),
		Language: strings.TrimSpace(f.Language), Keyboard: strings.TrimSpace(f.Keyboard), Timezone: strings.TrimSpace(f.Timezone),
		Commands: strings.ReplaceAll(f.Commands, "\r\n", "\n"),
	}
	if setup.System != models.InstallSystemLinux && setup.System != models.InstallSystemWindows {
		return nil, fmt.Errorf("system must be %s or %s", models.InstallSystemLinux, models.InstallSystemWindows)
	}
	if previous != nil && previous.System != setup.System {
		previous = nil
	}
	if err := f.applyDisk(setup); err != nil {
		return nil, err
	}
	if err := checkRegion(setup); err != nil {
		return nil, err
	}
	if len(setup.Commands) > maxCommandsBytes {
		return nil, fmt.Errorf("the final commands are longer than %d KB", maxCommandsBytes>>10)
	}
	if strings.TrimSpace(setup.Commands) == "" {
		setup.Commands = ""
	}
	if setup.System == models.InstallSystemLinux {
		if err := f.applyLinux(setup); err != nil {
			return nil, err
		}
	} else if err := f.applyWindows(setup, previous, vault); err != nil {
		return nil, err
	}
	if err := f.applyAccounts(setup, previous, vault); err != nil {
		return nil, err
	}
	return setup, nil
}

func (f *Form) applyDisk(setup *models.InstallSetup) error {
	if setup.DiskChoice == "" {
		setup.DiskChoice = models.InstallDiskOnly
	}
	switch setup.DiskChoice {
	case models.InstallDiskOnly, models.InstallDiskFirst:
		return nil
	case models.InstallDiskNamed:
		setup.Disk = strings.TrimSpace(f.Disk)
		return CheckDisk(setup.System, setup.Disk)
	}
	return fmt.Errorf("disk choice must be %s, %s or %s", models.InstallDiskOnly, models.InstallDiskFirst, models.InstallDiskNamed)
}

func CheckDisk(system, disk string) error {
	if system == models.InstallSystemWindows {
		if !windowsDisk.MatchString(disk) {
			return errors.New("a Windows disk is a number, such as 0")
		}
		return nil
	}
	if !linuxDisk.MatchString(disk) || strings.Contains(disk, "..") {
		return errors.New("a Linux disk is a device path, such as /dev/sda or /dev/disk/by-id/...")
	}
	return nil
}

func CheckSetupImage(setup *models.InstallSetup, image *models.Image) error {
	system := SystemOf(image.Distro)
	if system == "" {
		return fmt.Errorf("profiles cannot install %s yet; use your own auto-install file", image.Name)
	}
	if system != setup.System {
		return fmt.Errorf("%s is a %s image, but these install settings are for %s", image.Name, system, setup.System)
	}
	return nil
}

func checkRegion(setup *models.InstallSetup) error {
	if _, ok := findRegion(languages, setup.Language); !ok {
		return fmt.Errorf("unknown language %q", setup.Language)
	}
	if _, ok := findRegion(keyboards, setup.Keyboard); !ok {
		return fmt.Errorf("unknown keyboard layout %q", setup.Keyboard)
	}
	if setup.Timezone == "" || setup.Timezone == "Local" {
		return errors.New("choose a time zone, such as Europe/London")
	}
	if _, err := time.LoadLocation(setup.Timezone); err != nil {
		return fmt.Errorf("unknown time zone %q; use a name such as Europe/London", setup.Timezone)
	}
	if _, ok := windowsZones[setup.Timezone]; !ok && setup.System == models.InstallSystemWindows {
		return fmt.Errorf("Windows has no match for the time zone %q; choose a larger city in the same zone", setup.Timezone)
	}
	return nil
}

func (f *Form) applyLinux(setup *models.InstallSetup) error {
	switch setup.Layout {
	case "":
		setup.Layout = models.InstallLayoutPlain
	case models.InstallLayoutPlain, models.InstallLayoutLVM:
	default:
		return fmt.Errorf("disk layout must be %s or %s", models.InstallLayoutPlain, models.InstallLayoutLVM)
	}
	for _, name := range f.Packages {
		name = strings.TrimSpace(name)
		if name == "" || slices.Contains(setup.Packages, name) {
			continue
		}
		if !packageName.MatchString(name) {
			return fmt.Errorf("%q is not a package name", name)
		}
		setup.Packages = append(setup.Packages, name)
	}
	if len(setup.Packages) > maxPackages {
		return fmt.Errorf("at most %d packages can be listed", maxPackages)
	}
	setup.Mirror = strings.TrimSpace(f.Mirror)
	if setup.Mirror == "" {
		return nil
	}
	setup.MirrorChannel = strings.TrimSpace(f.MirrorChannel)
	if !mirrorPart.MatchString(setup.Mirror) || !mirrorPart.MatchString(setup.MirrorChannel) {
		return errors.New("choose a channel for the package mirror")
	}
	return nil
}

func (f *Form) applyWindows(setup, previous *models.InstallSetup, vault *Vault) error {
	setup.Layout = ""
	setup.Edition = strings.TrimSpace(f.Edition)
	if len(setup.Edition) > 200 || strings.ContainsFunc(setup.Edition, unicode.IsControl) {
		return errors.New("the Windows edition is not valid")
	}
	key := strings.ToUpper(strings.TrimSpace(f.ProductKey))
	switch {
	case key != "":
		if !productKey.MatchString(key) {
			return errors.New("a product key looks like XXXXX-XXXXX-XXXXX-XXXXX-XXXXX")
		}
		sealed, err := vault.Seal(key)
		if err != nil {
			return err
		}
		setup.ProductKey = sealed
	case f.HasProductKey && previous != nil:
		setup.ProductKey = previous.ProductKey
	}
	return nil
}

func (f *Form) applyAccounts(setup, previous *models.InstallSetup, vault *Vault) error {
	if len(f.Accounts) == 0 {
		return errors.New("add at least one account, or nobody could log in")
	}
	if len(f.Accounts) > maxAccounts {
		return fmt.Errorf("at most %d accounts can be added", maxAccounts)
	}
	admins := 0
	seen := map[string]bool{}
	for _, form := range f.Accounts {
		account, err := form.account(setup.System, previous, vault)
		if err != nil {
			return err
		}
		name := strings.ToLower(account.Username)
		if seen[name] {
			return fmt.Errorf("the account %s is listed twice", account.Username)
		}
		seen[name] = true
		if account.Admin {
			admins++
		}
		setup.Accounts = append(setup.Accounts, account)
	}
	if admins == 0 {
		return errors.New("make at least one account an administrator")
	}
	return nil
}

func (a AccountForm) account(system string, previous *models.InstallSetup, vault *Vault) (models.InstallAccount, error) {
	account := models.InstallAccount{Username: strings.TrimSpace(a.Username), FullName: strings.TrimSpace(a.FullName), Admin: a.Admin}
	if err := checkUsername(system, account.Username); err != nil {
		return account, err
	}
	if len(account.FullName) > 200 || strings.ContainsAny(account.FullName, ":,") || strings.ContainsFunc(account.FullName, unicode.IsControl) {
		return account, fmt.Errorf("the full name of %s cannot contain a colon or a comma", account.Username)
	}
	if err := a.applyPassword(&account, system, previous, vault); err != nil {
		return account, err
	}
	if system == models.InstallSystemWindows {
		if !account.HasPassword() && !account.PasswordMissing {
			return account, fmt.Errorf("enter a password for %s", account.Username)
		}
		return account, nil
	}
	for _, key := range a.SSHKeys {
		key = strings.TrimSpace(key)
		if key == "" || slices.Contains(account.SSHKeys, key) {
			continue
		}
		if err := checkSSHKey(key); err != nil {
			return account, fmt.Errorf("an SSH key of %s: %w", account.Username, err)
		}
		account.SSHKeys = append(account.SSHKeys, key)
	}
	if len(account.SSHKeys) > maxKeys {
		return account, fmt.Errorf("%s has more than %d SSH keys", account.Username, maxKeys)
	}
	if !account.HasPassword() && !account.PasswordMissing && len(account.SSHKeys) == 0 {
		return account, fmt.Errorf("give %s a password or an SSH key", account.Username)
	}
	return account, nil
}

func (a AccountForm) applyPassword(account *models.InstallAccount, system string, previous *models.InstallSetup, vault *Vault) error {
	if a.Password == "" {
		if !a.HasPassword {
			return nil
		}
		if previous != nil {
			for _, old := range previous.Accounts {
				if strings.EqualFold(old.Username, account.Username) && old.HasPassword() {
					account.PasswordHash, account.SealedPassword = old.PasswordHash, old.SealedPassword
					return nil
				}
			}
		}
		if a.AllowMissingPassword {
			account.PasswordMissing = true
			return nil
		}
		return fmt.Errorf("enter the password for %s again", account.Username)
	}
	if len(a.Password) > maxPassword {
		return fmt.Errorf("the password for %s is longer than %d characters", account.Username, maxPassword)
	}
	if strings.ContainsFunc(a.Password, unicode.IsControl) {
		return fmt.Errorf("the password for %s contains a character that cannot be typed", account.Username)
	}
	var err error
	if system == models.InstallSystemWindows {
		account.SealedPassword, err = vault.Seal(a.Password)
	} else {
		account.PasswordHash, err = HashPassword(a.Password)
	}
	return err
}

func checkUsername(system, name string) error {
	if name == "" {
		return errors.New("every account needs a username")
	}
	if slices.Contains(reservedAccounts[system], strings.ToLower(name)) {
		return fmt.Errorf("%s is reserved by the operating system; choose another username", name)
	}
	if system == models.InstallSystemLinux {
		if !linuxUsername.MatchString(name) {
			return fmt.Errorf("%q cannot be a username: use lower-case letters, digits, - and _, starting with a letter", name)
		}
		return nil
	}
	if len([]rune(name)) > 20 || windowsForbidden.MatchString(name) || strings.ContainsFunc(name, unicode.IsControl) || strings.HasSuffix(name, ".") {
		return fmt.Errorf("%q cannot be a Windows username: use at most 20 characters and no punctuation such as \\ / : * ? @", name)
	}
	return nil
}

func checkSSHKey(key string) error {
	if strings.ContainsAny(key, "\r\n") {
		return errors.New("put each key on its own line")
	}
	if strings.Contains(key, "PRIVATE KEY") {
		return errors.New("this is a private key; use the public key, from the file ending in .pub")
	}
	if _, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(key)); err != nil || len(rest) > 0 {
		return errors.New("this is not a public key; it should start with something like ssh-ed25519")
	}
	return nil
}
