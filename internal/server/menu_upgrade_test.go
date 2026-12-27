package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bootimus/internal/models"
	"bootimus/internal/storage"
	"bootimus/internal/storage/storagetest"
	"bootimus/internal/tools"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const upgradeGolden = "testdata/menu-before-submenus.ipxe"

func fillUpgradeStore(test *testing.T, store storage.Storage) {
	test.Helper()
	must := func(err error) {
		test.Helper()
		if err != nil {
			test.Fatal(err)
		}
	}
	linux := &models.ImageGroup{Name: "Linux", Order: 2, Enabled: true}
	must(store.CreateImageGroup(linux))
	windows := &models.ImageGroup{Name: "Windows", Description: "Desktops", Order: 1, Enabled: true}
	must(store.CreateImageGroup(windows))
	servers := &models.ImageGroup{Name: "Servers", ParentID: &linux.ID, Enabled: true}
	must(store.CreateImageGroup(servers))
	must(store.CreateImageGroup(&models.ImageGroup{Name: "Empty", Enabled: true}))
	retired := &models.ImageGroup{Name: "Retired", Enabled: false}
	must(store.CreateImageGroup(retired))
	for _, image := range []*models.Image{
		{Name: "zeta", Filename: "zeta.iso", Size: 1536, Enabled: true, Public: true, BootMethod: "sanboot"},
		{Name: "Alpha", Filename: "alpha.iso", Size: 5 << 30, Enabled: true, Public: true, Extracted: true, BootMethod: "kernel", Order: 9},
		{Name: "Debian", Filename: "linux/debian.iso", Size: 700 << 20, Enabled: true, Public: true, BootMethod: "sanboot", GroupID: &linux.ID},
		{Name: "Rocky", Filename: "linux/servers/rocky.iso", Size: 1 << 30, Enabled: true, Public: true, BootMethod: "nbd", GroupID: &servers.ID},
		{Name: "Windows 11", Filename: "win11.iso", Size: 6 << 30, Enabled: true, Public: true, BootMethod: "sanboot", GroupID: &windows.ID, BootPasswordRequired: true, BootPasswordHash: "verifier"},
		{Name: "Old", Filename: "old.iso", Size: 1, Enabled: true, Public: true, BootMethod: "sanboot", GroupID: &retired.ID},
		{Name: "Off", Filename: "off.iso", Size: 1, Enabled: false, Public: true, BootMethod: "sanboot"},
		{Name: "Private", Filename: "private.iso", Size: 1, Enabled: true, Public: false, BootMethod: "sanboot", GroupID: &linux.ID},
	} {
		enabled := image.Enabled
		must(store.CreateImage(image))
		image.Enabled = enabled
		must(store.UpdateImage(image.Filename, image))
	}
	target := &models.SANTarget{Name: "lun0", URI: "iscsi:192.0.2.9::::iqn.2026-01.lan:disk0"}
	must(store.CreateSANTarget(target))
	must(store.CreateClient(&models.Client{MACAddress: "02:00:00:00:00:01", Enabled: true, ShowPublicImages: true}))
	must(store.CreateClient(&models.Client{MACAddress: "02:00:00:00:00:02", Enabled: true, ShowPublicImages: true, SANTargetID: &target.ID, BootFromSAN: true}))
	must(store.SaveBootTool(&models.BootTool{Name: "house-tool", DisplayName: "House tool", Custom: true, Enabled: true, Downloaded: true, KernelPath: "tool.efi", BootMethod: "chain"}))
	theme, err := store.GetMenuTheme()
	must(err)
	theme.Title, theme.MenuTimeout = "Head office", 25
	must(store.UpdateMenuTheme(theme))
}

func upgradeScripts(test *testing.T, store storage.Storage) string {
	test.Helper()
	server := &Server{config: &Config{Storage: store, DataDir: test.TempDir(), ServerAddr: "192.0.2.10", HTTPPort: 8080}, toolsManager: tools.NewManager(store, test.TempDir())}
	var scripts strings.Builder
	for _, mac := range []string{"02:00:00:00:00:01", "02:00:00:00:00:02"} {
		images, err := server.bootImagesForClient(mac)
		if err != nil {
			test.Fatal(err)
		}
		for _, session := range []string{"", "session"} {
			scripts.WriteString("### " + mac + " " + session + "\n" + server.generateIPXEMenuWithAccess(images, mac, 0, 0, bootMenuAccess{global: true, session: session}))
		}
	}
	return scripts.String()
}

func requireUpgradeGolden(test *testing.T, script string) {
	test.Helper()
	golden, err := os.ReadFile(upgradeGolden)
	if err != nil {
		test.Fatal(err)
	}
	if script != string(golden) {
		test.Fatalf("the menu of an installation without a layout changed:\n%s", script)
	}
}

func TestMenuIsUnchangedUntilItIsArranged(test *testing.T) {
	store := storagetest.New(test)
	fillUpgradeStore(test, store)
	requireUpgradeGolden(test, upgradeScripts(test, store))
}

func TestMenuIsUnchangedAfterDatabaseUpgrade(test *testing.T) {
	directory := test.TempDir()
	store, err := storage.NewSQLiteStore(directory)
	if err != nil {
		test.Fatal(err)
	}
	if err := store.AutoMigrate(); err != nil {
		test.Fatal(err)
	}
	fillUpgradeStore(test, store)
	store.Close()

	matches, _ := filepath.Glob(filepath.Join(directory, "*.db"))
	if len(matches) != 1 {
		test.Fatalf("database files: %v", matches)
	}
	raw, err := gorm.Open(sqlite.Open(matches[0]), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		test.Fatal(err)
	}
	for _, statement := range []string{
		"DROP INDEX IF EXISTS idx_image_groups_folder_path",
		"ALTER TABLE image_groups DROP COLUMN folder_path",
		"ALTER TABLE image_groups DROP COLUMN menu_entries",
		"ALTER TABLE menu_themes DROP COLUMN menu_entries",
		"ALTER TABLE images DROP COLUMN menu_placed",
	} {
		if err := raw.Exec(statement).Error; err != nil {
			test.Fatalf("%s: %v", statement, err)
		}
	}
	connection, _ := raw.DB()
	connection.Close()

	upgraded, err := storage.NewSQLiteStore(directory)
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(func() { upgraded.Close() })
	if err := upgraded.AutoMigrate(); err != nil {
		test.Fatal(err)
	}
	requireUpgradeGolden(test, upgradeScripts(test, upgraded))
}
