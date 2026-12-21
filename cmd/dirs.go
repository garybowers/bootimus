package cmd

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/viper"
)

func dataDir() string {
	d := viper.GetString("data_dir")
	if d == "" {
		d = "./data"
	}
	return d
}

func resolveISODir() string {
	if d := viper.GetString("iso_dir"); d != "" {
		return d
	}
	return dataDir() + "/isos"
}

func resolveBootloadersDir() string {
	if d := viper.GetString("bootloaders_dir"); d != "" {
		return d
	}
	return filepath.Join(dataDir(), "bootloaders")
}

func absClean(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return filepath.Clean(path)
}

func dirContains(parent, child string) bool {
	rel, err := filepath.Rel(absClean(parent), absClean(child))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func validateDirLayout(data, iso, bootloaders string) error {
	if dirContains(iso, data) {
		return fmt.Errorf("iso_dir %q must not be the data directory or contain it (data_dir is %q)", iso, data)
	}
	if dirContains(bootloaders, data) {
		return fmt.Errorf("bootloaders_dir %q must not be the data directory or contain it (data_dir is %q)", bootloaders, data)
	}
	if dirContains(iso, bootloaders) || dirContains(bootloaders, iso) {
		return fmt.Errorf("iso_dir %q and bootloaders_dir %q must not be the same directory or sit inside one another", iso, bootloaders)
	}
	return nil
}
