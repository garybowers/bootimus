package cmd

import (
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
)

func setDirConfig(t *testing.T, data, iso, bootloaders string) {
	t.Helper()
	previous := map[string]string{}
	for _, key := range []string{"data_dir", "iso_dir", "bootloaders_dir"} {
		previous[key] = viper.GetString(key)
	}
	t.Cleanup(func() {
		for key, value := range previous {
			viper.Set(key, value)
		}
	})
	viper.Set("data_dir", data)
	viper.Set("iso_dir", iso)
	viper.Set("bootloaders_dir", bootloaders)
}

func TestDirectoriesDefaultToDataDirSubfolders(t *testing.T) {
	setDirConfig(t, "/srv/bootimus", "", "")
	if got := resolveISODir(); got != "/srv/bootimus/isos" {
		t.Errorf("iso dir = %q", got)
	}
	if got := resolveBootloadersDir(); got != filepath.Join("/srv/bootimus", "bootloaders") {
		t.Errorf("bootloaders dir = %q", got)
	}
}

func TestDirectoriesCanBeSetSeparately(t *testing.T) {
	setDirConfig(t, "/srv/bootimus", "/mnt/images", "/srv/loaders")
	if got := resolveISODir(); got != "/mnt/images" {
		t.Errorf("iso dir = %q", got)
	}
	if got := resolveBootloadersDir(); got != "/srv/loaders" {
		t.Errorf("bootloaders dir = %q", got)
	}
}

func TestValidateDirLayout(t *testing.T) {
	cases := []struct {
		name                   string
		data, iso, bootloaders string
		valid                  bool
	}{
		{"defaults", "/data", "/data/isos", "/data/bootloaders", true},
		{"relative defaults", "./data", "./data/isos", "data/bootloaders", true},
		{"separate volumes", "/data", "/mnt/images", "/srv/loaders", true},
		{"renamed inside data", "/data", "/data/images", "/data/loaders", true},
		{"sibling with a shared prefix", "/data", "/data/isos", "/data/isos-loaders", true},
		{"iso dir is the data dir", "/data", "/data", "/data/bootloaders", false},
		{"iso dir contains the data dir", "/srv/bootimus/data", "/srv/bootimus", "/loaders", false},
		{"bootloaders dir is the data dir", "/data", "/data/isos", "/data/", false},
		{"both the same", "/data", "/mnt/shared", "/mnt/shared", false},
		{"bootloaders inside iso dir", "/data", "/data/isos", "/data/isos/bootloaders", false},
		{"iso dir inside bootloaders", "/data", "/data/bootloaders/isos", "/data/bootloaders", false},
	}
	for _, c := range cases {
		err := validateDirLayout(c.data, c.iso, c.bootloaders)
		if c.valid && err != nil {
			t.Errorf("%s: unexpected error: %v", c.name, err)
		}
		if !c.valid && err == nil {
			t.Errorf("%s: expected the layout to be rejected", c.name)
		}
	}
}

func TestValidateMirrorsDir(t *testing.T) {
	previous := viper.GetString("mirrors_dir")
	t.Cleanup(func() { viper.Set("mirrors_dir", previous) })
	setDirConfig(t, "/srv/bootimus", "", "")
	for mirrors, valid := range map[string]bool{
		"":                                true,
		"/mnt/mirrors":                    true,
		"/srv/bootimus/packages":          true,
		"/srv/bootimus":                   false,
		"/srv":                            false,
		"/srv/bootimus/isos":              false,
		"/srv/bootimus/isos/mirrors":      false,
		"/srv/bootimus/bootloaders/../..": false,
	} {
		viper.Set("mirrors_dir", mirrors)
		if err := validateMirrorsDir(dataDir(), resolveISODir(), resolveBootloadersDir(), resolveMirrorsDir()); (err == nil) != valid {
			t.Errorf("mirrors_dir %q: error %v, want valid %v", mirrors, err, valid)
		}
	}
}
