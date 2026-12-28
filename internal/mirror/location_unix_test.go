//go:build !windows

package mirror

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bootimus/internal/models"
	"bootimus/internal/patience"

	"golang.org/x/sys/unix"
)

func TestStorageThatStopsAnsweringHoldsNothingElseUp(t *testing.T) {
	e := newEnv(t)
	u, arch := e.synced()
	e.add(&models.PackageMirror{Name: "other", KeepSnapshots: 2, PackageMirrorConfig: arch.PackageMirrorConfig})
	e.sync("other")
	disk := e.location("disk")
	if err := e.m.Move(t.Context(), "arch", "disk", nil); err != nil {
		t.Fatal(err)
	}
	defer u.Close()

	marker := filepath.Join(disk, locationMarker)
	token, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(marker, 0600); err != nil {
		t.Skip(err)
	}
	e.m.routes = newRouteCache(e.m)

	started := time.Now()
	waiting := make(chan int, 1)
	go func() { waiting <- e.get(bashPath).Code }()
	time.Sleep(50 * time.Millisecond)
	e.want(strings.Replace(bashPath, "arch/", "other/", 1), http.StatusOK, "")
	if elapsed := time.Since(started); elapsed > patience.Limit {
		t.Errorf("the other mirror answered after %s", elapsed)
	}
	if code := <-waiting; code != http.StatusServiceUnavailable {
		t.Errorf("the mirror answered %d", code)
	}
	started = time.Now()
	for range 5 {
		e.want(bashPath, http.StatusServiceUnavailable, "")
	}
	locations, err := e.m.Locations()
	if err != nil || len(locations) != 2 || locations[1].Available || !strings.Contains(locations[1].Error, "not responding") {
		t.Errorf("locations = %+v, %v", locations, err)
	}
	if elapsed := time.Since(started); elapsed > patience.Limit {
		t.Errorf("answers took %s once the disk was known to be stuck", elapsed)
	}

	pipe, err := os.OpenFile(marker, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, token, 0600); err != nil {
		t.Fatal(err)
	}
	pipe.Close()
	deadline := time.Now().Add(5 * time.Second)
	for e.get(bashPath).Code != http.StatusOK {
		if time.Now().After(deadline) {
			t.Fatal("the mirror did not come back")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
