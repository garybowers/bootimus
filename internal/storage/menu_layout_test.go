package storage_test

import (
	"path/filepath"
	"slices"
	"testing"

	"bootimus/internal/models"
	"bootimus/internal/storage"
	"bootimus/internal/storage/storagetest"
)

func must(test *testing.T, err error) {
	test.Helper()
	if err != nil {
		test.Fatal(err)
	}
}

func groupNamed(test *testing.T, store storage.Storage, name string) *models.ImageGroup {
	test.Helper()
	groups, err := store.ListImageGroups()
	must(test, err)
	for _, group := range groups {
		if group.Name == name {
			return group
		}
	}
	return nil
}

func TestSaveMenuLayout(test *testing.T) {
	store := storagetest.New(test)
	_, err := store.GetMenuTheme()
	must(test, err)
	first := &models.ImageGroup{Name: "First", Enabled: true, Description: "kept"}
	second := &models.ImageGroup{Name: "Second", Enabled: true}
	must(test, store.CreateImageGroup(first))
	must(test, store.CreateImageGroup(second))
	must(test, store.CreateImage(&models.Image{Name: "A", Filename: "a.iso", Enabled: true}))

	root := models.StringSlice{"local", "group:1", "heading:Größe, \"quoted\""}
	must(test, store.SaveMenuLayout(&models.MenuLayout{
		Root:         &root,
		Entries:      map[uint]models.StringSlice{first.ID: {"back", "image:a.iso"}},
		GroupParents: map[uint]*uint{second.ID: &first.ID},
		ImageGroups:  map[string]*uint{"a.iso": &second.ID},
	}))
	theme, err := store.GetMenuTheme()
	must(test, err)
	stored := groupNamed(test, store, "First")
	image, err := store.GetImage("a.iso")
	must(test, err)
	moved := groupNamed(test, store, "Second")
	if !slices.Equal(theme.MenuEntries, root) || !slices.Equal(stored.MenuEntries, models.StringSlice{"back", "image:a.iso"}) || stored.Description != "kept" {
		test.Fatalf("entries not stored: %v %v", theme.MenuEntries, stored.MenuEntries)
	}
	if moved.ParentID == nil || *moved.ParentID != first.ID || image.GroupID == nil || *image.GroupID != second.ID || !image.MenuPlaced {
		test.Fatal("memberships not stored")
	}

	must(test, store.SaveMenuLayout(&models.MenuLayout{GroupParents: map[uint]*uint{second.ID: nil}, ImageGroups: map[string]*uint{"a.iso": nil}}))
	image, err = store.GetImage("a.iso")
	must(test, err)
	if moved = groupNamed(test, store, "Second"); moved.ParentID != nil || image.GroupID != nil {
		test.Fatal("moving back to the top level failed")
	}
	if theme, _ = store.GetMenuTheme(); !slices.Equal(theme.MenuEntries, root) {
		test.Fatal("an unrelated change cleared the main menu")
	}
}

func TestDeleteImageGroupKeepsItsContents(test *testing.T) {
	store := storagetest.New(test)
	_, err := store.GetMenuTheme()
	must(test, err)
	parent := &models.ImageGroup{Name: "Parent", Enabled: true}
	must(test, store.CreateImageGroup(parent))
	child := &models.ImageGroup{Name: "Child", Enabled: true, ParentID: &parent.ID}
	must(test, store.CreateImageGroup(child))
	must(test, store.CreateImage(&models.Image{Name: "A", Filename: "a.iso", Enabled: true, GroupID: &parent.ID}))
	key := "group:" + uintText(parent.ID)
	root := models.StringSlice{"local", key, "reboot"}
	must(test, store.SaveMenuLayout(&models.MenuLayout{Root: &root, Entries: map[uint]models.StringSlice{child.ID: {key, "back"}}}))

	must(test, store.DeleteImageGroup(parent.ID))
	theme, err := store.GetMenuTheme()
	must(test, err)
	survivor := groupNamed(test, store, "Child")
	image, err := store.GetImage("a.iso")
	must(test, err)
	if survivor == nil || survivor.ParentID != nil || image.GroupID != nil {
		test.Fatal("contents of a deleted submenu must move to the main menu")
	}
	if !slices.Equal(theme.MenuEntries, models.StringSlice{"local", "reboot"}) || !slices.Equal(survivor.MenuEntries, models.StringSlice{"back"}) {
		test.Fatalf("stale entries: %v %v", theme.MenuEntries, survivor.MenuEntries)
	}
}

func uintText(value uint) string {
	digits := ""
	for ; value > 0; value /= 10 {
		digits = string(rune('0'+value%10)) + digits
	}
	return digits
}

func TestFolderScanRespectsManualPlacement(test *testing.T) {
	store := storagetest.New(test)
	files := []models.SyncFile{
		{Name: "moved", Filename: "linux/moved.iso", Size: 1, GroupPath: "linux"},
		{Name: "kept", Filename: "linux/server/kept.iso", Size: 1, GroupPath: filepath.Join("linux", "server")},
	}
	must(test, store.SyncImages(files))
	linux, server := groupNamed(test, store, "linux"), groupNamed(test, store, "server")
	if linux == nil || server == nil || server.ParentID == nil || *server.ParentID != linux.ID {
		test.Fatal("folders did not become groups")
	}
	custom := &models.ImageGroup{Name: "Custom", Enabled: true}
	must(test, store.CreateImageGroup(custom))
	must(test, store.SaveMenuLayout(&models.MenuLayout{ImageGroups: map[string]*uint{"linux/moved.iso": &custom.ID}, GroupParents: map[uint]*uint{server.ID: nil}}))
	linux.Name = "Linux systems"
	must(test, store.UpdateImageGroup(linux.ID, linux))

	files = append(files, models.SyncFile{Name: "new", Filename: "linux/new.iso", Size: 1, GroupPath: "linux"})
	must(test, store.SyncImages(files))
	for filename, want := range map[string]uint{"linux/moved.iso": custom.ID, "linux/server/kept.iso": server.ID, "linux/new.iso": linux.ID} {
		image, err := store.GetImage(filename)
		must(test, err)
		if image.GroupID == nil || *image.GroupID != want {
			test.Errorf("%s is in group %v, want %d", filename, image.GroupID, want)
		}
	}
	groups, err := store.ListImageGroups()
	must(test, err)
	if len(groups) != 3 {
		test.Errorf("the scan created %d extra groups", len(groups)-3)
	}
}
