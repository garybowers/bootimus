package configfile

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"bootimus/internal/autoinstall"
	"bootimus/internal/menulayout"
	"bootimus/internal/mirror"
	"bootimus/internal/models"
	"bootimus/internal/storage"
)

var errRollBack = errors.New("roll back")

type ExportOptions struct {
	AutoInstall bool
	Library     *autoinstall.Library
}

func Export(store storage.Storage, options ExportOptions) (*Document, error) {
	var document *Document
	err := rolledBack(store, func(tx storage.Storage) error {
		state, err := read(tx, options.AutoInstall)
		if err == nil {
			document = state.document
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if !options.AutoInstall || options.Library == nil {
		return document, nil
	}
	document.AutoInstallFiles, err = readAutoInstallFiles(options.Library)
	return document, err
}

func rolledBack(store storage.Storage, run func(tx storage.Storage) error) error {
	err := store.Transaction(func(tx storage.Storage) error {
		if err := run(tx); err != nil {
			return err
		}
		return errRollBack
	})
	if errors.Is(err, errRollBack) {
		return nil
	}
	return err
}

func readAutoInstallFiles(library *autoinstall.Library) ([]AutoInstallFile, error) {
	stored, err := library.List()
	if err != nil {
		return nil, fmt.Errorf("list auto-install files: %w", err)
	}
	files := make([]AutoInstallFile, 0, len(stored))
	for _, file := range stored {
		content, err := library.Read(file.Distro, file.Filename)
		if err != nil {
			return nil, fmt.Errorf("read auto-install file %s: %w", file.Path, err)
		}
		files = append(files, AutoInstallFile{Path: file.Path, Content: content})
	}
	return files, nil
}

type state struct {
	document *Document
	held     map[string]bool
	secrets  map[string]bool
	scripts  bool

	imageGroups  map[uint]string
	sanTargets   map[uint]string
	profiles     map[uint]string
	clientGroups map[uint]string
	diskImages   map[uint]string
}

func (s *state) secret(held bool, path ...string) {
	key := strings.Join(path, "/")
	s.secrets[key] = true
	if held {
		s.held[key] = true
	}
}

func read(store storage.Storage, scripts bool) (*state, error) {
	s := &state{
		document: &Document{Version: Version}, held: map[string]bool{}, secrets: map[string]bool{}, scripts: scripts,
		imageGroups: map[uint]string{}, sanTargets: map[uint]string{}, profiles: map[uint]string{}, clientGroups: map[uint]string{}, diskImages: map[uint]string{},
	}
	for _, step := range []struct {
		what string
		read func(storage.Storage) error
	}{
		{"SAN targets", s.readSANTargets},
		{"submenus", s.readImageGroups},
		{"images", s.readImages},
		{"the boot menu", s.readMenu},
		{"deployment profiles", s.readDeploymentProfiles},
		{"client groups", s.readClientGroups},
		{"clients", s.readClients},
		{"enrolment rules", s.readEnrolmentRules},
		{"schedules", s.readSchedules},
		{"tools", s.readTools},
		{"distro profiles", s.readDistroProfiles},
		{"package mirrors", s.readMirrors},
		{"housekeeping", s.readHousekeeping},
		{"the webhook", s.readWebhook},
	} {
		if err := step.read(store); err != nil {
			return nil, fmt.Errorf("read %s: %w", step.what, err)
		}
	}
	for path := range s.secrets {
		s.document.SecretsOmitted = append(s.document.SecretsOmitted, path)
	}
	sort.Strings(s.document.SecretsOmitted)
	return s, nil
}

func (s *state) readSANTargets(store storage.Storage) error {
	targets, err := store.ListSANTargets()
	if err != nil {
		return err
	}
	s.document.SANTargets = []SANTarget{}
	for _, t := range targets {
		s.sanTargets[t.ID] = t.Name
		s.document.SANTargets = append(s.document.SANTargets, SANTarget{
			Name: t.Name, Description: t.Description, URI: t.URI, InitiatorIQN: t.InitiatorIQN,
			CHAPUsername: t.CHAPUsername, ReverseCHAPUsername: t.ReverseCHAPUsername,
		})
		if t.CHAPPassword != "" {
			s.secret(true, "san_targets", t.Name, "chap_password")
		}
		if t.ReverseCHAPPassword != "" {
			s.secret(true, "san_targets", t.Name, "reverse_chap_password")
		}
	}
	sortBy(s.document.SANTargets, func(t SANTarget) string { return t.Name })
	return nil
}

func (s *state) readImageGroups(store storage.Storage) error {
	groups, err := store.ListImageGroups()
	if err != nil {
		return err
	}
	s.imageGroups = groupPaths(groups)
	s.document.ImageGroups = []ImageGroup{}
	for _, g := range groups {
		s.document.ImageGroups = append(s.document.ImageGroups, ImageGroup{
			Path: s.imageGroups[g.ID], Description: g.Description, Enabled: ptr(g.Enabled), Order: g.Order, Folder: g.FolderPath,
			Entries: s.menuEntries(g.MenuEntries),
		})
	}
	sortBy(s.document.ImageGroups, func(g ImageGroup) string { return g.Path })
	return nil
}

var (
	escapeGroup   = strings.NewReplacer("~", "~0", "/", "~1")
	unescapeGroup = strings.NewReplacer("~1", "/", "~0", "~")
)

func groupPaths(groups []*models.ImageGroup) map[uint]string {
	byID := map[uint]*models.ImageGroup{}
	for _, g := range groups {
		byID[g.ID] = g
	}
	paths := map[uint]string{}
	for _, g := range groups {
		path := escapeGroup.Replace(g.Name)
		seen := map[uint]bool{g.ID: true}
		for parent := g.ParentID; parent != nil && byID[*parent] != nil && !seen[*parent]; parent = byID[*parent].ParentID {
			seen[*parent] = true
			path = escapeGroup.Replace(byID[*parent].Name) + "/" + path
		}
		paths[g.ID] = path
	}
	return paths
}

func (s *state) menuEntries(stored models.StringSlice) []string {
	var entries []string
	for _, key := range stored {
		if kind, _ := menulayout.Split(key); kind == menulayout.Group {
			id, _ := menulayout.GroupID(key)
			path, known := s.imageGroups[id]
			if !known {
				continue
			}
			key = menulayout.Group + ":" + path
		}
		entries = append(entries, key)
	}
	return entries
}

func (s *state) readMenu(store storage.Storage) error {
	theme, err := store.GetMenuTheme()
	if err != nil {
		return err
	}
	s.document.Menu = &Menu{
		Title: theme.Title, Timeout: ptr(theme.MenuTimeout), DefaultItem: theme.DefaultMenuItem,
		LockedLocalBoot: theme.LockedMenuLocalBoot, LockedTimeout: theme.LockedMenuTimeout,
		BootPasswordRequired: theme.BootPasswordRequired || theme.BootPasswordHash != "", Entries: s.menuEntries(theme.MenuEntries),
	}
	if s.document.Menu.BootPasswordRequired {
		s.secret(theme.BootPasswordHash != "", "menu", "boot_password")
	}
	return nil
}

func (s *state) readImages(store storage.Storage) error {
	images, err := store.ListImages()
	if err != nil {
		return err
	}
	s.document.Images = []Image{}
	for _, i := range images {
		image := Image{
			Filename: i.Filename, Name: i.Name, Description: i.Description, Enabled: ptr(i.Enabled), Public: i.Public, Order: i.Order,
			BootPasswordRequired: i.BootPasswordRequired || i.BootPasswordHash != "", BootMenuExempt: i.BootMenuExempt,
			Distro: i.Distro, BootMethod: i.BootMethod, BootParams: i.BootParams, KernelOverride: i.KernelOverride, InitrdOverride: i.InitrdOverride,
			BootScript: i.BootScript, AutoInstallFile: i.AutoInstallFile, AutoInstallChoices: i.AutoInstallChoices,
			AutoInstallType: i.AutoInstallScriptType,
			SourceURL:       i.SourceURL, SHA256: i.Checksum, CatalogueID: i.CatalogueID, CatalogueRelease: i.CatalogueRelease,
			Extracted: i.Extracted || usesBootFiles(i.BootMethod), NetbootFiles: i.NetbootAvailable,
		}
		if p := i.Pending; p != nil {
			image.SHA256 = orText(p.SHA256, image.SHA256)
			image.Extracted = image.Extracted || p.Extract
			image.NetbootFiles = image.NetbootFiles || p.Netboot
		}
		if i.GroupID != nil {
			image.Group = s.imageGroups[*i.GroupID]
		}
		if i.AutoInstallEnabled != (i.AutoInstallFile != "" || i.AutoInstallScript != "") {
			image.AutoInstallEnabled = ptr(i.AutoInstallEnabled)
		}
		if i.AutoInstallScript != "" {
			if s.scripts {
				image.AutoInstallScript = ptr(i.AutoInstallScript)
				s.held["images/"+i.Filename+"/auto_install_script"] = true
			} else {
				s.secret(true, "images", i.Filename, "auto_install_script")
			}
		}
		if image.BootPasswordRequired {
			s.secret(i.BootPasswordHash != "", "images", i.Filename, "boot_password")
		}
		s.document.Images = append(s.document.Images, image)
	}
	sortBy(s.document.Images, func(i Image) string { return i.Filename })
	return nil
}

func usesBootFiles(method string) bool { return method == "kernel" || method == "nfs" }

func (s *state) readDeploymentProfiles(store storage.Storage) error {
	disks, err := store.ListDiskImages()
	if err != nil {
		return err
	}
	for _, d := range disks {
		s.diskImages[d.ID] = d.Name
	}
	profiles, err := store.ListDeploymentProfiles()
	if err != nil {
		return err
	}
	s.document.DeploymentProfiles = []DeploymentProfile{}
	for _, p := range profiles {
		s.profiles[p.ID] = p.Name
		profile := DeploymentProfile{
			Name: p.Name, Description: p.Description, Image: p.ImageFilename, AutoInstallFile: p.AutoInstallFile,
			SANTarget: nameOf(s.sanTargets, p.SANTargetID), BootFromSAN: p.BootFromSAN, BootloaderSet: p.BootloaderSet,
			DiskImage: nameOf(s.diskImages, p.DiskImageID), FirstBootAction: p.FirstBootAction, ShowPublicImages: p.ShowPublicImages,
		}
		if setup := p.Setup; setup != nil {
			profile.Setup = &Setup{
				System: setup.System, Accounts: []Account{}, DiskChoice: setup.DiskChoice, Disk: setup.Disk, Layout: setup.Layout,
				Language: setup.Language, Keyboard: setup.Keyboard, Timezone: setup.Timezone, Packages: setup.Packages,
				Mirror: setup.Mirror, MirrorChannel: setup.MirrorChannel, Commands: setup.Commands, Edition: setup.Edition,
			}
			for _, a := range setup.Accounts {
				profile.Setup.Accounts = append(profile.Setup.Accounts, Account{Username: a.Username, FullName: a.FullName, Admin: a.Admin, SSHKeys: a.SSHKeys})
				if a.HasPassword() || a.PasswordMissing {
					s.secret(a.HasPassword(), accountSecret(p.Name, a.Username)...)
				}
			}
			if setup.ProductKey != "" {
				s.secret(true, "deployment_profiles", p.Name, "product_key")
			}
		}
		s.document.DeploymentProfiles = append(s.document.DeploymentProfiles, profile)
	}
	sortBy(s.document.DeploymentProfiles, func(p DeploymentProfile) string { return p.Name })
	return nil
}

func accountSecret(profile, username string) []string {
	return []string{"deployment_profiles", profile, "accounts", username, "password"}
}

func (s *state) readClientGroups(store storage.Storage) error {
	groups, err := store.ListClientGroups()
	if err != nil {
		return err
	}
	s.document.ClientGroups = []ClientGroup{}
	for _, g := range groups {
		s.clientGroups[g.ID] = g.Name
		s.document.ClientGroups = append(s.document.ClientGroups, ClientGroup{
			Name: g.Name, Description: g.Description, Enabled: ptr(g.Enabled), AllowedImages: g.AllowedImages, Profile: nameOf(s.profiles, g.ProfileID),
			BootloaderSet: g.BootloaderSet, WOLBroadcastAddress: g.WOLBroadcastAddr, StaggerDelayMillis: g.StaggerDelayMillis,
			BMC:             bmcOf(BMC{Protocol: g.BMCProtocol, Port: g.IPMIPort, Username: g.IPMIUsername, Insecure: g.IPMIInsecure}),
			AutoInstallFile: g.AutoInstallFile, AutoInstallChoices: g.AutoInstallChoices, Variables: g.Variables,
			SANTarget: nameOf(s.sanTargets, g.SANTargetID), BootFromSAN: g.BootFromSAN, ProxyDHCPNoVendorOption: g.ProxyDHCPNoVendorOption,
		})
		if g.IPMIPassword != "" {
			s.secret(true, "client_groups", g.Name, "bmc_password")
		}
	}
	sortBy(s.document.ClientGroups, func(g ClientGroup) string { return g.Name })
	return nil
}

func (s *state) readClients(store storage.Storage) error {
	clients, err := store.ListClients()
	if err != nil {
		return err
	}
	s.document.Clients = []Client{}
	for _, c := range clients {
		if !c.Static {
			continue
		}
		s.document.Clients = append(s.document.Clients, Client{
			MAC: c.MACAddress, Name: c.Name, Description: c.Description, Enabled: ptr(c.Enabled),
			Group: nameOf(s.clientGroups, c.ClientGroupID), Profile: nameOf(s.profiles, c.ProfileID),
			ShowPublicImages: ptr(c.ShowPublicImages), AllowedImages: c.AllowedImages, BootloaderSet: c.BootloaderSet, NativeTFTPBootFile: c.NativeTFTPBootFile,
			BMC:             bmcOf(BMC{Protocol: c.BMCProtocol, Host: c.IPMIHost, Port: c.IPMIPort, Username: c.IPMIUsername, Insecure: c.IPMIInsecure}),
			AutoInstallFile: c.AutoInstallFile, AutoInstallChoices: c.AutoInstallChoices, Variables: c.Variables,
			SANTarget: nameOf(s.sanTargets, c.SANTargetID), BootFromSAN: c.BootFromSAN, ProxyDHCPNoVendorOption: c.ProxyDHCPNoVendorOption,
		})
		if c.IPMIPassword != "" {
			s.secret(true, "clients", c.MACAddress, "bmc_password")
		}
	}
	sortBy(s.document.Clients, func(c Client) string { return c.MAC })
	return nil
}

func (s *state) readEnrolmentRules(store storage.Storage) error {
	rules, err := store.ListEnrolmentRules()
	if err != nil {
		return err
	}
	s.document.EnrolmentRules = []EnrolmentRule{}
	for _, r := range rules {
		s.document.EnrolmentRules = append(s.document.EnrolmentRules, EnrolmentRule{
			Name: r.Name, Priority: ptr(r.Priority), Enabled: ptr(r.Enabled), MACPrefix: r.MACPrefix, ManufacturerContains: r.ManufacturerContains,
			ProductContains: r.ProductContains, SerialPattern: r.SerialPattern, UUIDPrefix: r.UUIDPrefix, Firmware: r.Firmware,
			Group: nameOf(s.clientGroups, r.ClientGroupID), Profile: nameOf(s.profiles, r.ProfileID), MakeStatic: r.MakeStatic, NamePattern: r.NamePattern,
		})
	}
	return nil
}

func storedSchedules(store storage.Storage) ([]*models.ScheduledTask, error) {
	tasks, err := store.ListScheduledTasks()
	if err != nil {
		return nil, err
	}
	tasks = slices.DeleteFunc(tasks, func(t *models.ScheduledTask) bool { return t.ClientGroup == nil })
	sort.Slice(tasks, func(i, j int) bool {
		if tasks[i].Name != tasks[j].Name {
			return tasks[i].Name < tasks[j].Name
		}
		return tasks[i].ID < tasks[j].ID
	})
	return tasks, nil
}

func (s *state) readSchedules(store storage.Storage) error {
	tasks, err := storedSchedules(store)
	if err != nil {
		return err
	}
	s.document.Schedules = []Schedule{}
	for _, t := range tasks {
		param := t.ActionParam
		if id, ok := models.ParseNextBootSAN(param); ok && s.sanTargets[id] != "" {
			param = models.NextBootSANPrefix + s.sanTargets[id]
		}
		s.document.Schedules = append(s.document.Schedules, Schedule{
			Name: t.Name, Cron: t.CronExpr, Group: s.clientGroups[t.ClientGroupID], Action: t.ActionType, Param: param, Enabled: ptr(t.Enabled),
		})
	}
	return nil
}

func (s *state) readTools(store storage.Storage) error {
	tools, err := store.ListBootTools()
	if err != nil {
		return err
	}
	s.document.Tools = []Tool{}
	for _, t := range tools {
		tool := Tool{Name: t.Name, Enabled: t.Enabled, Order: t.Order}
		if t.Custom {
			tool.Custom = &CustomTool{
				DisplayName: t.DisplayName, Description: t.Description, Version: t.Version, DownloadURL: t.DownloadURL, DownloadURLBIOS: t.DownloadURLBIOS,
				KernelPath: t.KernelPath, KernelPathBIOS: t.KernelPathBIOS, InitrdPath: t.InitrdPath, BootParams: t.BootParams,
				BootMethod: t.BootMethod, ArchiveType: t.ArchiveType,
			}
		}
		s.document.Tools = append(s.document.Tools, tool)
	}
	sortBy(s.document.Tools, func(t Tool) string { return t.Name })
	return nil
}

func (s *state) readDistroProfiles(store storage.Storage) error {
	profiles, err := store.ListDistroProfiles()
	if err != nil {
		return err
	}
	s.document.DistroProfiles = []DistroProfile{}
	for _, p := range profiles {
		if !p.Custom {
			continue
		}
		profile := DistroProfile{
			ID: p.ProfileID, DisplayName: p.DisplayName, Family: p.Family, FilenamePatterns: p.FilenamePatterns,
			KernelPaths: p.KernelPaths, InitrdPaths: p.InitrdPaths, SquashfsPaths: p.SquashfsPaths,
			DefaultBootParams: p.DefaultBootParams, BootParamsWithSquashfs: p.BootParamsWithSquashfs,
			AutoInstallType: p.AutoInstallType, BootMethod: p.BootMethod, Version: p.Version,
		}
		for _, preset := range p.PackageMirrors {
			profile.PackageMirrors = append(profile.PackageMirrors, MirrorPreset{
				ID: preset.ID, Name: preset.Name, SizeHint: preset.SizeHint, Notes: preset.Notes, Source: sourceOf(preset.PackageMirrorConfig),
			})
		}
		s.document.DistroProfiles = append(s.document.DistroProfiles, profile)
	}
	sortBy(s.document.DistroProfiles, func(p DistroProfile) string { return p.ID })
	return nil
}

func sourceOf(c models.PackageMirrorConfig) Source {
	return Source{
		Format: c.Format, Upstreams: c.Upstreams, Repositories: c.Repositories, Components: c.Components, Architectures: c.Architectures,
		Layout: c.Layout, VerifySignatures: c.VerifySignatures, Keyring: c.Keyring, KeyURLs: c.KeyURLs, TrustedKeys: c.TrustedKeys,
		KeyringPackage: c.KeyringPackage, AllowExpired: c.AllowExpired, ClientKey: c.ClientKey, Archive: c.Archive,
	}
}

func (s Source) config() models.PackageMirrorConfig {
	return models.PackageMirrorConfig{
		Format: s.Format, Upstreams: s.Upstreams, Repositories: s.Repositories, Components: s.Components, Architectures: s.Architectures,
		Layout: s.Layout, VerifySignatures: s.VerifySignatures, Keyring: s.Keyring, KeyURLs: s.KeyURLs, TrustedKeys: s.TrustedKeys,
		KeyringPackage: s.KeyringPackage, AllowExpired: s.AllowExpired, ClientKey: s.ClientKey, Archive: s.Archive,
	}
}

func (s *state) readMirrors(store storage.Storage) error {
	mirrors, err := store.ListPackageMirrors()
	if err != nil {
		return err
	}
	s.document.Mirrors = []Mirror{}
	for _, m := range mirrors {
		channels, err := store.ListPackageChannels(m.ID)
		if err != nil {
			return err
		}
		item := Mirror{
			Name: m.Name, Preset: m.Preset, Enabled: ptr(m.Enabled), Source: sourceOf(m.PackageMirrorConfig), Schedule: m.Schedule,
			Parallel: m.Parallel, BandwidthMbps: m.BandwidthMbps, KeepSnapshots: m.KeepSnapshots, MinFreeGB: m.MinFreeGB,
		}
		if m.Location != mirror.DefaultLocation {
			item.Location = m.Location
		}
		for _, c := range channels {
			item.Channels = append(item.Channels, Channel{Name: c.Name, Follow: c.Follow})
		}
		s.document.Mirrors = append(s.document.Mirrors, item)
	}
	sortBy(s.document.Mirrors, func(m Mirror) string { return m.Name })
	return nil
}

func (s *state) readHousekeeping(store storage.Storage) error {
	settings, err := store.GetHousekeepingSettings()
	if err != nil {
		return err
	}
	s.document.Housekeeping = &Housekeeping{
		BootLogDays: settings.BootLogDays, InventoryHistoryDays: settings.InventoryHistoryDays, DiscoveredClientDays: settings.DiscoveredClientDays,
		AuditLogDays: settings.AuditLogDays, CatalogueCheckOff: settings.CatalogueCheckOff,
	}
	return nil
}

func (s *state) readWebhook(store storage.Storage) error {
	webhook, err := store.GetWebhookConfig()
	if err != nil {
		return err
	}
	if webhook.URL != "" {
		s.secret(true, "webhook")
	}
	return nil
}

func bmcOf(b BMC) *BMC {
	if b == (BMC{}) {
		return nil
	}
	return &b
}

func nameOf(names map[uint]string, id *uint) string {
	if id == nil {
		return ""
	}
	return names[*id]
}

func sortBy[T any](items []T, key func(T) string) {
	sort.SliceStable(items, func(i, j int) bool { return key(items[i]) < key(items[j]) })
}

func ptr[T any](value T) *T { return &value }
