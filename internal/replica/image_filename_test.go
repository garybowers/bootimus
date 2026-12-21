package replica

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bootimus/internal/models"
)

func TestSyncSkipsImagesWithFilenamesOutsideTheISODirectory(t *testing.T) {
	e := newEnv(t, true)
	e.primary.mu.Lock()
	e.primary.data["/api/images"] = []models.Image{
		{ID: 11, Name: "Debian 12", Filename: "debian-12.iso", Size: 42, Enabled: true, Public: true, BootMethod: "sanboot"},
		{ID: 13, Name: "Grouped", Filename: "linux/servers/rocky-9.iso", Size: 42, Enabled: true, Public: true, BootMethod: "sanboot"},
		{ID: 14, Name: "Climbing", Filename: "../climbing.iso", Size: 42, Enabled: true, Public: true, BootMethod: "kernel"},
		{ID: 15, Name: "Absolute", Filename: filepath.Join(e.dataDir, "absolute.iso"), Size: 42, Enabled: true, Public: true, BootMethod: "sanboot"},
		{ID: 16, Name: "Nested climb", Filename: "linux/../../nested.iso", Size: 42, Enabled: true, Public: true, BootMethod: "sanboot"},
	}
	e.primary.mu.Unlock()

	status := e.syncer.RunNow(context.Background())

	for _, filename := range []string{"debian-12.iso", "linux/servers/rocky-9.iso"} {
		if _, err := e.store.GetImage(filename); err != nil {
			t.Errorf("image %q was not mirrored: %v", filename, err)
		}
		if _, err := os.Stat(filepath.Join(e.dataDir, "isos", filepath.FromSlash(filename))); err != nil {
			t.Errorf("image file %q was not downloaded: %v", filename, err)
		}
	}
	for _, filename := range []string{"../climbing.iso", filepath.Join(e.dataDir, "absolute.iso"), "linux/../../nested.iso"} {
		if _, err := e.store.GetImage(filename); err == nil {
			t.Errorf("image %q was stored", filename)
		}
	}
	for _, name := range []string{"climbing.iso", "absolute.iso", "nested.iso"} {
		if _, err := os.Stat(filepath.Join(e.dataDir, name)); err == nil {
			t.Errorf("%s was written outside the ISO directory", name)
		}
	}
	for _, filename := range e.extract {
		if strings.Contains(filename, "..") {
			t.Errorf("extraction was requested for %q", filename)
		}
	}
	if note := kind(status, "images").Note; !strings.Contains(note, "unsafe path") {
		t.Errorf("images note = %q, want the skipped filenames reported", note)
	}
}

func TestSyncRemovesStoredImagesWithUnsafeFilenamesWithoutTouchingFiles(t *testing.T) {
	e := newEnv(t, true)
	outside := filepath.Join(e.dataDir, "keep.iso")
	outsideDir := filepath.Join(e.dataDir, "keep")
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := e.store.CreateImage(&models.Image{Name: "Old", Filename: "../keep.iso"}); err != nil {
		t.Fatal(err)
	}

	e.syncer.RunNow(context.Background())

	if _, err := e.store.GetImage("../keep.iso"); err == nil {
		t.Error("the stored image with an unsafe filename survived the sync")
	}
	for _, path := range []string{outside, outsideDir} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s outside the ISO directory was removed", path)
		}
	}
}
