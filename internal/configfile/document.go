package configfile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	Version  = 1
	Filename = "bootimus-export.yaml"
	MaxBytes = 32 << 20

	header = "# Bootimus configuration. Accounts, tokens and saved passwords are left out.\n"
)

type Document struct {
	Version            int                 `yaml:"version"`
	Menu               *Menu               `yaml:"menu,omitempty"`
	ImageGroups        []ImageGroup        `yaml:"image_groups"`
	Images             []Image             `yaml:"images"`
	SANTargets         []SANTarget         `yaml:"san_targets"`
	DeploymentProfiles []DeploymentProfile `yaml:"deployment_profiles"`
	ClientGroups       []ClientGroup       `yaml:"client_groups"`
	Clients            []Client            `yaml:"clients"`
	EnrolmentRules     []EnrolmentRule     `yaml:"enrolment_rules"`
	Schedules          []Schedule          `yaml:"schedules"`
	Tools              []Tool              `yaml:"tools"`
	DistroProfiles     []DistroProfile     `yaml:"distro_profiles"`
	Mirrors            []Mirror            `yaml:"mirrors"`
	Housekeeping       *Housekeeping       `yaml:"housekeeping,omitempty"`
	AutoInstallFiles   []AutoInstallFile   `yaml:"auto_install_files,omitempty"`
	SecretsOmitted     []string            `yaml:"secrets_omitted,omitempty"`
}

type Menu struct {
	Title                string   `yaml:"title"`
	Timeout              *int     `yaml:"timeout"`
	DefaultItem          string   `yaml:"default_item,omitempty"`
	LockedLocalBoot      bool     `yaml:"locked_local_boot,omitempty"`
	LockedTimeout        int      `yaml:"locked_timeout,omitempty"`
	BootPasswordRequired bool     `yaml:"boot_password_required,omitempty"`
	Entries              []string `yaml:"entries,omitempty"`
}

type ImageGroup struct {
	Path        string   `yaml:"path"`
	Description string   `yaml:"description,omitempty"`
	Enabled     *bool    `yaml:"enabled"`
	Order       int      `yaml:"order,omitempty"`
	Folder      string   `yaml:"folder,omitempty"`
	Entries     []string `yaml:"entries,omitempty"`
}

type Image struct {
	Filename             string   `yaml:"filename"`
	Name                 string   `yaml:"name"`
	Description          string   `yaml:"description,omitempty"`
	Enabled              *bool    `yaml:"enabled"`
	Public               bool     `yaml:"public"`
	Group                string   `yaml:"group,omitempty"`
	Order                int      `yaml:"order,omitempty"`
	BootPasswordRequired bool     `yaml:"boot_password_required,omitempty"`
	BootMenuExempt       bool     `yaml:"boot_menu_exempt,omitempty"`
	Distro               string   `yaml:"distro,omitempty"`
	BootMethod           string   `yaml:"boot_method,omitempty"`
	BootParams           string   `yaml:"boot_params,omitempty"`
	KernelOverride       string   `yaml:"kernel_override,omitempty"`
	InitrdOverride       string   `yaml:"initrd_override,omitempty"`
	BootScript           string   `yaml:"boot_script,omitempty"`
	AutoInstallEnabled   *bool    `yaml:"auto_install_enabled,omitempty"`
	AutoInstallFile      string   `yaml:"auto_install_file,omitempty"`
	AutoInstallChoices   []string `yaml:"auto_install_choices,omitempty"`
	AutoInstallScript    *string  `yaml:"auto_install_script,omitempty"`
	AutoInstallType      string   `yaml:"auto_install_script_type,omitempty"`
	SourceURL            string   `yaml:"source_url,omitempty"`
	SHA256               string   `yaml:"sha256,omitempty"`
	CatalogueID          string   `yaml:"catalogue_id,omitempty"`
	CatalogueRelease     string   `yaml:"catalogue_release,omitempty"`
	Extracted            bool     `yaml:"extracted,omitempty"`
	NetbootFiles         bool     `yaml:"netboot_files,omitempty"`
}

type SANTarget struct {
	Name                string `yaml:"name"`
	Description         string `yaml:"description,omitempty"`
	URI                 string `yaml:"uri"`
	InitiatorIQN        string `yaml:"initiator_iqn,omitempty"`
	CHAPUsername        string `yaml:"chap_username,omitempty"`
	ReverseCHAPUsername string `yaml:"reverse_chap_username,omitempty"`
}

type DeploymentProfile struct {
	Name             string `yaml:"name"`
	Description      string `yaml:"description,omitempty"`
	Image            string `yaml:"image,omitempty"`
	AutoInstallFile  string `yaml:"auto_install_file,omitempty"`
	SANTarget        string `yaml:"san_target,omitempty"`
	BootFromSAN      bool   `yaml:"boot_from_san,omitempty"`
	BootloaderSet    string `yaml:"bootloader_set,omitempty"`
	DiskImage        string `yaml:"disk_image,omitempty"`
	FirstBootAction  string `yaml:"first_boot_action,omitempty"`
	ShowPublicImages *bool  `yaml:"show_public_images,omitempty"`
	Setup            *Setup `yaml:"setup,omitempty"`
}

type Setup struct {
	System        string    `yaml:"system"`
	Accounts      []Account `yaml:"accounts"`
	DiskChoice    string    `yaml:"disk_choice,omitempty"`
	Disk          string    `yaml:"disk,omitempty"`
	Layout        string    `yaml:"layout,omitempty"`
	Language      string    `yaml:"language"`
	Keyboard      string    `yaml:"keyboard"`
	Timezone      string    `yaml:"timezone"`
	Packages      []string  `yaml:"packages,omitempty"`
	Mirror        string    `yaml:"mirror,omitempty"`
	MirrorChannel string    `yaml:"mirror_channel,omitempty"`
	Commands      string    `yaml:"commands,omitempty"`
	Edition       string    `yaml:"edition,omitempty"`
}

type Account struct {
	Username string   `yaml:"username"`
	FullName string   `yaml:"full_name,omitempty"`
	Admin    bool     `yaml:"admin"`
	SSHKeys  []string `yaml:"ssh_keys,omitempty"`
}

type BMC struct {
	Protocol string `yaml:"protocol,omitempty"`
	Host     string `yaml:"host,omitempty"`
	Port     int    `yaml:"port,omitempty"`
	Username string `yaml:"username,omitempty"`
	Insecure bool   `yaml:"insecure,omitempty"`
}

type ClientGroup struct {
	Name                    string            `yaml:"name"`
	Description             string            `yaml:"description,omitempty"`
	Enabled                 *bool             `yaml:"enabled"`
	AllowedImages           []string          `yaml:"allowed_images,omitempty"`
	Profile                 string            `yaml:"profile,omitempty"`
	BootloaderSet           string            `yaml:"bootloader_set,omitempty"`
	WOLBroadcastAddress     string            `yaml:"wol_broadcast_address,omitempty"`
	StaggerDelayMillis      int               `yaml:"stagger_delay_millis,omitempty"`
	BMC                     *BMC              `yaml:"bmc,omitempty"`
	AutoInstallFile         string            `yaml:"auto_install_file,omitempty"`
	AutoInstallChoices      []string          `yaml:"auto_install_choices,omitempty"`
	Variables               map[string]string `yaml:"variables,omitempty"`
	SANTarget               string            `yaml:"san_target,omitempty"`
	BootFromSAN             bool              `yaml:"boot_from_san,omitempty"`
	ProxyDHCPNoVendorOption bool              `yaml:"proxy_dhcp_no_vendor_option,omitempty"`
}

type Client struct {
	MAC                     string            `yaml:"mac"`
	Name                    string            `yaml:"name,omitempty"`
	Description             string            `yaml:"description,omitempty"`
	Enabled                 *bool             `yaml:"enabled"`
	Group                   string            `yaml:"group,omitempty"`
	Profile                 string            `yaml:"profile,omitempty"`
	ShowPublicImages        *bool             `yaml:"show_public_images"`
	AllowedImages           []string          `yaml:"allowed_images,omitempty"`
	BootloaderSet           string            `yaml:"bootloader_set,omitempty"`
	NativeTFTPBootFile      string            `yaml:"native_tftp_boot_file,omitempty"`
	BMC                     *BMC              `yaml:"bmc,omitempty"`
	AutoInstallFile         string            `yaml:"auto_install_file,omitempty"`
	AutoInstallChoices      []string          `yaml:"auto_install_choices,omitempty"`
	Variables               map[string]string `yaml:"variables,omitempty"`
	SANTarget               string            `yaml:"san_target,omitempty"`
	BootFromSAN             bool              `yaml:"boot_from_san,omitempty"`
	ProxyDHCPNoVendorOption bool              `yaml:"proxy_dhcp_no_vendor_option,omitempty"`
}

type EnrolmentRule struct {
	Name                 string `yaml:"name"`
	Priority             *int   `yaml:"priority"`
	Enabled              *bool  `yaml:"enabled"`
	MACPrefix            string `yaml:"mac_prefix,omitempty"`
	ManufacturerContains string `yaml:"manufacturer_contains,omitempty"`
	ProductContains      string `yaml:"product_contains,omitempty"`
	SerialPattern        string `yaml:"serial_pattern,omitempty"`
	UUIDPrefix           string `yaml:"uuid_prefix,omitempty"`
	Firmware             string `yaml:"firmware,omitempty"`
	Group                string `yaml:"group,omitempty"`
	Profile              string `yaml:"profile,omitempty"`
	MakeStatic           bool   `yaml:"make_static,omitempty"`
	NamePattern          string `yaml:"name_pattern,omitempty"`
}

type Schedule struct {
	Name   string `yaml:"name"`
	Cron   string `yaml:"cron"`
	Group  string `yaml:"group"`
	Action string `yaml:"action"`
	Param  string `yaml:"param,omitempty"`

	Enabled *bool `yaml:"enabled"`
}

type Tool struct {
	Name    string      `yaml:"name"`
	Enabled bool        `yaml:"enabled"`
	Order   int         `yaml:"order,omitempty"`
	Custom  *CustomTool `yaml:"custom,omitempty"`
}

type CustomTool struct {
	DisplayName     string `yaml:"display_name"`
	Description     string `yaml:"description,omitempty"`
	Version         string `yaml:"version,omitempty"`
	DownloadURL     string `yaml:"download_url"`
	DownloadURLBIOS string `yaml:"download_url_bios,omitempty"`
	KernelPath      string `yaml:"kernel_path,omitempty"`
	KernelPathBIOS  string `yaml:"kernel_path_bios,omitempty"`
	InitrdPath      string `yaml:"initrd_path,omitempty"`
	BootParams      string `yaml:"boot_params,omitempty"`
	BootMethod      string `yaml:"boot_method,omitempty"`
	ArchiveType     string `yaml:"archive_type,omitempty"`
}

type Source struct {
	Format           string   `yaml:"format"`
	Upstreams        []string `yaml:"upstreams"`
	Repositories     []string `yaml:"repositories"`
	Components       []string `yaml:"components,omitempty"`
	Architectures    []string `yaml:"architectures"`
	Layout           string   `yaml:"layout,omitempty"`
	VerifySignatures bool     `yaml:"verify_signatures"`
	Keyring          string   `yaml:"keyring,omitempty"`
	KeyURLs          []string `yaml:"key_urls,omitempty"`
	TrustedKeys      []string `yaml:"trusted_keys,omitempty"`
	KeyringPackage   string   `yaml:"keyring_package,omitempty"`
	AllowExpired     bool     `yaml:"allow_expired,omitempty"`
	ClientKey        string   `yaml:"client_key,omitempty"`
	Archive          string   `yaml:"archive,omitempty"`
}

type DistroProfile struct {
	ID                     string         `yaml:"id"`
	DisplayName            string         `yaml:"display_name"`
	Family                 string         `yaml:"family,omitempty"`
	FilenamePatterns       []string       `yaml:"filename_patterns,omitempty"`
	KernelPaths            []string       `yaml:"kernel_paths,omitempty"`
	InitrdPaths            []string       `yaml:"initrd_paths,omitempty"`
	SquashfsPaths          []string       `yaml:"squashfs_paths,omitempty"`
	DefaultBootParams      string         `yaml:"default_boot_params,omitempty"`
	BootParamsWithSquashfs string         `yaml:"boot_params_with_squashfs,omitempty"`
	AutoInstallType        string         `yaml:"auto_install_type,omitempty"`
	BootMethod             string         `yaml:"boot_method,omitempty"`
	Version                string         `yaml:"version,omitempty"`
	PackageMirrors         []MirrorPreset `yaml:"package_mirrors,omitempty"`
}

type MirrorPreset struct {
	ID       string `yaml:"id"`
	Name     string `yaml:"name"`
	SizeHint string `yaml:"size_hint,omitempty"`
	Notes    string `yaml:"notes,omitempty"`
	Source   `yaml:",inline"`
}

type Mirror struct {
	Name          string `yaml:"name"`
	Preset        string `yaml:"preset,omitempty"`
	Enabled       *bool  `yaml:"enabled"`
	Location      string `yaml:"location,omitempty"`
	Source        `yaml:",inline"`
	Schedule      string    `yaml:"schedule,omitempty"`
	Parallel      int       `yaml:"parallel,omitempty"`
	BandwidthMbps int       `yaml:"bandwidth_mbps,omitempty"`
	KeepSnapshots int       `yaml:"keep_snapshots,omitempty"`
	MinFreeGB     int       `yaml:"min_free_gb,omitempty"`
	Channels      []Channel `yaml:"channels,omitempty"`
}

type Channel struct {
	Name   string `yaml:"name"`
	Follow bool   `yaml:"follow"`
}

type Housekeeping struct {
	BootLogDays          int  `yaml:"boot_log_days"`
	InventoryHistoryDays int  `yaml:"inventory_history_days"`
	DiscoveredClientDays int  `yaml:"discovered_client_days"`
	AuditLogDays         int  `yaml:"audit_log_days"`
	CatalogueCheckOff    bool `yaml:"catalogue_check_off,omitempty"`
}

type AutoInstallFile struct {
	Path    string `yaml:"path"`
	Content string `yaml:"content"`
}

var (
	unknownField = regexp.MustCompile(`field (\S+) not found in type \S+`)
	yamlPrefix   = regexp.MustCompile(`^yaml: (unmarshal errors:\n)?`)
)

func (d *Document) Marshal() ([]byte, error) {
	root, err := encodeNode(reflect.ValueOf(d))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	out.WriteString(header)
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(root); err != nil {
		return nil, fmt.Errorf("encode configuration: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("encode configuration: %w", err)
	}
	return out.Bytes(), nil
}

func Parse(data []byte) (*Document, error) {
	if len(data) > MaxBytes {
		return nil, invalidFile("the file is larger than %d MB", MaxBytes>>20)
	}
	var version struct {
		Version *int `yaml:"version"`
	}
	if err := yaml.Unmarshal(data, &version); err != nil {
		return nil, parseProblem(err)
	}
	switch {
	case version.Version == nil:
		return nil, invalidFile("this is not a Bootimus configuration file: it has no version")
	case *version.Version > Version:
		return nil, invalidFile("this file has version %d and was made by a newer Bootimus; this one reads version %d", *version.Version, Version)
	case *version.Version < 1:
		return nil, invalidFile("version %d is not valid", *version.Version)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var document Document
	if err := decoder.Decode(&document); err != nil {
		return nil, parseProblem(err)
	}
	if err := decoder.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return nil, invalidFile("the file holds more than one YAML document")
	}
	return &document, nil
}

func invalidFile(format string, args ...any) error {
	return &InvalidError{Problems: []Problem{{Message: fmt.Sprintf(format, args...)}}}
}

func parseProblem(err error) error {
	text := yamlPrefix.ReplaceAllString(err.Error(), "")
	text = unknownField.ReplaceAllString(text, `unknown setting "$1"`)
	invalid := &InvalidError{}
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			invalid.Problems = append(invalid.Problems, Problem{Message: line})
		}
	}
	return invalid
}
