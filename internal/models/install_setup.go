package models

const (
	InstallSystemLinux   = "linux"
	InstallSystemWindows = "windows"

	InstallDiskOnly  = "only"
	InstallDiskFirst = "first"
	InstallDiskNamed = "named"

	InstallLayoutPlain = "plain"
	InstallLayoutLVM   = "lvm"
)

type InstallSetup struct {
	System        string           `json:"system"`
	Accounts      []InstallAccount `json:"accounts"`
	DiskChoice    string           `json:"disk_choice"`
	Disk          string           `json:"disk,omitempty"`
	Layout        string           `json:"layout,omitempty"`
	Language      string           `json:"language"`
	Keyboard      string           `json:"keyboard"`
	Timezone      string           `json:"timezone"`
	Packages      []string         `json:"packages,omitempty"`
	Mirror        string           `json:"mirror,omitempty"`
	MirrorChannel string           `json:"mirror_channel,omitempty"`
	Commands      string           `json:"commands,omitempty"`
	Edition       string           `json:"edition,omitempty"`
	ProductKey    string           `json:"product_key,omitempty"`
}

type InstallAccount struct {
	Username       string   `json:"username"`
	FullName       string   `json:"full_name,omitempty"`
	Admin          bool     `json:"admin"`
	SSHKeys        []string `json:"ssh_keys,omitempty"`
	PasswordHash   string   `json:"password_hash,omitempty"`
	SealedPassword string   `json:"sealed_password,omitempty"`

	PasswordMissing bool `json:"password_missing,omitempty"`
}

func (a InstallAccount) HasPassword() bool {
	return a.PasswordHash != "" || a.SealedPassword != ""
}
