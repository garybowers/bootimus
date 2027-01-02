package server

import (
	"strings"
	"testing"

	"bootimus/internal/models"
)

func TestBootMenuLeavesOutImagesWithoutTheirISO(t *testing.T) {
	server, _, _ := newBootAuthServer(t, false)
	images := []models.Image{
		{ID: 901, Name: "Waiting ISO", Filename: "waiting.iso", Enabled: true, Public: true, BootMethod: "sanboot", Pending: &models.PendingImage{Missing: true}},
		{ID: 902, Name: "Not extracted", Filename: "raw.iso", Enabled: true, Public: true, BootMethod: "kernel", Pending: &models.PendingImage{Extract: true}},
		{ID: 903, Name: "Extracted only", Filename: "extracted.iso", Enabled: true, Public: true, BootMethod: "kernel", Extracted: true, Pending: &models.PendingImage{Missing: true}},
		{ID: 904, Name: "Unchecked", Filename: "unchecked.iso", Enabled: true, Public: true, BootMethod: "sanboot", Pending: &models.PendingImage{SHA256: "ab"}},
	}
	menu := server.generateIPXEMenuWithAccess(images, "aa:bb:cc:dd:ee:ff", 901, 0, bootMenuAccess{global: true})
	for name, shown := range map[string]bool{"Waiting ISO": false, "Not extracted": false, "Extracted only": true, "Unchecked": true} {
		if strings.Contains(menu, name) != shown {
			t.Errorf("%s in the menu = %v, want %v", name, !shown, shown)
		}
	}
	if strings.Contains(menu, "iso901") || len(images) != 4 || images[0].Name != "Waiting ISO" {
		t.Errorf("the next boot still points at the missing ISO, or the caller's list changed:\n%s", menu)
	}
}
