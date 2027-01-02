package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bootimus/internal/models"
	"bootimus/internal/storage"
	"bootimus/internal/storage/storagetest"

	"github.com/spf13/viper"
)

func useDataDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	previous := viper.Get("data_dir")
	viper.Set("data_dir", dir)
	t.Cleanup(func() { viper.Set("data_dir", previous) })
	return dir
}

func TestConfigExportReplacesTheFile(t *testing.T) {
	useDataDir(t)
	store := storagetest.New(t)
	if err := store.CreateClientGroup(&models.ClientGroup{Name: "Lab", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "site.yaml")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := exportConfig(&out, store, path, false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "name: Lab") || !strings.Contains(out.String(), path) {
		t.Errorf("file = %s, %v; output = %s", data, err, out.String())
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want the stricter mode of the old file", info.Mode())
	}
	if err := exportConfig(&out, store, dir, false); err == nil {
		t.Error("a directory was accepted as the file to save")
	}
	if err := exportConfig(&out, store, filepath.Join(dir, "missing", "x.yaml"), false); err == nil {
		t.Error("a missing directory was accepted")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("temporary files were left behind: %v", entries)
	}
}

func TestConfigImportAsksFirst(t *testing.T) {
	useDataDir(t)
	store := storagetest.New(t)
	path := filepath.Join(t.TempDir(), "site.yaml")
	if err := os.WriteFile(path, []byte("version: 1\nclient_groups:\n  - name: Lab\n    bmc: {username: root}\nsecrets_omitted: [client_groups/Lab/bmc_password]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(flags *configImportFlags) (string, error) {
		cmd := newConfigImportCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		err := importConfig(cmd, store, path, flags)
		return out.String(), err
	}
	out, err := run(&configImportFlags{dryRun: true})
	if err != nil || !strings.Contains(out, "1 to add") || !strings.Contains(out, "Nothing was changed") {
		t.Errorf("dry run = %q, %v", out, err)
	}
	if _, err := run(&configImportFlags{}); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("without a terminal = %v", err)
	}
	if _, err := store.GetClientGroupByName("Lab"); err == nil {
		t.Error("the group was added without confirmation")
	}
	out, err = run(&configImportFlags{yes: true})
	if err != nil || !strings.Contains(out, "was imported") || !strings.Contains(out, "Lab: enter the remote management password") {
		t.Errorf("import = %q, %v", out, err)
	}
	if out, err = run(&configImportFlags{}); err != nil || !strings.Contains(out, "already matches") {
		t.Errorf("second import = %q, %v", out, err)
	}
	if err := os.WriteFile(path, []byte("version: 1\nclients:\n  - mac: nonsense\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(&configImportFlags{yes: true}); err == nil || !strings.Contains(err.Error(), "clients/nonsense") {
		t.Errorf("a wrong file = %v", err)
	}
}

func TestConfigNeverCreatesOrUpgradesADatabase(t *testing.T) {
	if storagetest.UsingPostgres() {
		t.Skip("SQLite only")
	}
	dir := useDataDir(t)
	if _, err := openStoreUnchanged(); err == nil {
		t.Error("a missing database was accepted")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("files were created: %v", entries)
	}
	old, err := storage.NewSQLiteStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	old.Close()
	if err := os.WriteFile(filepath.Join(dir, "bootimus.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openStoreUnchanged(); !errors.Is(err, storage.ErrSchemaOutdated) {
		t.Errorf("an outdated database = %v, want %v", err, storage.ErrSchemaOutdated)
	}
}

func TestConfigImportCanRequestTheISOs(t *testing.T) {
	useDataDir(t)
	store := storagetest.New(t)
	path := filepath.Join(t.TempDir(), "site.yaml")
	if err := os.WriteFile(path, []byte("version: 1\nimages:\n  - {filename: a.iso, name: A, source_url: \"https://example.org/a.iso\"}\n  - {filename: b.iso, name: B}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(flags *configImportFlags) string {
		cmd := newConfigImportCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		if err := importConfig(cmd, store, path, flags); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	out := run(&configImportFlags{yes: true})
	if strings.Contains(out, "background") || !strings.Contains(out, "download it from https://example.org/a.iso") {
		t.Errorf("import = %q", out)
	}
	if out = run(&configImportFlags{yes: true, downloadISOs: true}); !strings.Contains(out, "ISOs to prepare: 1") {
		t.Errorf("requesting the ISOs later = %q", out)
	}
	for filename, requested := range map[string]bool{"a.iso": true, "b.iso": false} {
		image, err := store.GetImage(filename)
		if err != nil || image.Pending == nil || image.Pending.Requested != requested {
			t.Errorf("%s = %+v, %v", filename, image, err)
		}
	}
}
