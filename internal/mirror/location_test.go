package mirror

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bootimus/internal/models"
)

const bashPath = "arch/testing/" + coreDir + "bash-1-x86_64.pkg.tar.zst"

func (e *env) location(name string) string {
	e.t.Helper()
	path := filepath.Join(e.t.TempDir(), name)
	if _, err := e.m.AddLocation(name, path, false); err != nil {
		e.t.Fatalf("add location %s: %v", name, err)
	}
	return path
}

func (e *env) stored(dir string) []string {
	e.t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err == nil && !d.IsDir() && !strings.HasPrefix(d.Name(), ".") {
			files = append(files, p)
		}
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return files
}

func (e *env) synced() (*upstream, *models.PackageMirror) {
	e.t.Helper()
	u := newUpstream(e.t)
	mirror := e.pacman(u)
	u.pacmanRepo("core", "x86_64", bashPackage("1"))
	e.sync("arch")
	return u, mirror
}

func copyInsteadOfLinking(t *testing.T) {
	previous := linkFile
	linkFile = func(string, string) error { return errors.ErrUnsupported }
	t.Cleanup(func() { linkFile = previous })
}

func TestMirrorsAreStoredInTheDefaultFolderUnlessToldOtherwise(t *testing.T) {
	e := newEnv(t)
	e.synced()
	if got, _ := e.m.Get("arch"); got.Location != DefaultLocation {
		t.Errorf("location = %q", got.Location)
	}
	if len(e.stored(filepath.Join(e.m.Root(), "arch", "pool"))) == 0 {
		t.Error("nothing was stored in the default folder")
	}
}

func TestMirrorCanLiveInItsOwnLocation(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	disk := e.location("disk")
	u.pacmanRepo("core", "x86_64", bashPackage("1"))
	e.add(&models.PackageMirror{Name: "arch", Location: "disk", PackageMirrorConfig: models.PackageMirrorConfig{
		Format: FormatPacman, Upstreams: models.StringSlice{u.URL}, Repositories: models.StringSlice{"core"}, Architectures: models.StringSlice{"x86_64"},
	}})
	e.sync("arch")
	e.want(bashPath, http.StatusOK, "bash 1")
	if len(e.stored(e.m.Root())) != 0 || len(e.stored(filepath.Join(disk, "arch", "pool"))) == 0 {
		t.Errorf("default folder holds %v, disk holds %v", e.stored(e.m.Root()), e.stored(disk))
	}

	locations, err := e.m.Locations()
	if err != nil || len(locations) != 2 {
		t.Fatalf("locations = %+v, %v", locations, err)
	}
	if got := locations[1]; !got.Available || got.FreeBytes == 0 || len(got.Mirrors) != 1 {
		t.Errorf("location = %+v", got)
	}
	if err := e.m.RemoveLocation("disk"); !errors.Is(err, ErrInUse) {
		t.Errorf("removing a location in use returned %v", err)
	}
	if err := e.m.Remove("arch", false); err != nil {
		t.Fatal(err)
	}
	if err := e.m.RemoveLocation("disk"); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(disk); len(entries) != 0 {
		t.Errorf("left behind: %v", entries)
	}
}

func TestMissingDiskIsNeverWrittenTo(t *testing.T) {
	e := newEnv(t)
	e.synced()
	disk := e.location("disk")
	if err := e.m.Move(t.Context(), "arch", "disk", nil); err != nil {
		t.Fatal(err)
	}
	away := disk + "-away"
	if err := os.Rename(disk, away); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(disk, 0755); err != nil {
		t.Fatal(err)
	}
	e.m.routes.forget("arch")

	if _, err := e.m.Sync(t.Context(), "arch", nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("sync returned %v", err)
	}
	if _, err := e.m.Prune("arch"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("prune returned %v", err)
	}
	if err := e.m.Remove("arch", false); !errors.Is(err, ErrUnavailable) {
		t.Errorf("remove returned %v", err)
	}
	if err := e.m.Move(t.Context(), "arch", DefaultLocation, nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("move returned %v", err)
	}
	e.want(bashPath, http.StatusServiceUnavailable, "")
	if entries, _ := os.ReadDir(disk); len(entries) != 0 {
		t.Errorf("wrote to the folder under the missing disk: %v", entries)
	}
	if snapshots, _ := e.m.Snapshots("arch"); len(snapshots) != 1 {
		t.Errorf("%d snapshots are left", len(snapshots))
	}

	if err := os.Remove(disk); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.SetLocationPath("disk", filepath.Join(t.TempDir(), "empty"), false); err == nil {
		t.Error("a folder without the location's files was accepted")
	}
	if _, err := e.m.SetLocationPath("disk", away, false); err != nil {
		t.Fatal(err)
	}
	e.want(bashPath, http.StatusOK, "bash 1")

	if err := os.RemoveAll(away); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Remove("arch", true); err != nil {
		t.Errorf("forced remove returned %v", err)
	}
}

func TestMoveKeepsServing(t *testing.T) {
	for _, copied := range []bool{false, true} {
		e := newEnv(t)
		if copied {
			copyInsteadOfLinking(t)
		}
		u, _ := e.synced()
		disk := e.location("disk")
		e.want(bashPath, http.StatusOK, "bash 1")
		if err := e.m.Move(t.Context(), "arch", "disk", func(s models.PackageSyncStatus) {
			if s.State == StateMoving {
				e.want(bashPath, http.StatusOK, "bash 1")
				if err := e.m.StartSync("arch"); !errors.Is(err, ErrBusy) {
					t.Errorf("sync during a move returned %v", err)
				}
			}
		}); err != nil {
			t.Fatal(err)
		}
		e.want(bashPath, http.StatusOK, "bash 1")
		got, _ := e.m.Get("arch")
		if got.Location != "disk" || got.Leftover != "" || got.Sync.State != StateOK || got.Sync.SuccessAt == nil {
			t.Errorf("mirror after the move = %+v", got)
		}
		if left := e.stored(e.m.Root()); len(left) != 0 {
			t.Errorf("the old copy is still there: %v", left)
		}
		u.pacmanRepo("core", "x86_64", bashPackage("1"), fakePackage{name: "zlib", version: "1", arch: "x86_64", data: []byte("zlib")})
		e.sync("arch")
		if got := u.count(coreDir + "bash-1-x86_64.pkg.tar.zst"); got != 1 {
			t.Errorf("a moved package was downloaded %d times", got)
		}
		if err := e.m.Move(t.Context(), "arch", DefaultLocation, nil); err != nil {
			t.Fatal(err)
		}
		e.want(bashPath, http.StatusOK, "bash 1")
		if left := e.stored(disk); len(left) != 0 {
			t.Errorf("files left on the disk: %v", left)
		}
	}
}

func TestMoveLeavesDamagedFilesOut(t *testing.T) {
	e := newEnv(t)
	copyInsteadOfLinking(t)
	u, _ := e.synced()
	e.location("disk")
	store, err := e.m.open("arch")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.blobPath(sum256([]byte("bash 1"))), []byte("BASH 1"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Move(t.Context(), "arch", "disk", nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.m.Get("arch"); !strings.Contains(got.Sync.Message, "1 damaged") {
		t.Errorf("message = %q", got.Sync.Message)
	}
	e.sync("arch")
	e.want(bashPath, http.StatusOK, "bash 1")
	if got := u.count(coreDir + "bash-1-x86_64.pkg.tar.zst"); got != 2 {
		t.Errorf("the damaged package was downloaded %d times", got)
	}
}

func TestStoppedMoveChangesNothing(t *testing.T) {
	e := newEnv(t)
	copyInsteadOfLinking(t)
	e.synced()
	disk := e.location("disk")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := e.m.Move(ctx, "arch", "disk", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("move returned %v", err)
	}
	got, _ := e.m.Get("arch")
	if got.Location != DefaultLocation || got.Leftover != "" || got.Sync.State != StateCancelled {
		t.Errorf("mirror after a stopped move = %+v", got)
	}
	if left := e.stored(disk); len(left) != 0 {
		t.Errorf("files left on the disk: %v", left)
	}
	e.want(bashPath, http.StatusOK, "bash 1")
	if err := e.m.RemoveLocation("disk"); err != nil {
		t.Errorf("the location is still in use: %v", err)
	}
}

func TestInterruptedMoveIsCarriedOn(t *testing.T) {
	e := newEnv(t)
	copyInsteadOfLinking(t)
	_, mirror := e.synced()
	e.location("disk")
	target, err := e.m.claim("disk", "arch")
	if err != nil {
		t.Fatal(err)
	}
	if err := target.prepare(); err != nil {
		t.Fatal(err)
	}
	unfinished := target.blobPath(sum256([]byte("bash 1")))
	if err := os.MkdirAll(filepath.Dir(unfinished), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unfinished, make([]byte, len("bash 1")), 0644); err != nil {
		t.Fatal(err)
	}
	if err := e.store.SetPackageMirrorLocation(mirror.ID, DefaultLocation, "disk"); err != nil {
		t.Fatal(err)
	}
	if err := e.store.UpdatePackageMirrorSync(mirror.ID, models.PackageSyncStatus{State: StateMoving}); err != nil {
		t.Fatal(err)
	}
	got, _ := e.m.Get("arch")
	if got.Sync.State != StateInterrupted || !strings.Contains(got.Sync.Message, "move was interrupted") {
		t.Errorf("status = %+v", got.Sync)
	}
	if err := e.m.Move(t.Context(), "arch", "disk", nil); err != nil {
		t.Fatal(err)
	}
	e.want(bashPath, http.StatusOK, "bash 1")
}

func TestSyncDeletesWhatAnInterruptedMoveLeftBehind(t *testing.T) {
	e := newEnv(t)
	_, mirror := e.synced()
	disk := e.location("disk")
	target, err := e.m.claim("disk", "arch")
	if err != nil {
		t.Fatal(err)
	}
	if err := target.prepare(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := target.put([]byte("half a move")); err != nil {
		t.Fatal(err)
	}
	if err := e.store.SetPackageMirrorLocation(mirror.ID, DefaultLocation, "disk"); err != nil {
		t.Fatal(err)
	}
	e.sync("arch")
	if left := e.stored(disk); len(left) != 0 {
		t.Errorf("files left on the disk: %v", left)
	}
	e.want(bashPath, http.StatusOK, "bash 1")
}

func TestMoveNeedsRoom(t *testing.T) {
	e := newEnv(t)
	copyInsteadOfLinking(t)
	_, mirror := e.synced()
	e.location("disk")
	mirror.MinFreeGB = 1 << 30
	if err := e.m.Update(mirror); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Move(t.Context(), "arch", "disk", nil); err == nil || !strings.Contains(err.Error(), "not enough disk space") {
		t.Errorf("move returned %v", err)
	}
	if got, _ := e.m.Get("arch"); got.Location != DefaultLocation || got.Sync.State != StateFailed {
		t.Errorf("mirror after a failed move = %+v", got)
	}
}

func TestSettingsCannotChangeWhereAMirrorIsStored(t *testing.T) {
	e := newEnv(t)
	_, mirror := e.synced()
	e.location("disk")
	mirror.Location = "disk"
	if err := e.m.Update(mirror); err == nil {
		t.Error("the location was changed without moving the files")
	}
	if err := e.m.Move(t.Context(), "arch", "nowhere", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("moving to an unknown location returned %v", err)
	}
	if err := e.m.Move(t.Context(), "arch", DefaultLocation, nil); err == nil {
		t.Error("moved a mirror to where it already is")
	}
}

func TestLocationsCannotOverlap(t *testing.T) {
	e := newEnv(t)
	top := t.TempDir()
	data := filepath.Join(top, "data")
	isos := filepath.Join(top, "isos")
	used := filepath.Join(top, "used")
	for _, dir := range []string{data, isos} {
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(isos, filepath.Join(top, "link")); err != nil {
		t.Skip(err)
	}
	e.m.Reserve(Folders(data, isos, "")...)
	if _, err := e.m.AddLocation("used", used, false); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		"", "relative/path", "/", top, data, filepath.Join(data, "mirrors"), isos, filepath.Join(isos, "mirrors"), filepath.Join(top, "link"),
		filepath.Join(top, "link", "mirrors"), used, filepath.Join(used, "deeper"), e.m.Root(), filepath.Join(e.m.Root(), "arch"),
		filepath.Join(top, "missing", "folder"), filepath.Join(top, "new\nline"),
	} {
		if _, err := e.m.AddLocation("other", path, false); err == nil {
			t.Errorf("%q was accepted", path)
		}
	}
	for _, name := range []string{"", "default", "Big Disk", "../up", "used"} {
		if _, err := e.m.AddLocation(name, filepath.Join(top, "free"), false); err == nil {
			t.Errorf("the name %q was accepted", name)
		}
	}
	if _, err := os.Stat(filepath.Join(top, "free")); err == nil {
		t.Error("a refused location left a folder behind")
	}
}

func TestFilesInTheWayAreLeftAlone(t *testing.T) {
	e := newEnv(t)
	e.synced()
	disk := e.location("disk")
	mine := filepath.Join(disk, "arch", "pool")
	if err := os.MkdirAll(mine, 0755); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Move(t.Context(), "arch", "disk", nil); !errors.Is(err, ErrClaimed) {
		t.Errorf("move returned %v", err)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Errorf("someone else's folder is gone: %v", err)
	}
	e.want(bashPath, http.StatusOK, "bash 1")
}

func TestFolderOfAnotherServerNeedsTakingOver(t *testing.T) {
	first, second := newEnv(t), newEnv(t)
	disk := first.location("disk")
	if _, err := second.m.AddLocation("disk", disk, false); !errors.Is(err, ErrClaimed) {
		t.Errorf("adding another server's folder returned %v", err)
	}
	if _, err := second.m.AddLocation("disk", disk, true); err != nil {
		t.Fatal(err)
	}
	if locations, _ := first.m.Locations(); locations[1].Available {
		t.Error("the first server still uses a folder that was taken over")
	}
}

func TestLocationWithLeftoversCanBeRemoved(t *testing.T) {
	for _, lost := range []bool{false, true} {
		e := newEnv(t)
		_, mirror := e.synced()
		disk := e.location("disk")
		target, err := e.m.claim("disk", "arch")
		if err != nil {
			t.Fatal(err)
		}
		if err := target.prepare(); err != nil {
			t.Fatal(err)
		}
		if _, _, err := target.put([]byte("left behind")); err != nil {
			t.Fatal(err)
		}
		if err := e.store.SetPackageMirrorLocation(mirror.ID, DefaultLocation, "disk"); err != nil {
			t.Fatal(err)
		}
		if lost {
			if err := os.RemoveAll(disk); err != nil {
				t.Fatal(err)
			}
		}
		if err := e.m.RemoveLocation("disk"); err != nil {
			t.Fatalf("lost disk %v: %v", lost, err)
		}
		if got, _ := e.m.Get("arch"); got.Leftover != "" {
			t.Errorf("leftover = %q", got.Leftover)
		}
		if left := e.stored(disk); len(left) != 0 {
			t.Errorf("files left on the disk: %v", left)
		}
		e.want(bashPath, http.StatusOK, "bash 1")
	}
}

func TestMarkerIsNotWrittenThroughASymlink(t *testing.T) {
	e := newEnv(t)
	top := t.TempDir()
	victim, disk := filepath.Join(top, "victim"), filepath.Join(top, "disk")
	if err := os.WriteFile(victim, []byte("keep me"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(disk, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(disk, locationMarker)); err != nil {
		t.Skip(err)
	}
	if _, err := e.m.AddLocation("disk", disk, true); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(victim); string(data) != "keep me" {
		t.Errorf("the file behind the symlink now holds %q", data)
	}
	if locations, _ := e.m.Locations(); !locations[1].Available {
		t.Errorf("location = %+v", locations[1])
	}
}
