package replica

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"bootimus/internal/models"
)

func TestSyncCopiesMenuLayout(t *testing.T) {
	e := newEnv(t, false)
	for _, name := range []string{"local-only-1", "local-only-2"} {
		if err := e.store.CreateImageGroup(&models.ImageGroup{Name: name, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	parent := uint(7)
	e.primary.data["/api/groups"] = []models.ImageGroup{
		{ID: 7, Name: "linux", Enabled: true, FolderPath: "linux", MenuEntries: models.StringSlice{"shell", "group:8", "back"}},
		{ID: 8, Name: "servers", ParentID: &parent, Enabled: true},
	}
	e.primary.data["/api/theme"] = models.MenuTheme{Title: "HQ menu", MenuEntries: models.StringSlice{"local", "group:7", "group:99", "image:debian-12.iso"}}
	images := e.primary.data["/api/images"].([]models.Image)
	images[0].MenuPlaced = true
	e.primary.data["/api/sync/manifest"] = map[string]interface{}{"kinds": map[string]interface{}{
		"image_groups":  map[string]interface{}{"count": 2, "updated_at": "2026-12-01T00:00:00Z"},
		"san_targets":   map[string]interface{}{"count": 1, "updated_at": "2026-12-01T00:00:00Z"},
		"client_groups": map[string]interface{}{"count": 1, "updated_at": "2026-12-01T00:00:00Z"},
	}}
	for round := 1; round <= 2; round++ {
		status := e.syncer.RunNow(context.Background())
		if status.LastError != "" {
			t.Fatal(status.LastError)
		}
		if skipped := kind(status, "image_groups").Skipped; skipped != (round == 2) {
			t.Fatalf("round %d: image groups skipped is %t", round, skipped)
		}
		groups, _ := e.store.ListImageGroups()
		ids := map[string]*models.ImageGroup{}
		for _, group := range groups {
			ids[group.Name] = group
		}
		linux, servers := ids["linux"], ids["servers"]
		if len(groups) != 2 || !slices.Equal(linux.MenuEntries, models.StringSlice{"shell", fmt.Sprintf("group:%d", servers.ID), "back"}) || linux.FolderPath != "linux" {
			t.Fatalf("round %d: submenu entries %v", round, linux.MenuEntries)
		}
		theme, _ := e.store.GetMenuTheme()
		if !slices.Equal(theme.MenuEntries, models.StringSlice{"local", fmt.Sprintf("group:%d", linux.ID), "image:debian-12.iso"}) {
			t.Fatalf("round %d: main menu %v", round, theme.MenuEntries)
		}
		image, err := e.store.GetImage("debian-12.iso")
		if err != nil || image.GroupID == nil || *image.GroupID != linux.ID || !image.MenuPlaced {
			t.Fatalf("round %d: the image lost its submenu: %+v %v", round, image, err)
		}
		client, err := e.store.GetClient("aa:bb:cc:dd:ee:02")
		if err != nil || client.SANTargetID == nil {
			t.Fatalf("round %d: the client lost its SAN target: %v", round, err)
		}
	}
}
