package configfile

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"bootimus/internal/autoinstall"
	"bootimus/internal/menulayout"
	"bootimus/internal/models"
	"bootimus/internal/storage"
	"bootimus/internal/storage/storagetest"
	"bootimus/internal/unattended"
)

const (
	testMAC     = "aa:bb:cc:dd:ee:01"
	accountHash = "$6$rounds=5000$saltsalt$accounthash"
)

var secretValues = []string{"bmc-secret", "group-bmc-secret", "chap-secret", "reverse-secret", "menu-hash-secret", "image-hash-secret", accountHash, "hook-secret", "embedded-secret"}

type site struct {
	store   storage.Storage
	library *autoinstall.Library
	isoDir  string
}

func newSite(t *testing.T) *site {
	t.Helper()
	library, err := autoinstall.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &site{store: storagetest.New(t), library: library, isoDir: t.TempDir()}
}

func (s *site) options() ImportOptions {
	return ImportOptions{Library: s.library, Vault: unattended.NewVault(s.isoDir), ISODir: s.isoDir}
}

func (s *site) export(t *testing.T, scripts bool) *Document {
	t.Helper()
	document, err := Export(s.store, ExportOptions{AutoInstall: scripts, Library: s.library})
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	return document
}

func (s *site) apply(t *testing.T, document *Document, change func(*ImportOptions)) *Result {
	t.Helper()
	options := s.options()
	options.Apply = true
	if change != nil {
		change(&options)
	}
	result, err := Import(s.store, document, options)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	return result
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fill(t *testing.T, s *site) {
	t.Helper()
	store := s.store
	must(t, s.library.Write("debian", "web.cfg", "d-i passwd/root-password password embedded-secret\n"))
	must(t, s.library.Write("windows", "office.xml", "<unattend/>\n"))

	target := &models.SANTarget{Name: "Disk A", Description: "First", URI: "iscsi:10.0.0.5::::iqn.2026-01.test:a", InitiatorIQN: "iqn.2026-01.test:host",
		CHAPUsername: "chap", CHAPPassword: "chap-secret", ReverseCHAPUsername: "back", ReverseCHAPPassword: "reverse-secret"}
	must(t, store.CreateSANTarget(target))

	linux := &models.ImageGroup{Name: "Linux", Description: "Servers", Enabled: true, Order: 2}
	must(t, store.CreateImageGroup(linux))
	nested := &models.ImageGroup{Name: "Debian/Ubuntu ~ LTS", Enabled: true, ParentID: &linux.ID, FolderPath: "debian"}
	must(t, store.CreateImageGroup(nested))
	nested.Enabled = false
	must(t, store.UpdateImageGroup(nested.ID, nested))

	image := &models.Image{Name: "Debian 13", Filename: "debian-13.iso", Description: "Stable", Enabled: true, Public: true, Order: 3, GroupID: &nested.ID, MenuPlaced: true,
		BootPasswordRequired: true, BootPasswordHash: "image-hash-secret", BootMenuExempt: true, Distro: "debian", BootMethod: "kernel", BootParams: "quiet  splash ",
		KernelOverride: "a/vmlinuz", InitrdOverride: "a/initrd", BootScript: "#!ipxe\n\techo hi", AutoInstallFile: "debian/web.cfg",
		AutoInstallScript: "embedded-secret", AutoInstallScriptType: "preseed", AutoInstallChoices: models.StringSlice{"windows/office.xml"},
		SourceURL: "https://cdimage.example.org/debian-13.iso", Checksum: strings.Repeat("ab", 32), CatalogueID: "debian", CatalogueRelease: "13", Extracted: true, NetbootAvailable: true}
	must(t, store.CreateImage(image))

	theme, err := store.GetMenuTheme()
	must(t, err)
	theme.Title, theme.MenuTimeout, theme.DefaultMenuItem = "Büro: menu #1", 0, "local"
	theme.LockedMenuLocalBoot, theme.LockedMenuTimeout = true, 60
	theme.BootPasswordRequired, theme.BootPasswordHash = true, "menu-hash-secret"
	must(t, store.UpdateMenuTheme(theme))
	root := models.StringSlice{menulayout.GroupKey(linux.ID)}
	must(t, store.SaveMenuLayout(&models.MenuLayout{Root: &root, Entries: map[uint]models.StringSlice{linux.ID: {menulayout.GroupKey(nested.ID)}}}))

	public := false
	install := &models.DeploymentProfile{Name: "Web server", Description: "nginx", ImageFilename: image.Filename, SANTargetID: &target.ID, BootFromSAN: true,
		BootloaderSet: "default", FirstBootAction: models.FirstBootActionInstall, ShowPublicImages: &public,
		Setup: &models.InstallSetup{System: models.InstallSystemLinux, DiskChoice: models.InstallDiskNamed, Disk: "/dev/sda", Layout: models.InstallLayoutLVM,
			Language: "en_GB", Keyboard: "gb", Timezone: "Europe/London", Packages: []string{"nginx"}, Mirror: "debian", MirrorChannel: "stable", Commands: "\techo one\necho two\n",
			Accounts: []models.InstallAccount{{Username: "ops", FullName: "Operations", Admin: true, PasswordHash: accountHash}}}}
	must(t, store.CreateDeploymentProfile(install))
	must(t, store.CreateDeploymentProfile(&models.DeploymentProfile{Name: "Own file", AutoInstallFile: "debian/web.cfg"}))

	group := &models.ClientGroup{Name: "Lab", Description: "Room 4", Enabled: true}
	must(t, store.CreateClientGroup(group))
	group.Enabled, group.AllowedImages, group.ProfileID, group.BootloaderSet = false, models.StringSlice{image.Filename}, &install.ID, "default"
	group.WOLBroadcastAddr, group.StaggerDelayMillis = "10.0.0.255", 250
	group.BMCProtocol, group.IPMIPort, group.IPMIUsername, group.IPMIPassword, group.IPMIInsecure = "ipmi", 623, "admin", "group-bmc-secret", true
	group.AutoInstallFile, group.AutoInstallChoices = "debian/web.cfg", models.StringSlice{"windows/office.xml"}
	group.Variables, group.SANTargetID, group.BootFromSAN, group.ProxyDHCPNoVendorOption = models.StringMap{"site": "one"}, &target.ID, true, true
	must(t, store.UpdateClientGroup(group.ID, group))

	client := &models.Client{MACAddress: testMAC, Name: "lab-01", Enabled: true, ShowPublicImages: true, Static: true}
	must(t, store.CreateClient(client))
	client.Description, client.Enabled, client.ShowPublicImages, client.ClientGroupID, client.ProfileID = "Desk", false, false, &group.ID, &install.ID
	client.BootloaderSet, client.NativeTFTPBootFile = "default", "lab01/pxelinux.0"
	client.BMCProtocol, client.IPMIHost, client.IPMIPort, client.IPMIUsername, client.IPMIPassword, client.IPMIInsecure = "redfish", "10.0.0.9", 443, "root", "bmc-secret", true
	client.AutoInstallFile, client.AutoInstallChoices = "debian/web.cfg", models.StringSlice{"windows/office.xml"}
	client.Variables, client.SANTargetID, client.BootFromSAN, client.ProxyDHCPNoVendorOption = models.StringMap{"host": "lab-01"}, &target.ID, true, true
	must(t, store.UpdateClient(testMAC, client))
	must(t, store.AssignImagesToClient(testMAC, []string{image.Filename}))
	must(t, store.CreateClient(&models.Client{MACAddress: "aa:bb:cc:dd:ee:99", Enabled: true}))

	for _, prefix := range []string{"aa:bb", "cc:dd"} {
		must(t, store.CreateEnrolmentRule(&models.EnrolmentRule{Name: "Dell", Priority: 5, Enabled: true, MACPrefix: prefix, ManufacturerContains: "Dell", ProductContains: "Opti",
			SerialPattern: "^A", UUIDPrefix: "4c4c", Firmware: "uefi", ClientGroupID: &group.ID, ProfileID: &install.ID, MakeStatic: true, NamePattern: "pc-{serial}"}))
	}
	must(t, store.CreateScheduledTask(&models.ScheduledTask{Name: "Nightly", CronExpr: "0 2 * * *", ClientGroupID: group.ID, ActionType: "next-boot", ActionParam: models.NextBootSANPrefix + "1", Enabled: true}))
	tasks, err := store.ListScheduledTasks()
	must(t, err)
	tasks[0].ActionParam, tasks[0].ClientGroup = models.NextBootSANPrefix+uintText(target.ID), nil
	must(t, store.UpdateScheduledTask(tasks[0].ID, tasks[0]))

	must(t, store.SaveBootTool(&models.BootTool{Name: "mytool", Custom: true, Order: 4, DisplayName: "My tool", Description: "Mine", Version: "1", DownloadURL: "https://example.com/t.zip",
		DownloadURLBIOS: "https://example.com/b.zip", KernelPath: "k", KernelPathBIOS: "kb", InitrdPath: "i", BootParams: "quiet", BootMethod: "kernel", ArchiveType: "zip"}))
	must(t, store.SaveDistroProfile(&models.DistroProfile{ProfileID: "mine", DisplayName: "Mine", Family: "debian", FilenamePatterns: models.StringSlice{"mine-"}, KernelPaths: models.StringSlice{"k"},
		InitrdPaths: models.StringSlice{"i"}, SquashfsPaths: models.StringSlice{"s"}, DefaultBootParams: "a", BootParamsWithSquashfs: "b", AutoInstallType: "preseed", BootMethod: "kernel", Version: "2", Custom: true}))
	must(t, store.CreatePackageMirror(&models.PackageMirror{Name: "debian", Enabled: true, Location: "default", Schedule: "0 3 * * *", Parallel: 3, BandwidthMbps: 10, KeepSnapshots: 2, MinFreeGB: 5,
		PackageMirrorConfig: models.PackageMirrorConfig{Format: "apt", Upstreams: models.StringSlice{"https://deb.example.com/debian"}, Repositories: models.StringSlice{"trixie"},
			Components: models.StringSlice{"main"}, Architectures: models.StringSlice{"amd64"}}},
		[]*models.PackageChannel{{Name: "stable", Follow: false}, {Name: "testing", Follow: true}}))
	settings, err := store.GetHousekeepingSettings()
	must(t, err)
	settings.BootLogDays, settings.InventoryHistoryDays, settings.DiscoveredClientDays, settings.AuditLogDays, settings.CatalogueCheckOff = 1, 2, 3, 4, true
	must(t, store.UpdateHousekeepingSettings(settings))
	must(t, store.UpdateWebhookConfig(&models.WebhookConfig{URL: "https://example.com/hook-secret", Enabled: true}))
}

func marshal(t *testing.T, document *Document) string {
	t.Helper()
	data, err := document.Marshal()
	must(t, err)
	return string(data)
}

func parse(t *testing.T, text string) *Document {
	t.Helper()
	document, err := Parse([]byte(text))
	if err != nil {
		t.Fatalf("Parse: %v\n%s", err, text)
	}
	return document
}

func codes(result *Result) map[string]int {
	found := map[string]int{}
	for _, note := range result.Notes {
		found[note.Code]++
	}
	return found
}

func TestRoundTripIntoAnEmptyServer(t *testing.T) {
	from, to := newSite(t), newSite(t)
	fill(t, from)
	text := marshal(t, from.export(t, true))
	result := to.apply(t, parse(t, text), nil)
	if !result.Applied || result.Count(ActionAdd) == 0 || result.Count(ActionDelete) != 0 {
		t.Errorf("unexpected result: %+v", result)
	}
	got := to.export(t, true)
	want := parse(t, text)
	want.SecretsOmitted, got.SecretsOmitted = nil, nil
	if a, b := marshal(t, want), marshal(t, got); a != b {
		t.Errorf("the imported configuration differs\nwant:\n%s\ngot:\n%s", a, b)
	}
	for _, code := range []string{NoteAccountPassword, NoteBMCPassword, NoteCHAPPassword, NoteReverseCHAP, NoteBootPassword, NoteWebhook, NoteImageDownload, NoteMirrorSync} {
		if codes(result)[code] == 0 {
			t.Errorf("no %s note in %+v", code, result.Notes)
		}
	}
	again := to.apply(t, parse(t, text), nil)
	if len(again.Changes) != 0 {
		t.Errorf("importing the same file twice changed %+v", again.Changes)
	}

	profile := profileNamed(t, to.store, "Web server")
	if !profile.Setup.Accounts[0].PasswordMissing {
		t.Error("the account is not marked as missing its password")
	}
	theme, err := to.store.GetMenuTheme()
	must(t, err)
	if !theme.BootPasswordRequired || theme.BootPasswordHash != "" || theme.BootPasswordRevision == "" {
		t.Errorf("the boot menu must stay locked until a password is set: %+v", theme)
	}
}

func profileNamed(t *testing.T, store storage.Storage, name string) *models.DeploymentProfile {
	t.Helper()
	profiles, err := store.ListDeploymentProfiles()
	must(t, err)
	for _, p := range profiles {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("no profile called %s", name)
	return nil
}

func TestEverySettingIsCoveredByTheRoundTrip(t *testing.T) {
	s := newSite(t)
	fill(t, s)
	document := s.export(t, true)
	skipped := map[string]bool{"Mirror.Preset": true, "Mirror.Location": true, "Image.AutoInstallEnabled": true, "Setup.Edition": true, "DeploymentProfile.DiskImage": true,
		"DistroProfile.PackageMirrors": true, "Account.SSHKeys": true, "ImageGroup.Order": true, "Tool.Enabled": true}
	set := map[string]bool{}
	all := map[string]bool{}
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Pointer:
			if !v.IsNil() {
				walk(v.Elem())
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				walk(v.Index(i))
			}
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				name := v.Type().Name() + "." + v.Type().Field(i).Name
				all[name] = true
				if !v.Field(i).IsZero() {
					set[name] = true
				}
				walk(v.Field(i))
			}
		}
	}
	walk(reflect.ValueOf(document))
	for name := range all {
		if !set[name] && !skipped[name] && !strings.HasPrefix(name, "Source.") {
			t.Errorf("the test data never sets %s", name)
		}
	}
}

func TestExportLeavesSecretsOut(t *testing.T) {
	s := newSite(t)
	fill(t, s)
	text := marshal(t, s.export(t, false))
	for _, secret := range secretValues {
		if strings.Contains(text, secret) {
			t.Errorf("the export contains %q", secret)
		}
	}
	if strings.Contains(text, "aa:bb:cc:dd:ee:99") {
		t.Error("the export contains a discovered client")
	}
	for _, path := range []string{"clients/" + testMAC + "/bmc_password", "images/debian-13.iso/auto_install_script", "menu/boot_password", "webhook", "deployment_profiles/Web server/accounts/ops/password"} {
		if !strings.Contains(text, path) {
			t.Errorf("secrets_omitted does not list %s", path)
		}
	}
	if text != marshal(t, s.export(t, false)) {
		t.Error("two exports of the same configuration differ")
	}
}

func TestImportKeepsSecretsOnTheSameServer(t *testing.T) {
	s := newSite(t)
	fill(t, s)
	document := s.export(t, false)
	document.Clients[0].Name = "lab-renamed"
	document.Menu.Title = "New title"
	result := s.apply(t, document, nil)
	if result.Count(ActionChange) != 2 || len(result.Changes) != 2 {
		t.Fatalf("changes = %+v, want the client and the menu", result.Changes)
	}
	if got := result.Changes[0].Fields; len(got) != 1 || got[0] != (FieldChange{Field: "name", From: "lab-01", To: "lab-renamed"}) {
		t.Errorf("client fields = %+v", got)
	}
	for code := range codes(result) {
		if code != NoteImageDownload {
			t.Errorf("unexpected note %s: %+v", code, result.Notes)
		}
	}
	client, err := s.store.GetClient(testMAC)
	must(t, err)
	group, err := s.store.GetClientGroupByName("Lab")
	must(t, err)
	target, err := s.store.ListSANTargets()
	must(t, err)
	theme, err := s.store.GetMenuTheme()
	must(t, err)
	image, err := s.store.GetImage("debian-13.iso")
	must(t, err)
	account := profileNamed(t, s.store, "Web server").Setup.Accounts[0]
	if client.IPMIPassword != "bmc-secret" || group.IPMIPassword != "group-bmc-secret" || target[0].CHAPPassword != "chap-secret" || target[0].ReverseCHAPPassword != "reverse-secret" ||
		theme.BootPasswordHash != "menu-hash-secret" || image.BootPasswordHash != "image-hash-secret" || image.AutoInstallScript != "embedded-secret" || account.PasswordHash != accountHash || account.PasswordMissing {
		t.Error("a saved secret was lost")
	}
}

func TestPreviewChangesNothing(t *testing.T) {
	from, to := newSite(t), newSite(t)
	fill(t, from)
	document := from.export(t, true)
	before := marshal(t, to.export(t, true))
	preview, err := Import(to.store, document, to.options())
	must(t, err)
	if preview.Applied || len(preview.Changes) == 0 {
		t.Errorf("preview = %+v", preview)
	}
	if after := marshal(t, to.export(t, true)); after != before {
		t.Errorf("the preview changed the configuration:\n%s", after)
	}
	applied := to.apply(t, document, func(o *ImportOptions) { o.Revision = preview.Revision })
	if !reflect.DeepEqual(applied.Changes, preview.Changes) {
		t.Errorf("applied %+v, but the preview showed %+v", applied.Changes, preview.Changes)
	}
	options := to.options()
	options.Apply, options.Revision = true, preview.Revision
	if _, err := Import(to.store, document, options); !errors.Is(err, ErrChanged) {
		t.Errorf("import after a change = %v, want %v", err, ErrChanged)
	}
}

func TestPrune(t *testing.T) {
	s := newSite(t)
	fill(t, s)
	must(t, s.store.SaveBootTool(&models.BootTool{Name: "builtin", DisplayName: "Built in", DownloadURL: "https://example.com"}))
	empty := parse(t, "version: 1\nclients: []\nclient_groups: []\ndeployment_profiles: []\nenrolment_rules: []\nschedules: []\nimages: []\nimage_groups: []\nsan_targets: []\ntools: []\ndistro_profiles: []\nmirrors: []\nauto_install_files: []\n")
	must(t, os.WriteFile(filepath.Join(s.isoDir, "debian-13.iso"), nil, 0o644))

	kept := s.apply(t, empty, nil)
	if len(kept.Changes) != 0 || len(kept.Extra) != 14 || len(kept.Kept) != 2 {
		t.Fatalf("without prune: %d changes, extra %+v, kept %+v", len(kept.Changes), kept.Extra, kept.Kept)
	}
	pruned := s.apply(t, empty, func(o *ImportOptions) { o.Prune = true })
	if pruned.Count(ActionDelete) != len(pruned.Extra) {
		t.Errorf("deleted %d of %d items: %+v", pruned.Count(ActionDelete), len(pruned.Extra), pruned.Changes)
	}
	after := s.export(t, true)
	if len(after.Clients)+len(after.ClientGroups)+len(after.DeploymentProfiles)+len(after.EnrolmentRules)+len(after.Schedules)+len(after.ImageGroups)+len(after.SANTargets)+len(after.DistroProfiles)+len(after.AutoInstallFiles) != 0 {
		t.Errorf("items are left:\n%s", marshal(t, after))
	}
	if len(after.Images) != 1 || len(after.Mirrors) != 1 || len(after.Tools) != 1 {
		t.Errorf("an image on disk, a mirror and a built-in tool must stay:\n%s", marshal(t, after))
	}
	if _, err := s.store.GetClient("aa:bb:cc:dd:ee:99"); err != nil {
		t.Errorf("the discovered client was deleted: %v", err)
	}
}

func TestPruneKeepsClusterNodes(t *testing.T) {
	s := newSite(t)
	cluster := &models.Cluster{Name: "prod"}
	must(t, s.store.CreateCluster(cluster))
	must(t, s.store.CreateClient(&models.Client{MACAddress: testMAC, Name: "node-1", Enabled: true, Static: true, ClusterID: &cluster.ID}))
	result := s.apply(t, parse(t, "version: 1\nclients: []\n"), func(o *ImportOptions) { o.Prune = true })
	if len(result.Changes) != 0 || len(result.Kept) != 1 || result.Kept[0].Name != "node-1" {
		t.Errorf("result = %+v", result)
	}
	if _, err := s.store.GetClient(testMAC); err != nil {
		t.Errorf("the cluster node was deleted: %v", err)
	}
}

func TestAbsentSectionsAreLeftAlone(t *testing.T) {
	s := newSite(t)
	fill(t, s)
	result := s.apply(t, parse(t, "version: 1\n"), func(o *ImportOptions) { o.Prune = true })
	if len(result.Changes)+len(result.Extra)+len(result.Kept) != 0 {
		t.Errorf("an empty file did something: %+v", result)
	}
}

func TestInvalidFilesChangeNothing(t *testing.T) {
	for name, test := range map[string]struct{ text, want string }{
		"no version":        {"clients: []\n", "no version"},
		"newer version":     {"version: 2\n", "newer Bootimus"},
		"not YAML":          {"version: 1\nclients: [\n", "line"},
		"unknown setting":   {"version: 1\nclients:\n  - mac: " + testMAC + "\n    nmae: x\n", `line 4: unknown setting "nmae"`},
		"wrong type":        {"version: 1\nclients: 4\n", "line 2"},
		"two documents":     {"version: 1\n---\nversion: 1\n", "more than one"},
		"bad MAC":           {"version: 1\nclients:\n  - mac: nonsense\n", "not a MAC address"},
		"unknown group":     {"version: 1\nclients:\n  - mac: " + testMAC + "\n    group: Nope\n", `no client group called "Nope"`},
		"listed twice":      {"version: 1\nclient_groups:\n  - name: A\n  - name: A\n", "listed twice"},
		"bad schedule":      {"version: 1\nclient_groups:\n  - name: A\nschedules:\n  - {name: S, group: A, action: wake, cron: never}\n", "not a cron schedule"},
		"path outside":      {"version: 1\nauto_install_files:\n  - {path: ../../etc/passwd, content: x}\n", "auto_install_files"},
		"hidden path":       {"version: 1\nauto_install_files:\n  - {path: .settings/x, content: x}\n", "auto_install_files"},
		"image outside":     {"version: 1\nimages:\n  - {filename: ../x.iso, name: x}\n", "relative path"},
		"missing parent":    {"version: 1\nimage_groups:\n  - path: A/B\n", "not in the file"},
		"unlisted password": {"version: 1\ndeployment_profiles:\n  - name: P\n    setup: {system: linux, language: en_GB, keyboard: gb, timezone: Europe/London, accounts: [{username: ops, admin: true}]}\n", "deployment_profiles/P"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t)
			before := marshal(t, s.export(t, true))
			document, err := Parse([]byte(test.text))
			if err == nil {
				options := s.options()
				options.Apply = true
				_, err = Import(s.store, document, options)
			}
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("error = %v, want it to mention %q", err, test.want)
			}
			if after := marshal(t, s.export(t, true)); after != before {
				t.Errorf("a refused import changed the configuration:\n%s", after)
			}
		})
	}
}

func TestAllProblemsAreReportedTogether(t *testing.T) {
	s := newSite(t)
	_, err := Import(s.store, parse(t, "version: 1\nclients:\n  - mac: bad\n  - mac: "+testMAC+"\n    group: Nope\n    profile: Gone\n"), s.options())
	var invalid *InvalidError
	if !errors.As(err, &invalid) || len(invalid.Problems) != 3 {
		t.Errorf("error = %v, want three problems", err)
	}
}

func TestToolsAndDiskImagesThatAreNotOnTheServer(t *testing.T) {
	s := newSite(t)
	must(t, s.store.SaveBootTool(&models.BootTool{Name: "here", DisplayName: "Here", DownloadURL: "https://example.com", Downloaded: true}))
	must(t, s.store.SaveBootTool(&models.BootTool{Name: "waiting", DisplayName: "Waiting", DownloadURL: "https://example.com"}))
	result := s.apply(t, parse(t, "version: 1\ntools:\n  - {name: here, enabled: true}\n  - {name: waiting, enabled: true}\n  - {name: other, enabled: true}\n"+
		"deployment_profiles:\n  - {name: P, disk_image: golden, first_boot_action: deploy}\n"), nil)
	if got := codes(result); got[NoteToolMissing] != 1 || got[NoteToolUnknown] != 1 || got[NoteDiskImage] != 1 || len(result.Notes) != 3 {
		t.Errorf("notes = %+v", result.Notes)
	}
	for _, tool := range s.export(t, false).Tools {
		if tool.Enabled != (tool.Name == "here") {
			t.Errorf("tool %s enabled = %v", tool.Name, tool.Enabled)
		}
	}
	if profile := profileNamed(t, s.store, "P"); profile.DiskImageID != nil || profile.FirstBootAction != models.FirstBootActionNone {
		t.Errorf("profile = %+v", profile)
	}
}

func TestDiscoveredClientBecomesStatic(t *testing.T) {
	s := newSite(t)
	must(t, s.store.CreateClient(&models.Client{MACAddress: testMAC, Enabled: true, BootCount: 7}))
	s.apply(t, parse(t, "version: 1\nclients:\n  - mac: AA-BB-CC-DD-EE-01\n    name: desk\n"), nil)
	client, err := s.store.GetClient(testMAC)
	must(t, err)
	if !client.Static || client.Name != "desk" || !client.Enabled || !client.ShowPublicImages || client.BootCount != 7 {
		t.Errorf("client = %+v", client)
	}
}

func FuzzTextSurvives(f *testing.F) {
	for _, text := range []string{"\techo", "a\n\tb\n", "a\r\nb", " lead", "trail ", "yes", "1e3", "#x", "a: b", "\n\n", "\u0085", "\u2028x", "---\n", "null", "~"} {
		f.Add(text)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if strings.ToValidUTF8(text, "") != text || strings.ContainsRune(text, '\uFEFF') {
			t.Skip()
		}
		document := &Document{Version: Version, AutoInstallFiles: []AutoInstallFile{{Path: "a/b", Content: text}}}
		data, err := document.Marshal()
		must(t, err)
		back, err := Parse(data)
		if err != nil {
			t.Fatalf("Parse: %v\n%s", err, data)
		}
		if got := back.AutoInstallFiles[0].Content; got != text {
			t.Errorf("got %q, want %q\n%s", got, text, data)
		}
	})
}

func uintText(id uint) string { return strconv.FormatUint(uint64(id), 10) }
