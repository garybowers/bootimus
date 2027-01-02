package configfile

import (
	"errors"
	"fmt"
	"net"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"

	"bootimus/internal/autoinstall"
	"bootimus/internal/checksums"
	"bootimus/internal/deployment"
	"bootimus/internal/menulayout"
	"bootimus/internal/mirror"
	"bootimus/internal/models"
	"bootimus/internal/pathsafe"
	"bootimus/internal/storage"
	"bootimus/internal/tools"
	"bootimus/internal/unattended"

	"github.com/robfig/cron/v3"
)

const maxLockedTimeout = 86400

func (im *importer) importSANTargets() error {
	stored, err := im.store.ListSANTargets()
	if err != nil {
		return err
	}
	current := map[string]*models.SANTarget{}
	for _, t := range stored {
		current[t.Name] = t
	}
	for _, item := range im.document.SANTargets {
		target := models.SANTarget{}
		if existing := current[item.Name]; existing != nil {
			target = *existing
		}
		target.Name, target.Description, target.URI, target.InitiatorIQN = item.Name, item.Description, item.URI, item.InitiatorIQN
		target.CHAPUsername, target.ReverseCHAPUsername = item.CHAPUsername, item.ReverseCHAPUsername
		if target.CHAPUsername == "" {
			target.CHAPPassword = ""
		}
		if target.ReverseCHAPUsername == "" {
			target.ReverseCHAPPassword = ""
		}
		if err := storage.ValidateSANTarget(&target); err != nil {
			im.problem("san_targets", item.Name, err)
			continue
		}
		if target.ID == 0 {
			err = im.store.CreateSANTarget(&target)
		} else {
			err = im.store.UpdateSANTarget(target.ID, &target)
		}
		if err != nil {
			return fmt.Errorf("save SAN target %s: %w", item.Name, err)
		}
		im.sanTargets[item.Name] = target.ID
	}
	return nil
}

func (im *importer) importDistroProfiles() error {
	for _, item := range im.document.DistroProfiles {
		if item.ID == "" || item.DisplayName == "" {
			im.problem("distro_profiles", item.ID, errors.New("an ID and a display name are required"))
			continue
		}
		presets := models.PackageMirrorPresets{}
		for _, preset := range item.PackageMirrors {
			presets = append(presets, models.PackageMirrorPreset{
				ID: preset.ID, Name: preset.Name, SizeHint: preset.SizeHint, Notes: preset.Notes, PackageMirrorConfig: preset.Source.config(),
			})
		}
		if err := mirror.ValidatePresets(presets); err != nil {
			im.problem("distro_profiles", item.ID, err)
			continue
		}
		profile := models.DistroProfile{}
		if existing, err := im.store.GetDistroProfile(item.ID); err == nil {
			profile = *existing
		}
		profile.ProfileID, profile.DisplayName, profile.Family, profile.Version, profile.Custom = item.ID, item.DisplayName, item.Family, item.Version, true
		profile.FilenamePatterns, profile.KernelPaths, profile.InitrdPaths, profile.SquashfsPaths = item.FilenamePatterns, item.KernelPaths, item.InitrdPaths, item.SquashfsPaths
		profile.DefaultBootParams, profile.BootParamsWithSquashfs = item.DefaultBootParams, item.BootParamsWithSquashfs
		profile.AutoInstallType, profile.BootMethod, profile.PackageMirrors = item.AutoInstallType, item.BootMethod, presets
		if err := im.store.SaveDistroProfile(&profile); err != nil {
			return fmt.Errorf("save distro profile %s: %w", item.ID, err)
		}
	}
	return nil
}

func (im *importer) importTools() error {
	stored, err := im.store.ListBootTools()
	if err != nil {
		return err
	}
	current := map[string]*models.BootTool{}
	for _, t := range stored {
		current[t.Name] = t
	}
	for _, item := range im.document.Tools {
		tool := current[item.Name]
		switch {
		case item.Custom == nil && (tool == nil || tool.Custom):
			im.note(NoteToolUnknown, "tools", item.Name, "")
			continue
		case item.Custom != nil && tool != nil && !tool.Custom:
			im.problem("tools", item.Name, errors.New("this name belongs to a built-in tool"))
			continue
		case item.Custom != nil:
			if err := checkCustomTool(item); err != nil {
				im.problem("tools", item.Name, err)
				continue
			}
			if tool == nil {
				tool = &models.BootTool{Name: item.Name, Custom: true}
			}
			c := item.Custom
			tool.DisplayName, tool.Description, tool.Version = c.DisplayName, c.Description, c.Version
			tool.DownloadURL, tool.DownloadURLBIOS = c.DownloadURL, c.DownloadURLBIOS
			tool.KernelPath, tool.KernelPathBIOS, tool.InitrdPath, tool.BootParams = c.KernelPath, c.KernelPathBIOS, c.InitrdPath, c.BootParams
			tool.BootMethod, tool.ArchiveType = orText(c.BootMethod, "kernel"), orText(c.ArchiveType, "bin")
		}
		tool.Order, tool.Enabled = item.Order, item.Enabled && tool.Downloaded
		if item.Enabled && !tool.Downloaded {
			im.note(NoteToolMissing, "tools", item.Name, "")
		}
		if err := im.store.SaveBootTool(tool); err != nil {
			return fmt.Errorf("save tool %s: %w", item.Name, err)
		}
	}
	return nil
}

func checkCustomTool(item Tool) error {
	if !tools.ValidName(item.Name) {
		return errors.New("a tool name must be a plain name without slashes")
	}
	if item.Custom.DisplayName == "" || item.Custom.DownloadURL == "" {
		return errors.New("a display name and a download URL are required")
	}
	for _, file := range []string{item.Custom.KernelPath, item.Custom.KernelPathBIOS, item.Custom.InitrdPath} {
		if file != "" && !tools.ValidPath(file) {
			return fmt.Errorf("%q must be a relative path inside the tool directory", file)
		}
	}
	return nil
}

func splitGroup(groupPath string) (parent, name string) {
	if i := strings.LastIndex(groupPath, "/"); i >= 0 {
		parent, groupPath = groupPath[:i], groupPath[i+1:]
	}
	return parent, unescapeGroup.Replace(groupPath)
}

func (im *importer) importImageGroups() error {
	stored, err := im.store.ListImageGroups()
	if err != nil {
		return err
	}
	current := map[uint]*models.ImageGroup{}
	for _, g := range stored {
		g.Parent = nil
		current[g.ID] = g
	}
	items := slices.Clone(im.document.ImageGroups)
	sort.SliceStable(items, func(i, j int) bool {
		return strings.Count(items[i].Path, "/") < strings.Count(items[j].Path, "/")
	})
	for _, item := range items {
		parent, name := splitGroup(item.Path)
		if name == "" || name != strings.TrimSpace(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			im.problem("image_groups", item.Path, errors.New("a submenu needs a name, without control characters or spaces around it"))
			continue
		}
		if parent != "" && !im.groupDeclared(parent) {
			im.problem("image_groups", item.Path, fmt.Errorf("the submenu %q it belongs to is not in the file", parent))
			continue
		}
		group := models.ImageGroup{}
		if id, known := im.imageGroups[item.Path]; known {
			group = *current[id]
		}
		if parent != "" {
			parentID, known := im.imageGroups[parent]
			if !known {
				continue
			}
			group.ParentID = &parentID
		}
		group.Name, group.Description, group.Enabled, group.Order, group.FolderPath = name, item.Description, orDefault(item.Enabled), item.Order, item.Folder
		if group.ID == 0 {
			if err := im.store.CreateImageGroup(&group); err != nil {
				return fmt.Errorf("create submenu %s: %w", item.Path, err)
			}
			saved, err := im.store.GetImageGroup(group.ID)
			if err != nil {
				return fmt.Errorf("create submenu %s: %w", item.Path, err)
			}
			group.CreatedAt = saved.CreatedAt
		}
		if err := im.store.UpdateImageGroup(group.ID, &group); err != nil {
			return fmt.Errorf("save submenu %s: %w", item.Path, err)
		}
		im.imageGroups[item.Path] = group.ID
	}
	return nil
}

func (im *importer) groupDeclared(groupPath string) bool {
	return declared(im.document.ImageGroups, groupPath, func(g ImageGroup) string { return g.Path })
}

func (im *importer) menuEntries(section, item string, entries []string, root bool) models.StringSlice {
	stored := models.StringSlice{}
	for _, key := range entries {
		if kind, value := menulayout.Split(key); kind == menulayout.Group {
			id, known := im.imageGroups[value]
			if !known {
				if !im.groupDeclared(value) {
					im.problem(section, item, fmt.Errorf("there is no submenu called %q", value))
				}
				continue
			}
			key = menulayout.GroupKey(id)
		}
		if err := menulayout.Validate(key, root); err != nil {
			im.problem(section, item, err)
			continue
		}
		stored = append(stored, key)
	}
	return stored
}

func (im *importer) importMenu() error {
	layout := &models.MenuLayout{Entries: map[uint]models.StringSlice{}}
	for _, item := range im.document.ImageGroups {
		if id, known := im.imageGroups[item.Path]; known {
			layout.Entries[id] = im.menuEntries("image_groups", item.Path, item.Entries, false)
		}
	}
	item := im.document.Menu
	if item == nil {
		return im.store.SaveMenuLayout(layout)
	}
	if item.LockedTimeout < 0 || item.LockedTimeout > maxLockedTimeout {
		im.problem("menu", "", fmt.Errorf("the locked menu timeout must be between 0 and %d seconds", maxLockedTimeout))
	}
	timeout := 30
	if item.Timeout != nil {
		timeout = *item.Timeout
	}
	if timeout < 0 {
		im.problem("menu", "", errors.New("the menu timeout cannot be negative"))
	}
	theme, err := im.store.GetMenuTheme()
	if err != nil {
		return err
	}
	theme.Title, theme.MenuTimeout, theme.DefaultMenuItem = item.Title, timeout, item.DefaultItem
	theme.LockedMenuLocalBoot, theme.LockedMenuTimeout = item.LockedLocalBoot, item.LockedTimeout
	if err := protect(item.BootPasswordRequired, &theme.BootPasswordRequired, &theme.BootPasswordHash, &theme.BootPasswordRevision); err != nil {
		return err
	}
	if err := im.store.UpdateMenuTheme(theme); err != nil {
		return fmt.Errorf("save the boot menu: %w", err)
	}
	root := im.menuEntries("menu", "", item.Entries, true)
	layout.Root = &root
	return im.store.SaveMenuLayout(layout)
}

func (im *importer) importImages() error {
	for _, item := range im.document.Images {
		clean, ok := pathsafe.Local(item.Filename)
		extension := strings.ToLower(path.Ext(item.Filename))
		if !ok || filepath.ToSlash(clean) != item.Filename || (extension != ".iso" && extension != ".efi") {
			im.problem("images", item.Filename, errors.New("the file name must be a relative path ending in .iso or .efi"))
			continue
		}
		script, err := models.NormaliseBootScript(item.BootScript)
		if err != nil {
			im.problem("images", item.Filename, err)
			continue
		}
		for _, override := range []string{item.KernelOverride, item.InitrdOverride} {
			if override == "" {
				continue
			}
			if clean, ok := pathsafe.Local(override); !ok || filepath.ToSlash(clean) != override || strings.Contains(override, "..") {
				im.problem("images", item.Filename, fmt.Errorf("%q is not a path inside the extracted image", override))
			}
		}
		im.checkAutoInstall("images", item.Filename, item.AutoInstallFile, item.AutoInstallChoices)
		source, err := models.SourceAddress(item.SourceURL)
		if err != nil {
			im.problem("images", item.Filename, err)
		}
		checksum := ""
		if item.SHA256 != "" {
			if checksum, err = checksums.NormaliseSHA256(item.SHA256); err != nil {
				im.problem("images", item.Filename, err)
			}
		}
		group := im.reference("images", item.Filename, "submenu", item.Group, im.imageGroups, im.groupDeclared(item.Group))

		image := im.images[item.Filename]
		created := image == nil
		if created {
			image = &models.Image{Filename: item.Filename, SanbootCompatible: true}
			image.MenuPlaced = item.Group != im.folderGroup(item.Filename)
		} else if (image.GroupID == nil) != (group == nil) || group != nil && *image.GroupID != *group {
			image.MenuPlaced = true
		}
		image.Name, image.Description, image.Enabled, image.Public = orText(item.Name, item.Filename), item.Description, orDefault(item.Enabled), item.Public
		image.GroupID, image.Order, image.BootMenuExempt = group, item.Order, item.BootMenuExempt
		image.Distro, image.BootMethod, image.BootParams = item.Distro, orText(item.BootMethod, "sanboot"), item.BootParams
		image.KernelOverride, image.InitrdOverride, image.BootScript = item.KernelOverride, item.InitrdOverride, script
		image.AutoInstallFile, image.AutoInstallChoices, image.AutoInstallScriptType = item.AutoInstallFile, item.AutoInstallChoices, item.AutoInstallType
		if item.AutoInstallScript != nil {
			image.AutoInstallScript = *item.AutoInstallScript
		}
		image.AutoInstallEnabled = image.AutoInstallFile != "" || image.AutoInstallScript != ""
		if item.AutoInstallEnabled != nil {
			image.AutoInstallEnabled = *item.AutoInstallEnabled
		}
		if err := protect(item.BootPasswordRequired, &image.BootPasswordRequired, &image.BootPasswordHash, &image.BootPasswordRevision); err != nil {
			return err
		}
		if source != "" {
			image.SourceURL = source
		}
		if item.CatalogueID != "" {
			image.CatalogueID, image.CatalogueRelease = item.CatalogueID, item.CatalogueRelease
		}
		im.expectFile(image, item, checksum)
		if created {
			wanted := *image
			if err := im.store.CreateImage(image); err != nil {
				return fmt.Errorf("create image %s: %w", item.Filename, err)
			}
			wanted.ID, wanted.CreatedAt = image.ID, image.CreatedAt
			image = &wanted
		}
		if err := im.store.UpdateImage(item.Filename, image); err != nil {
			return fmt.Errorf("save image %s: %w", item.Filename, err)
		}
		im.images[item.Filename] = image
	}
	return nil
}

func (im *importer) expectFile(image *models.Image, item Image, checksum string) {
	present := im.onDisk(item.Filename)
	pending := &models.PendingImage{
		Missing: !present,
		Extract: !image.Extracted && (item.Extracted || usesBootFiles(item.BootMethod)),
	}
	pending.Netboot = pending.Extract && item.NetbootFiles
	if !present || image.Checksum == "" || image.Pending != nil && image.Pending.SHA256 != "" {
		pending.SHA256 = checksum
		if !present {
			pending.SHA256 = orText(checksum, image.Checksum)
		}
	} else if checksum != "" && image.Checksum != checksum {
		im.note(NoteImageDiffers, "images", item.Filename, "")
	}
	before := image.Pending
	image.Pending = pending
	image.SettlePending()
	if image.Pending == nil {
		return
	}
	image.Pending.Requested = im.options.DownloadISOs && (present || image.SourceURL != "") || before != nil && before.Requested
	if image.Pending.Requested {
		im.asked++
	}
	if before == nil || *before != *image.Pending {
		im.waiting++
	}
	switch {
	case present:
		im.note(NoteImageUnfinished, "images", item.Filename, "")
	case image.SourceURL == "":
		im.note(NoteImageMissing, "images", item.Filename, "")
	default:
		im.note(NoteImageDownload, "images", item.Filename, image.SourceURL)
	}
}

func (im *importer) folderGroup(filename string) string {
	folder := path.Dir(filename)
	if folder == "." {
		return ""
	}
	for _, g := range im.document.ImageGroups {
		if g.Folder == folder {
			return g.Path
		}
	}
	return ""
}

func (im *importer) importDeploymentProfiles() error {
	stored, err := im.store.ListDeploymentProfiles()
	if err != nil {
		return err
	}
	current := map[string]*models.DeploymentProfile{}
	for _, p := range stored {
		current[p.Name] = p
	}
	for _, item := range im.document.DeploymentProfiles {
		profile := models.DeploymentProfile{}
		if existing := current[item.Name]; existing != nil {
			profile = *existing
		}
		profile.Name, profile.Description, profile.ImageFilename, profile.AutoInstallFile = item.Name, item.Description, item.Image, item.AutoInstallFile
		profile.SANTargetID, profile.BootFromSAN = im.sanTarget("deployment_profiles", item.Name, item.SANTarget), item.BootFromSAN
		profile.BootloaderSet, profile.FirstBootAction, profile.ShowPublicImages = item.BootloaderSet, item.FirstBootAction, item.ShowPublicImages
		profile.DiskImageID = nil
		if item.DiskImage != "" {
			if id, known := im.diskImages[item.DiskImage]; known {
				profile.DiskImageID = &id
			} else {
				im.note(NoteDiskImage, "deployment_profiles", item.Name, item.DiskImage)
				if profile.FirstBootAction == models.FirstBootActionDeploy {
					profile.FirstBootAction = models.FirstBootActionNone
				}
			}
		}
		im.checkBootloaderSet("deployment_profiles", item.Name, item.BootloaderSet)
		im.checkAutoInstall("deployment_profiles", item.Name, item.AutoInstallFile, nil)
		failed := len(im.problems)
		if profile.Setup, err = im.setup(item, profile.Setup); err != nil {
			im.problem("deployment_profiles", item.Name, err)
		} else if err := storage.ValidateDeploymentProfile(&profile); err != nil {
			im.problem("deployment_profiles", item.Name, err)
		} else if item.Image != "" {
			image := im.images[item.Image]
			if image == nil {
				if !declared(im.document.Images, item.Image, func(i Image) string { return i.Filename }) {
					im.problem("deployment_profiles", item.Name, fmt.Errorf("there is no image called %q", item.Image))
				}
			} else if profile.Setup != nil {
				if err := unattended.CheckSetupImage(profile.Setup, image); err != nil {
					im.problem("deployment_profiles", item.Name, err)
				}
			}
		}
		if len(im.problems) > failed {
			continue
		}
		if profile.ID == 0 {
			err = im.store.CreateDeploymentProfile(&profile)
		} else {
			err = im.store.UpdateDeploymentProfile(profile.ID, &profile)
		}
		if err != nil {
			return fmt.Errorf("save deployment profile %s: %w", item.Name, err)
		}
		im.profiles[item.Name] = profile.ID
	}
	return nil
}

func (im *importer) setup(item DeploymentProfile, previous *models.InstallSetup) (*models.InstallSetup, error) {
	if item.Setup == nil {
		return nil, nil
	}
	s := item.Setup
	form := &unattended.Form{
		System: s.System, DiskChoice: s.DiskChoice, Disk: s.Disk, Layout: s.Layout, Language: s.Language, Keyboard: s.Keyboard, Timezone: s.Timezone,
		Packages: s.Packages, Mirror: s.Mirror, MirrorChannel: s.MirrorChannel, Commands: s.Commands, Edition: s.Edition, HasProductKey: true,
	}
	for _, a := range s.Accounts {
		listed := im.listed[strings.Join(accountSecret(item.Name, a.Username), "/")]
		has := listed
		if previous != nil && previous.System == s.System {
			for _, old := range previous.Accounts {
				has = has || strings.EqualFold(old.Username, a.Username) && old.HasPassword()
			}
		}
		form.Accounts = append(form.Accounts, unattended.AccountForm{
			Username: a.Username, FullName: a.FullName, Admin: a.Admin, SSHKeys: a.SSHKeys, HasPassword: has, AllowMissingPassword: listed,
		})
	}
	return form.Setup(previous, im.options.Vault)
}

func (b *BMC) orEmpty() BMC {
	if b == nil {
		return BMC{}
	}
	return *b
}

func (im *importer) importClientGroups() error {
	stored, err := im.store.ListClientGroups()
	if err != nil {
		return err
	}
	current := map[string]*models.ClientGroup{}
	for _, g := range stored {
		current[g.Name] = g
	}
	for _, item := range im.document.ClientGroups {
		if item.Name == "" {
			im.problem("client_groups", "", errors.New("a group needs a name"))
			continue
		}
		if item.BMC != nil && item.BMC.Host != "" {
			im.problem("client_groups", item.Name, errors.New("the remote management host belongs to a client, not to a group"))
		}
		if err := autoinstall.ValidateVariableNames(item.Variables); err != nil {
			im.problem("client_groups", item.Name, err)
		}
		im.checkBootloaderSet("client_groups", item.Name, item.BootloaderSet)
		im.checkAutoInstall("client_groups", item.Name, item.AutoInstallFile, item.AutoInstallChoices)
		group := models.ClientGroup{}
		if existing := current[item.Name]; existing != nil {
			group = *existing
		}
		bmc := item.BMC.orEmpty()
		group.Name, group.Description, group.Enabled, group.AllowedImages = item.Name, item.Description, orDefault(item.Enabled), item.AllowedImages
		group.ProfileID, group.BootloaderSet = im.profile("client_groups", item.Name, item.Profile), item.BootloaderSet
		group.WOLBroadcastAddr, group.StaggerDelayMillis = item.WOLBroadcastAddress, item.StaggerDelayMillis
		group.BMCProtocol, group.IPMIPort, group.IPMIUsername, group.IPMIInsecure = bmc.Protocol, bmc.Port, bmc.Username, bmc.Insecure
		group.AutoInstallFile, group.AutoInstallChoices, group.Variables = item.AutoInstallFile, item.AutoInstallChoices, item.Variables
		group.SANTargetID, group.BootFromSAN = im.sanTarget("client_groups", item.Name, item.SANTarget), item.BootFromSAN
		group.ProxyDHCPNoVendorOption = item.ProxyDHCPNoVendorOption
		if group.ID == 0 {
			created := group
			if err := im.store.CreateClientGroup(&created); err != nil {
				return fmt.Errorf("create client group %s: %w", item.Name, err)
			}
			group.ID = created.ID
		}
		if err := im.store.UpdateClientGroup(group.ID, &group); err != nil {
			return fmt.Errorf("save client group %s: %w", item.Name, err)
		}
		im.clientGroups[item.Name] = group.ID
	}
	return nil
}

func (im *importer) importClients() error {
	stored, err := im.store.ListClients()
	if err != nil {
		return err
	}
	current := map[string]*models.Client{}
	for _, c := range stored {
		current[c.MACAddress] = c
	}
	for _, item := range im.document.Clients {
		mac := item.MAC
		existing := current[mac]
		if existing == nil {
			mac = autoinstall.NormaliseMAC(mac)
			if address, err := net.ParseMAC(mac); err != nil || len(address) != 6 {
				im.problem("clients", item.MAC, errors.New("this is not a MAC address, such as aa:bb:cc:dd:ee:ff"))
				continue
			}
			existing = current[mac]
		}
		if err := models.ValidateNativeTFTPBootFile(item.NativeTFTPBootFile); err != nil {
			im.problem("clients", mac, err)
		}
		if err := autoinstall.ValidateVariableNames(item.Variables); err != nil {
			im.problem("clients", mac, err)
		}
		im.checkBootloaderSet("clients", mac, item.BootloaderSet)
		im.checkAutoInstall("clients", mac, item.AutoInstallFile, item.AutoInstallChoices)
		client := models.Client{MACAddress: mac}
		if existing != nil {
			client = *existing
		}
		bmc := item.BMC.orEmpty()
		client.Name, client.Description, client.Enabled, client.Static = item.Name, item.Description, orDefault(item.Enabled), true
		client.ClientGroupID, client.ProfileID = im.clientGroup("clients", mac, item.Group), im.profile("clients", mac, item.Profile)
		client.ShowPublicImages, client.BootloaderSet, client.NativeTFTPBootFile = orDefault(item.ShowPublicImages), item.BootloaderSet, item.NativeTFTPBootFile
		client.BMCProtocol, client.IPMIHost, client.IPMIPort, client.IPMIUsername, client.IPMIInsecure = bmc.Protocol, bmc.Host, bmc.Port, bmc.Username, bmc.Insecure
		client.AutoInstallFile, client.AutoInstallChoices, client.Variables = item.AutoInstallFile, item.AutoInstallChoices, item.Variables
		client.SANTargetID, client.BootFromSAN = im.sanTarget("clients", mac, item.SANTarget), item.BootFromSAN
		client.ProxyDHCPNoVendorOption = item.ProxyDHCPNoVendorOption
		if len(im.problems) > 0 {
			continue
		}
		if existing == nil {
			created := client
			if err := im.store.CreateClient(&created); err != nil {
				return fmt.Errorf("create client %s: %w", mac, err)
			}
			client.ID = created.ID
		}
		if err := im.store.UpdateClient(mac, &client); err != nil {
			return fmt.Errorf("save client %s: %w", mac, err)
		}
		if err := im.store.AssignImagesToClient(mac, item.AllowedImages); err != nil {
			return fmt.Errorf("save the images of client %s: %w", mac, err)
		}
	}
	return nil
}

func (im *importer) importEnrolmentRules() error {
	stored, err := im.store.ListEnrolmentRules()
	if err != nil {
		return err
	}
	current := map[string][]*models.EnrolmentRule{}
	for _, r := range stored {
		current[r.Name] = append(current[r.Name], r)
	}
	for _, item := range im.document.EnrolmentRules {
		rule := models.EnrolmentRule{}
		if same := current[item.Name]; len(same) > 0 {
			rule, current[item.Name] = *same[0], same[1:]
		}
		rule.Name, rule.Priority, rule.Enabled = item.Name, 100, orDefault(item.Enabled)
		if item.Priority != nil {
			rule.Priority = *item.Priority
		}
		rule.MACPrefix, rule.ManufacturerContains, rule.ProductContains = item.MACPrefix, item.ManufacturerContains, item.ProductContains
		rule.SerialPattern, rule.UUIDPrefix, rule.Firmware = item.SerialPattern, item.UUIDPrefix, item.Firmware
		rule.MakeStatic, rule.NamePattern = item.MakeStatic, item.NamePattern
		failed := len(im.problems)
		rule.ClientGroupID = im.clientGroup("enrolment_rules", item.Name, item.Group)
		rule.ProfileID = im.profile("enrolment_rules", item.Name, item.Profile)
		if len(im.problems) > failed {
			continue
		}
		if err := deployment.ValidateRule(&rule); err != nil {
			im.problem("enrolment_rules", item.Name, err)
			continue
		}
		if rule.ID == 0 {
			err = im.store.CreateEnrolmentRule(&rule)
		} else {
			err = im.store.UpdateEnrolmentRule(rule.ID, &rule)
		}
		if err != nil {
			return fmt.Errorf("save enrolment rule %s: %w", item.Name, err)
		}
	}
	return nil
}

func (im *importer) importSchedules() error {
	stored, err := storedSchedules(im.store)
	if err != nil {
		return err
	}
	current := map[string][]*models.ScheduledTask{}
	for _, t := range stored {
		current[t.Name] = append(current[t.Name], t)
	}
	for _, item := range im.document.Schedules {
		task := models.ScheduledTask{}
		if same := current[item.Name]; len(same) > 0 {
			task, current[item.Name] = *same[0], same[1:]
			task.ClientGroup = nil
		}
		if item.Name == "" || item.Action == "" || item.Group == "" {
			im.problem("schedules", item.Name, errors.New("a name, a group and an action are required"))
			continue
		}
		if _, err := cron.ParseStandard(item.Cron); err != nil {
			im.problem("schedules", item.Name, fmt.Errorf("%q is not a cron schedule", item.Cron))
			continue
		}
		group := im.clientGroup("schedules", item.Name, item.Group)
		if group == nil {
			continue
		}
		param := item.Param
		if name, isSAN := strings.CutPrefix(param, models.NextBootSANPrefix); isSAN {
			if id, known := im.sanTargets[name]; known {
				param = fmt.Sprintf("%s%d", models.NextBootSANPrefix, id)
			} else {
				im.note(NoteScheduleSANMissing, "schedules", item.Name, name)
			}
		}
		task.Name, task.CronExpr, task.ClientGroupID, task.ActionType, task.ActionParam, task.Enabled = item.Name, item.Cron, *group, item.Action, param, orDefault(item.Enabled)
		if task.ID == 0 {
			err = im.store.CreateScheduledTask(&task)
		} else {
			err = im.store.UpdateScheduledTask(task.ID, &task)
		}
		if err != nil {
			return fmt.Errorf("save schedule %s: %w", item.Name, err)
		}
	}
	return nil
}

func (im *importer) importMirrors() error {
	locations, err := im.store.ListPackageLocations()
	if err != nil {
		return err
	}
	for _, item := range im.document.Mirrors {
		wanted := &models.PackageMirror{
			Name: item.Name, Preset: item.Preset, Enabled: orDefault(item.Enabled), Location: item.Location, PackageMirrorConfig: item.Source.config(),
			Schedule: item.Schedule, Parallel: item.Parallel, BandwidthMbps: item.BandwidthMbps, KeepSnapshots: item.KeepSnapshots, MinFreeGB: item.MinFreeGB,
		}
		mirror.Normalise(wanted)
		if err := mirror.Validate(wanted); err != nil {
			im.problem("mirrors", item.Name, err)
			continue
		}
		for _, c := range item.Channels {
			if err := mirror.CheckChannelName(c.Name); err != nil {
				im.problem("mirrors", item.Name, err)
			}
		}
		existing, err := im.store.GetPackageMirror(item.Name)
		if err != nil {
			if wanted.Location != mirror.DefaultLocation && !slices.ContainsFunc(locations, func(l *models.PackageLocation) bool { return l.Name == wanted.Location }) {
				im.note(NoteMirrorLocation, "mirrors", item.Name, wanted.Location)
				continue
			}
			if len(im.problems) > 0 {
				continue
			}
			if err := im.createMirror(wanted, item.Channels); err != nil {
				return fmt.Errorf("create mirror %s: %w", item.Name, err)
			}
			im.note(NoteMirrorSync, "mirrors", item.Name, "")
			continue
		}
		if wanted.Format != existing.Format {
			im.problem("mirrors", item.Name, errors.New("the format of a mirror cannot change; use another name for the new one"))
			continue
		}
		if wanted.Location != orText(existing.Location, mirror.DefaultLocation) {
			im.note(NoteMirrorMoved, "mirrors", item.Name, wanted.Location)
		}
		if len(im.problems) > 0 {
			continue
		}
		wanted.ID = existing.ID
		if err := im.store.UpdatePackageMirror(wanted); err != nil {
			return fmt.Errorf("save mirror %s: %w", item.Name, err)
		}
		if err := im.saveChannels(existing.ID, item.Channels); err != nil {
			return fmt.Errorf("save the channels of mirror %s: %w", item.Name, err)
		}
	}
	return nil
}

func (im *importer) createMirror(wanted *models.PackageMirror, channels []Channel) error {
	if len(channels) == 0 {
		for _, name := range mirror.DefaultChannels {
			channels = append(channels, Channel{Name: name, Follow: true})
		}
	}
	rows := make([]*models.PackageChannel, len(channels))
	for i, c := range channels {
		rows[i] = &models.PackageChannel{Name: c.Name, Follow: c.Follow}
	}
	return im.store.CreatePackageMirror(wanted, rows)
}

func (im *importer) saveChannels(mirrorID uint, channels []Channel) error {
	stored, err := im.store.ListPackageChannels(mirrorID)
	if err != nil {
		return err
	}
	for _, item := range channels {
		channel := &models.PackageChannel{MirrorID: mirrorID, Name: item.Name}
		for _, existing := range stored {
			if existing.Name == item.Name {
				channel = existing
			}
		}
		if channel.ID != 0 && channel.Follow == item.Follow {
			continue
		}
		channel.Follow = item.Follow
		if err := im.store.SavePackageChannel(channel); err != nil {
			return err
		}
	}
	return nil
}

func (im *importer) importHousekeeping() error {
	item := im.document.Housekeeping
	if item == nil {
		return nil
	}
	for _, days := range []int{item.BootLogDays, item.InventoryHistoryDays, item.DiscoveredClientDays, item.AuditLogDays} {
		if days < 0 {
			im.problem("housekeeping", "", errors.New("retention periods cannot be negative"))
			return nil
		}
	}
	settings, err := im.store.GetHousekeepingSettings()
	if err != nil {
		return err
	}
	settings.BootLogDays, settings.InventoryHistoryDays = item.BootLogDays, item.InventoryHistoryDays
	settings.DiscoveredClientDays, settings.AuditLogDays = item.DiscoveredClientDays, item.AuditLogDays
	settings.CatalogueCheckOff = item.CatalogueCheckOff
	return im.store.UpdateHousekeepingSettings(settings)
}
