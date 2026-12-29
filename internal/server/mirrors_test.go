package server

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bootimus/internal/mirror"
	"bootimus/internal/models"
)

type flatRepository struct {
	*httptest.Server
	version atomic.Value
}

func newFlatRepository(t *testing.T) *flatRepository {
	t.Helper()
	repo := &flatRepository{}
	repo.version.Store("1.0")
	repo.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := "alpha " + repo.version.Load().(string)
		index := fmt.Sprintf("Package: alpha\nVersion: %s\nArchitecture: amd64\nFilename: ./alpha.deb\nSize: %d\nSHA256: %x\n", repo.version.Load(), len(body), sha256.Sum256([]byte(body)))
		switch r.URL.Path {
		case "/alpha.deb":
			fmt.Fprint(w, body)
		case "/Packages":
			fmt.Fprint(w, index)
		case "/Release":
			fmt.Fprintf(w, "Date: Sat, 26 Dec 2026 10:00:00 UTC\nSHA256:\n %x %d Packages\n", sha256.Sum256([]byte(index)), len(index))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(repo.Close)
	return repo
}

func (e *accessEnv) call(t *testing.T, method, path string, body interface{}, want int, data interface{}) {
	t.Helper()
	code, text := e.doJSON(method, path, e.admin, body)
	if code != want {
		t.Fatalf("%s %s = %d %s, want %d", method, path, code, text, want)
	}
	if data == nil {
		return
	}
	if err := json.Unmarshal([]byte(text), &struct {
		Data interface{} `json:"data"`
	}{data}); err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
}

type mirrorState struct {
	models.PackageMirror
	Channels  []models.PackageChannel  `json:"channels"`
	Snapshots []models.PackageSnapshot `json:"snapshots"`
	Warnings  []string                 `json:"warnings"`
}

func (e *accessEnv) syncMirror(t *testing.T, name string) mirrorState {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		code, body := e.doJSON(http.MethodPost, "/api/mirrors/sync?name="+name, e.admin, nil)
		if code == http.StatusAccepted {
			break
		}
		if code != http.StatusConflict || time.Now().After(deadline) {
			t.Fatalf("start sync = %d %s", code, body)
		}
		time.Sleep(10 * time.Millisecond)
	}
	for {
		var state mirrorState
		e.call(t, http.MethodGet, "/api/mirrors/detail?name="+name, nil, http.StatusOK, &state)
		switch {
		case state.Sync.State == "ok":
			return state
		case state.Sync.State != "running" || time.Now().After(deadline):
			t.Fatalf("sync state %q: %s", state.Sync.State, state.Sync.Message)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (e *accessEnv) fetch(path string) (int, string) {
	rec := httptest.NewRecorder()
	e.server.mirrors.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code, rec.Body.String()
}

func TestPackageMirrorsAPI(t *testing.T) {
	env := newAccessEnv(t)
	repo := newFlatRepository(t)
	settings := map[string]interface{}{
		"name": "own", "format": "apt", "upstreams": []string{repo.URL}, "repositories": []string{"./"}, "architectures": []string{"amd64"}, "min_free_gb": 0,
	}

	var plan struct {
		Packages int  `json:"packages"`
		Fits     bool `json:"fits"`
	}
	env.call(t, http.MethodPost, "/api/mirrors/plan", settings, http.StatusOK, &plan)
	if plan.Packages != 1 || !plan.Fits {
		t.Fatalf("plan for unsaved settings = %+v", plan)
	}
	var created mirrorState
	env.call(t, http.MethodPost, "/api/mirrors?approval=manual", settings, http.StatusCreated, &created)
	if created.Schedule != "" || created.KeepSnapshots != 4 || !created.Enabled {
		t.Errorf("defaults for a new mirror: %+v", created.PackageMirror)
	}
	env.call(t, http.MethodPost, "/api/mirrors", settings, http.StatusBadRequest, nil)
	env.call(t, http.MethodPost, "/api/mirrors", map[string]string{"name": "../x"}, http.StatusBadRequest, nil)
	var fresh mirrorState
	env.call(t, http.MethodGet, "/api/mirrors/detail?name=own", nil, http.StatusOK, &fresh)
	if fresh.Snapshots == nil || fresh.Warnings == nil || len(fresh.Channels) != 2 {
		t.Errorf("a new mirror should list empty snapshots and warnings, not null: %+v", fresh)
	}

	first := env.syncMirror(t, "own")
	if len(first.Snapshots) != 1 || first.Channels[1].SnapshotID != nil {
		t.Fatalf("after the first sync: %+v", first)
	}
	if code, _ := env.fetch("/mirror/own/stable/alpha.deb"); code != http.StatusNotFound {
		t.Errorf("stable served a package before anything was promoted: %d", code)
	}
	env.call(t, http.MethodPost, "/api/mirrors/promote?name=own", map[string]string{"channel": "stable", "snapshot": "latest"}, http.StatusOK, nil)

	repo.version.Store("2.0")
	second := env.syncMirror(t, "own")
	for channel, want := range map[string]string{"testing": "alpha 2.0", "stable": "alpha 1.0"} {
		if code, body := env.fetch("/mirror/own/" + channel + "/alpha.deb"); code != http.StatusOK || body != want {
			t.Errorf("%s serves %d %q, want %q", channel, code, body, want)
		}
	}
	var changes struct {
		Changed []struct{ Name, From, To string } `json:"changed"`
	}
	env.call(t, http.MethodGet, "/api/mirrors/compare?name=own&from=stable&to=testing", nil, http.StatusOK, &changes)
	if len(changes.Changed) != 1 || changes.Changed[0].From != "1.0" || changes.Changed[0].To != "2.0" {
		t.Errorf("changes = %+v", changes)
	}

	inUse := fmt.Sprintf("/api/mirrors/snapshots?name=own&id=%d", second.Snapshots[0].ID)
	env.call(t, http.MethodDelete, inUse, nil, http.StatusConflict, nil)
	env.call(t, http.MethodPost, "/api/mirrors/promote?name=own", map[string]string{"channel": "stable", "snapshot": "testing"}, http.StatusOK, nil)
	env.call(t, http.MethodPost, "/api/mirrors/rollback?name=own", map[string]string{"channel": "stable"}, http.StatusOK, nil)
	if _, body := env.fetch("/mirror/own/stable/alpha.deb"); body != "alpha 1.0" {
		t.Errorf("stable serves %q after a rollback", body)
	}

	env.call(t, http.MethodPost, "/api/mirrors/channels?name=own", map[string]interface{}{"channel": "canary", "follow": true}, http.StatusOK, nil)
	if _, body := env.fetch("/mirror/own/canary/alpha.deb"); body != "alpha 2.0" {
		t.Errorf("a new following channel serves %q", body)
	}
	env.call(t, http.MethodDelete, "/api/mirrors/channels?name=own&channel=canary", nil, http.StatusOK, nil)

	env.call(t, http.MethodPut, "/api/mirrors?name=own", map[string]interface{}{"id": 99, "name": "other", "schedule": "0 3 * * 1"}, http.StatusOK, nil)
	var updated mirrorState
	env.call(t, http.MethodGet, "/api/mirrors/detail?name=own", nil, http.StatusOK, &updated)
	if updated.Schedule != "0 3 * * 1" || updated.ID != first.ID || updated.Upstreams[0] != repo.URL || updated.Sync.State != "ok" {
		t.Errorf("after a partial update: %+v", updated.PackageMirror)
	}
	env.call(t, http.MethodPut, "/api/mirrors?name=own", map[string]string{"schedule": "whenever"}, http.StatusBadRequest, nil)
	env.call(t, http.MethodPut, "/api/mirrors?name=own", map[string]string{"format": "rpm"}, http.StatusBadRequest, nil)

	var files []struct{ Content string }
	env.call(t, http.MethodGet, "/api/mirrors/client-config?name=own&channel=stable", nil, http.StatusOK, &files)
	if len(files) == 0 || !strings.Contains(files[0].Content, "http://10.0.0.1:8080/mirror/own/stable") {
		t.Errorf("client configuration = %+v", files)
	}

	hold := map[string]interface{}{"channels": []string{"stable"}, "packages": []map[string]string{{"name": "alpha", "version": "1.0"}}, "note": "still testing 2.0"}
	env.call(t, http.MethodPost, "/api/mirrors/pins?name=own", map[string]interface{}{"channels": []string{"stable"}, "packages": []map[string]string{{"name": "nope"}}}, http.StatusNotFound, nil)
	env.call(t, http.MethodPost, "/api/mirrors/pins?name=own", hold, http.StatusOK, nil)
	var held struct {
		Pins []models.PackagePin `json:"pins"`
	}
	env.call(t, http.MethodGet, "/api/mirrors/detail?name=own", nil, http.StatusOK, &held)
	if len(held.Pins) != 1 || held.Pins[0].Version != "1.0" || held.Pins[0].Newest != "2.0" || held.Pins[0].Kind != "hold" || held.Pins[0].CreatedBy == "" {
		t.Errorf("held packages = %+v", held.Pins)
	}
	env.call(t, http.MethodGet, "/api/mirrors/client-config?name=own&channel=stable", nil, http.StatusOK, &files)
	if len(files) != 2 || !strings.Contains(files[1].Content, "Pin: version 1.0\n") {
		t.Errorf("client configuration with a hold = %+v", files)
	}
	var versions struct {
		Versions []struct{ Version string } `json:"versions"`
		Channels map[string]string          `json:"channels"`
	}
	env.call(t, http.MethodGet, "/api/mirrors/versions?name=own&package=alpha", nil, http.StatusOK, &versions)
	if len(versions.Versions) != 2 || versions.Channels["stable"] != "1.0" || versions.Channels["testing"] != "2.0" {
		t.Errorf("versions = %+v", versions)
	}
	var found []struct{ Name string }
	env.call(t, http.MethodGet, "/api/mirrors/packages?name=own&q=ALP", nil, http.StatusOK, &found)
	if len(found) != 1 || found[0].Name != "alpha" {
		t.Errorf("packages = %+v", found)
	}
	env.call(t, http.MethodDelete, "/api/mirrors/pins?name=own&channel=stable&package=alpha", nil, http.StatusOK, nil)
	env.call(t, http.MethodDelete, "/api/mirrors/pins?name=own&channel=stable&package=alpha", nil, http.StatusNotFound, nil)

	env.call(t, http.MethodPost, "/api/mirrors/sync/cancel?name=own", nil, http.StatusConflict, nil)
	env.call(t, http.MethodDelete, "/api/mirrors?name=own", nil, http.StatusOK, nil)
	env.call(t, http.MethodGet, "/api/mirrors/detail?name=own", nil, http.StatusNotFound, nil)
	if code, _ := env.fetch("/mirror/own/stable/alpha.deb"); code != http.StatusNotFound {
		t.Errorf("a removed mirror still answers with %d", code)
	}
}

func TestCustomProfilePublishesMirrorPresets(t *testing.T) {
	env := newAccessEnv(t)
	profile := map[string]interface{}{
		"profile_id": "own-distro", "display_name": "Own Distro", "family": "debian", "filename_patterns": []string{"own-distro"},
		"package_mirrors": []map[string]interface{}{{
			"id": "own-distro", "name": "Own Distro", "format": "apt", "upstreams": []string{"https://packages.example.org"},
			"repositories": []string{"stable"}, "components": []string{"main"}, "architectures": []string{"amd64"},
		}},
	}
	published := func() bool {
		var presets []models.PackageMirrorPreset
		env.call(t, http.MethodGet, "/api/mirrors/presets", nil, http.StatusOK, &presets)
		for _, preset := range presets {
			if preset.ID == "own-distro" {
				return preset.Upstreams[0] == "https://packages.example.org"
			}
		}
		return false
	}
	env.call(t, http.MethodPost, "/api/profiles/save", profile, http.StatusOK, nil)
	if !published() {
		t.Fatal("the preset of a custom profile is not offered")
	}
	delete(profile, "package_mirrors")
	env.call(t, http.MethodPost, "/api/profiles/save", profile, http.StatusOK, nil)
	if !published() {
		t.Error("saving the profile without presets dropped them")
	}
	profile["package_mirrors"] = []map[string]interface{}{{"id": "broken", "name": "Broken", "format": "zip"}}
	env.call(t, http.MethodPost, "/api/profiles/save", profile, http.StatusBadRequest, nil)
	profile["package_mirrors"] = []map[string]interface{}{}
	env.call(t, http.MethodPost, "/api/profiles/save", profile, http.StatusOK, nil)
	if published() {
		t.Error("an empty list should clear the presets")
	}
}

func TestMirrorStorageLocations(t *testing.T) {
	env := newAccessEnv(t)
	repo := newFlatRepository(t)
	disk := filepath.Join(t.TempDir(), "disk")
	env.call(t, http.MethodPost, "/api/mirrors", map[string]interface{}{
		"name": "own", "format": "apt", "upstreams": []string{repo.URL}, "repositories": []string{"./"}, "architectures": []string{"amd64"}, "verify_signatures": false, "min_free_gb": 0,
	}, http.StatusCreated, nil)
	env.syncMirror(t, "own")

	add := map[string]interface{}{"name": "disk", "path": disk}
	if code, _ := env.doJSON(http.MethodPost, "/api/mirrors/locations", env.viewer, add); code != http.StatusForbidden {
		t.Errorf("a viewer adding a location = %d", code)
	}
	if code, _ := env.doJSON(http.MethodPost, "/api/mirrors/move?name=own", env.viewer, map[string]string{"location": "disk"}); code != http.StatusForbidden {
		t.Errorf("a viewer moving a mirror = %d", code)
	}
	env.call(t, http.MethodPost, "/api/mirrors/locations", add, http.StatusCreated, nil)
	env.call(t, http.MethodPost, "/api/mirrors/locations", add, http.StatusConflict, nil)
	env.call(t, http.MethodPost, "/api/mirrors/move?name=own", map[string]string{"location": "nowhere"}, http.StatusNotFound, nil)
	env.call(t, http.MethodPost, "/api/mirrors/move?name=own", map[string]string{"location": "disk"}, http.StatusAccepted, nil)

	deadline := time.Now().Add(20 * time.Second)
	for {
		var state mirrorState
		env.call(t, http.MethodGet, "/api/mirrors/detail?name=own", nil, http.StatusOK, &state)
		if state.Sync.State == "ok" {
			if state.Location != "disk" {
				t.Errorf("location = %q", state.Location)
			}
			break
		}
		if state.Sync.State != "moving" || time.Now().After(deadline) {
			t.Fatalf("move state %q: %s", state.Sync.State, state.Sync.Message)
		}
		time.Sleep(10 * time.Millisecond)
	}

	var locations []mirror.Location
	env.call(t, http.MethodGet, "/api/mirrors/locations", nil, http.StatusOK, &locations)
	if len(locations) != 2 || !locations[0].Default || len(locations[1].Mirrors) != 1 {
		t.Errorf("locations = %+v", locations)
	}
	env.call(t, http.MethodDelete, "/api/mirrors/locations?name=disk", nil, http.StatusConflict, nil)
	env.call(t, http.MethodDelete, "/api/mirrors?name=own", nil, http.StatusOK, nil)
	env.call(t, http.MethodDelete, "/api/mirrors/locations?name=disk", nil, http.StatusOK, nil)
}
