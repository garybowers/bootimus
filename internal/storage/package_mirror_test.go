package storage

import (
	"slices"
	"testing"
	"time"

	"bootimus/internal/models"
)

func addPackageMirror(t *testing.T, store *testStore, name string) *models.PackageMirror {
	t.Helper()
	mirror := &models.PackageMirror{
		Name:    name,
		Enabled: true,
		PackageMirrorConfig: models.PackageMirrorConfig{
			Format: "apt", Upstreams: []string{"https://packages.example.org"}, Repositories: []string{"stable"},
			Components: []string{"main"}, Architectures: []string{"amd64"}, VerifySignatures: true, Keyring: "key",
		},
		Parallel: 6, KeepSnapshots: 4, MinFreeGB: 20,
	}
	channels := []*models.PackageChannel{{Name: "testing", Follow: true}, {Name: "stable"}}
	if err := store.CreatePackageMirror(mirror, channels); err != nil {
		t.Fatalf("CreatePackageMirror: %v", err)
	}
	return mirror
}

func TestPackageMirrorRoundTrip(t *testing.T) {
	store := newTestStore(t)
	mirror := addPackageMirror(t, store, "own")
	got, err := store.GetPackageMirror("own")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != mirror.ID || !slices.Equal(got.Upstreams, mirror.Upstreams) || !got.VerifySignatures || got.MinFreeGB != 20 {
		t.Fatalf("stored mirror differs: %+v", got)
	}
	if err := store.CreatePackageMirror(&models.PackageMirror{Name: "own"}, nil); err == nil {
		t.Error("a second mirror with the same name was accepted")
	}
	if _, err := store.GetPackageMirror("other"); err == nil {
		t.Error("a mirror that does not exist was found")
	}
}

func TestPackageMirrorSettingsAndSyncStateDoNotOverwriteEachOther(t *testing.T) {
	store := newTestStore(t)
	mirror := addPackageMirror(t, store, "own")
	started := time.Now().UTC().Truncate(time.Second)
	status := models.PackageSyncStatus{State: "running", StartedAt: &started, FilesTotal: 10, BytesDone: 1 << 40}
	if err := store.UpdatePackageMirrorSync(mirror.ID, status); err != nil {
		t.Fatal(err)
	}

	mirror.Enabled = false
	mirror.VerifySignatures = false
	mirror.KeepSnapshots = 0
	mirror.Components = nil
	if err := store.UpdatePackageMirror(mirror); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetPackageMirror("own")
	if err != nil {
		t.Fatal(err)
	}
	if got.Enabled || got.VerifySignatures || got.KeepSnapshots != 0 || len(got.Components) != 0 {
		t.Errorf("settings could not be cleared: %+v", got)
	}
	if got.Sync.State != "running" || got.Sync.BytesDone != 1<<40 || got.Sync.StartedAt == nil || !got.Sync.StartedAt.Equal(started) {
		t.Errorf("saving settings changed the sync state: %+v", got.Sync)
	}
}

func TestDeletingAPackageMirrorLeavesOthersAlone(t *testing.T) {
	store := newTestStore(t)
	first, second := addPackageMirror(t, store, "first"), addPackageMirror(t, store, "second")
	for _, mirror := range []*models.PackageMirror{first, second} {
		if err := store.CreatePackageSnapshot(&models.PackageSnapshot{MirrorID: mirror.ID, PackageCount: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.DeletePackageMirror(first.ID); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		id                  uint
		snapshots, channels int
	}{{first.ID, 0, 0}, {second.ID, 1, 2}} {
		snapshots, err := store.ListPackageSnapshots(tt.id)
		if err != nil {
			t.Fatal(err)
		}
		channels, err := store.ListPackageChannels(tt.id)
		if err != nil {
			t.Fatal(err)
		}
		if len(snapshots) != tt.snapshots || len(channels) != tt.channels {
			t.Errorf("mirror %d has %d snapshots and %d channels, want %d and %d", tt.id, len(snapshots), len(channels), tt.snapshots, tt.channels)
		}
	}
}

func TestDeletingAPackageSnapshotClearsTheRollbackTarget(t *testing.T) {
	store := newTestStore(t)
	mirror := addPackageMirror(t, store, "own")
	old, current := &models.PackageSnapshot{MirrorID: mirror.ID}, &models.PackageSnapshot{MirrorID: mirror.ID}
	for _, snapshot := range []*models.PackageSnapshot{old, current} {
		if err := store.CreatePackageSnapshot(snapshot); err != nil {
			t.Fatal(err)
		}
	}
	channels, err := store.ListPackageChannels(mirror.ID)
	if err != nil {
		t.Fatal(err)
	}
	channels[0].SnapshotID, channels[0].PreviousID = &current.ID, &old.ID
	if err := store.SavePackageChannel(channels[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.DeletePackageSnapshot(old.ID); err != nil {
		t.Fatal(err)
	}
	channels, err = store.ListPackageChannels(mirror.ID)
	if err != nil {
		t.Fatal(err)
	}
	if channels[0].PreviousID != nil || channels[0].SnapshotID == nil || *channels[0].SnapshotID != current.ID {
		t.Errorf("channel after deleting its previous snapshot: %+v", channels[0])
	}
	if snapshots, _ := store.ListPackageSnapshots(mirror.ID); len(snapshots) != 1 || snapshots[0].ID != current.ID {
		t.Errorf("snapshots left: %+v", snapshots)
	}
}

func TestPackageLocations(t *testing.T) {
	store := newTestStore(t)
	location := &models.PackageLocation{Name: "disk", Path: "/mnt/disk", Token: "secret"}
	if err := store.SavePackageLocation(location); err != nil {
		t.Fatal(err)
	}
	if err := store.SavePackageLocation(&models.PackageLocation{Name: "disk", Path: "/mnt/other", Token: "x"}); err == nil {
		t.Error("a second location with the same name was accepted")
	}
	location.Path = "/mnt/new"
	if err := store.SavePackageLocation(location); err != nil {
		t.Fatal(err)
	}
	locations, err := store.ListPackageLocations()
	if err != nil || len(locations) != 1 || locations[0].Path != "/mnt/new" || locations[0].Token != "secret" {
		t.Fatalf("locations = %+v, %v", locations, err)
	}

	mirror := addPackageMirror(t, store, "own")
	if got, _ := store.GetPackageMirror("own"); got.Location != "default" {
		t.Errorf("a new mirror is stored in %q", got.Location)
	}
	if err := store.SetPackageMirrorLocation(mirror.ID, "disk", "default"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdatePackageMirror(mirror); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.GetPackageMirror("own"); got.Location != "disk" || got.Leftover != "default" {
		t.Errorf("stored in %q, leftover %q", got.Location, got.Leftover)
	}
	if err := store.DeletePackageLocation(location.ID); err != nil {
		t.Fatal(err)
	}
	if locations, _ := store.ListPackageLocations(); len(locations) != 0 {
		t.Error("the location is still there")
	}
}

func TestPackagePins(t *testing.T) {
	store := newTestStore(t)
	first, second := addPackageMirror(t, store, "first"), addPackageMirror(t, store, "second")
	channels, err := store.ListPackageChannels(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	pin := func(mirror *models.PackageMirror, channel, name string) *models.PackagePin {
		return &models.PackagePin{MirrorID: mirror.ID, Channel: channel, Name: name, Version: "1:2.0~rc1-1", Kind: "hold", Note: "breaks Wi-Fi", CreatedBy: "alice", Digest: "abc", Accepted: models.StringSlice{"breaks b c"}}
	}
	stable := channels[slices.IndexFunc(channels, func(c *models.PackageChannel) bool { return c.Name == "stable" })]
	stable.Digest, stable.Blocked = "effective", "why"
	if err := store.SavePackagePins(stable, []*models.PackagePin{pin(first, "stable", "b"), pin(first, "stable", "a"), pin(first, "testing", "a")}, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.SavePackagePins(nil, []*models.PackagePin{pin(second, "stable", "a")}, nil); err != nil {
		t.Fatal(err)
	}
	list := func(mirror *models.PackageMirror, want int) []*models.PackagePin {
		t.Helper()
		pins, err := store.ListPackagePins(mirror.ID)
		if err != nil || len(pins) != want {
			t.Fatalf("%s has %d held packages (%v), want %d", mirror.Name, len(pins), err, want)
		}
		return pins
	}
	pins := list(first, 3)
	if p := pins[0]; p.Name != "a" || p.Channel != "stable" || p.Version != "1:2.0~rc1-1" || p.Digest != "abc" || p.CreatedBy != "alice" || len(p.Accepted) != 1 || p.CreatedAt.IsZero() {
		t.Errorf("held package = %+v", p)
	}
	channels, _ = store.ListPackageChannels(first.ID)
	if i := slices.IndexFunc(channels, func(c *models.PackageChannel) bool { return c.Digest == "effective" && c.Blocked == "why" }); i < 0 || channels[i].Name != "stable" {
		t.Errorf("the channel was not saved with its held packages: %+v", channels)
	}
	stable.Digest = "other"
	if err := store.SavePackagePins(stable, []*models.PackagePin{pin(first, "stable", "a")}, []uint{pins[2].ID}); err == nil {
		t.Error("the same package was held twice")
	}
	list(first, 3)
	pins[0].Version = "3"
	if err := store.SavePackagePins(stable, pins[:1], []uint{pins[2].ID}); err != nil {
		t.Fatal(err)
	}
	if pins := list(first, 2); pins[0].Version != "3" {
		t.Errorf("version = %q", pins[0].Version)
	}
	if err := store.DeletePackageChannel(stable.ID); err != nil {
		t.Fatal(err)
	}
	list(first, 1)
	if err := store.DeletePackageMirror(first.ID); err != nil {
		t.Fatal(err)
	}
	list(first, 0)
	list(second, 1)
}
