package mirror

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bootimus/internal/models"
)

func aptConfig(change func(*models.PackageMirror)) *models.PackageMirror {
	m := &models.PackageMirror{Name: "deb", PackageMirrorConfig: models.PackageMirrorConfig{
		Format: FormatAPT, Upstreams: models.StringSlice{"https://example.org/debian"}, Repositories: models.StringSlice{"trixie"},
		Components: models.StringSlice{"main"}, Architectures: models.StringSlice{"amd64"},
	}}
	if change != nil {
		change(m)
	}
	Normalise(m)
	return m
}

func TestValidate(t *testing.T) {
	cases := map[string]struct {
		change func(*models.PackageMirror)
		want   string
	}{
		"valid":                    {nil, ""},
		"name with a slash":        {func(m *models.PackageMirror) { m.Name = "a/b" }, "name must be"},
		"name with dots":           {func(m *models.PackageMirror) { m.Name = "a..b" }, "name must be"},
		"unknown format":           {func(m *models.PackageMirror) { m.Format = "zip" }, "format must be"},
		"no upstream":              {func(m *models.PackageMirror) { m.Upstreams = nil }, "at least one upstream"},
		"file upstream":            {func(m *models.PackageMirror) { m.Upstreams = models.StringSlice{"file:///etc"} }, "http or https"},
		"password in the upstream": {func(m *models.PackageMirror) { m.Upstreams = models.StringSlice{"https://u:p@example.org"} }, "user name"},
		"suite outside the mirror": {func(m *models.PackageMirror) { m.Repositories = models.StringSlice{"../x"} }, "invalid suite"},
		"suite without components": {func(m *models.PackageMirror) { m.Components = nil }, "at least one component"},
		"flat suite":               {func(m *models.PackageMirror) { m.Components, m.Repositories = nil, models.StringSlice{"./"} }, ""},
		"bad schedule":             {func(m *models.PackageMirror) { m.Schedule = "sometimes" }, "invalid schedule"},
		"good schedule":            {func(m *models.PackageMirror) { m.Schedule = "0 3 * * *" }, ""},
		"checks without a key":     {func(m *models.PackageMirror) { m.VerifySignatures = true }, "needs a signing key"},
		"key URL without a fingerprint": {func(m *models.PackageMirror) {
			m.KeyURLs = models.StringSlice{"https://example.org/k"}
		}, "fingerprints"},
		"short fingerprint":     {func(m *models.PackageMirror) { m.TrustedKeys = models.StringSlice{"DEADBEEF"} }, "not a full key fingerprint"},
		"nonsense key":          {func(m *models.PackageMirror) { m.Keyring = "hello" }, "invalid signing key"},
		"keyring package":       {func(m *models.PackageMirror) { m.KeyringPackage = "x" }, "only works with"},
		"too many downloads":    {func(m *models.PackageMirror) { m.Parallel = 1000 }, "parallel downloads"},
		"negative limit":        {func(m *models.PackageMirror) { m.BandwidthMbps = -1 }, "cannot be negative"},
		"client key with space": {func(m *models.PackageMirror) { m.ClientKey = "a\nTrusted: yes" }, "single path"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := Validate(aptConfig(tc.change))
			switch {
			case tc.want == "" && err != nil:
				t.Errorf("Validate returned %v", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Errorf("Validate returned %v, want %q", err, tc.want)
			}
		})
	}
}

func TestPacmanLayoutPlaceholders(t *testing.T) {
	for layout, ok := range map[string]bool{"": true, "{repo}/os/{arch}": true, "{repo}/{arch}": true, "/": false, "{repo}/{version}": false, "../{repo}/{arch}": false, "os/{arch}": false} {
		m := &models.PackageMirror{Name: "p", PackageMirrorConfig: models.PackageMirrorConfig{
			Format: FormatPacman, Layout: layout, Upstreams: models.StringSlice{"https://example.org"}, Repositories: models.StringSlice{"core", "extra"}, Architectures: models.StringSlice{"x86_64"},
		}}
		Normalise(m)
		if err := Validate(m); (err == nil) != ok {
			t.Errorf("layout %q: %v, want valid %v", layout, err, ok)
		}
	}
}

func TestSchedulesAreOffUnlessSet(t *testing.T) {
	last := time.Date(2026, 1, 1, 2, 59, 45, 0, time.UTC)
	now := last.Add(30 * time.Second)
	for name, tc := range map[string]struct {
		mirror models.PackageMirror
		want   bool
	}{
		"no schedule":    {models.PackageMirror{Enabled: true}, false},
		"due":            {models.PackageMirror{Enabled: true, Schedule: "0 3 * * *"}, true},
		"later":          {models.PackageMirror{Enabled: true, Schedule: "0 4 * * *"}, false},
		"mirror is off":  {models.PackageMirror{Schedule: "0 3 * * *"}, false},
		"cannot be read": {models.PackageMirror{Enabled: true, Schedule: "x"}, false},
	} {
		if got := Due(&tc.mirror, last, now); got != tc.want {
			t.Errorf("%s: Due = %v, want %v", name, got, tc.want)
		}
	}
}

func TestScheduledSyncRuns(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	mirror := e.pacman(u)
	u.pacmanRepo("core", "x86_64", bashPackage("1"))
	last := time.Date(2026, 1, 1, 2, 59, 45, 0, time.UTC)
	e.m.startDue(last, last.Add(30*time.Second))
	e.m.wg.Wait()
	if snapshots, _ := e.m.Snapshots("arch"); len(snapshots) != 0 {
		t.Fatal("a mirror without a schedule synced by itself")
	}
	mirror.Schedule = "0 3 * * *"
	if err := e.m.Update(mirror); err != nil {
		t.Fatal(err)
	}
	e.m.startDue(last, last.Add(30*time.Second))
	e.m.wg.Wait()
	if snapshots, _ := e.m.Snapshots("arch"); len(snapshots) != 1 {
		t.Error("the scheduled sync did not run")
	}
}

func TestPublishedPresetsAreValid(t *testing.T) {
	data, err := os.ReadFile("../../distro-profiles.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Profiles []struct {
			ID             string                       `json:"id"`
			PackageMirrors []models.PackageMirrorPreset `json:"package_mirrors"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	var all []models.PackageMirrorPreset
	found := map[string]bool{}
	for _, p := range file.Profiles {
		all = append(all, p.PackageMirrors...)
		found[p.ID] = len(p.PackageMirrors) > 0
	}
	if err := ValidatePresets(all); err != nil {
		t.Error(err)
	}
	for _, id := range []string{"arch", "debian", "ubuntu", "fedora"} {
		if !found[id] {
			t.Errorf("%s has no mirror preset", id)
		}
	}
	for _, preset := range all {
		if FromPreset(preset, "").Schedule != "" {
			t.Errorf("preset %s syncs by itself", preset.ID)
		}
	}
}

func TestCustomPresetsComeFirst(t *testing.T) {
	builtIn := &models.DistroProfile{ProfileID: "arch", PackageMirrors: models.PackageMirrorPresets{{ID: "arch", Name: "Built in"}}}
	custom := &models.DistroProfile{ProfileID: "mine", Custom: true, PackageMirrors: models.PackageMirrorPresets{{ID: "arch", Name: "Mine"}, {ID: "other", Name: "Other"}}}
	presets := PresetsFrom([]*models.DistroProfile{builtIn, custom})
	if len(presets) != 2 || presets[0].Name != "Mine" || !presets[0].Custom {
		t.Errorf("presets = %+v", presets)
	}
}

func TestPresetRoundTrip(t *testing.T) {
	m := aptConfig(nil)
	data, err := json.Marshal(ToPreset(m))
	if err != nil {
		t.Fatal(err)
	}
	var preset models.PackageMirrorPreset
	if err := json.Unmarshal(data, &preset); err != nil {
		t.Fatal(err)
	}
	copied := FromPreset(preset, "copy")
	Normalise(copied)
	if err := Validate(copied); err != nil || copied.Repositories[0] != "trixie" || copied.Name != "copy" {
		t.Errorf("copied = %+v, %v", copied, err)
	}
}

func TestClientConfig(t *testing.T) {
	pacman := &models.PackageMirror{Name: "arch", PackageMirrorConfig: models.PackageMirrorConfig{Format: FormatPacman, Layout: DefaultPacmanLayout, Repositories: models.StringSlice{"core"}}}
	mixed := aptConfig(func(m *models.PackageMirror) {
		m.Repositories = models.StringSlice{"trixie", "./"}
		m.Architectures = models.StringSlice{"amd64", "source"}
		m.ClientKey = "/k.gpg"
	})
	rpm := &models.PackageMirror{Name: "fedora", PackageMirrorConfig: models.PackageMirrorConfig{Format: FormatRPM, Repositories: models.StringSlice{"releases/44/{arch}/os", "."}, ClientKey: "file:///k"}}
	for _, tc := range []struct {
		mirror *models.PackageMirror
		want   []string
	}{
		{pacman, []string{"Server = http://b:8080/mirror/arch/stable/$repo/os/$arch\n", "[core]\nInclude = /etc/pacman.d/mirrorlist\n"}},
		{mixed, []string{"Types: deb deb-src\nURIs: http://b:8080/mirror/deb/stable/\nSuites: trixie\nComponents: main\nArchitectures: amd64\nSigned-By: /k.gpg\nCheck-Valid-Until: no\n\nTypes: deb deb-src\nURIs: http://b:8080/mirror/deb/stable/\nSuites: ./\nArchitectures"}},
		{rpm, []string{"baseurl=http://b:8080/mirror/fedora/stable/releases/44/$basearch/os/\nenabled=1\ngpgcheck=1\ngpgkey=file:///k\n", "baseurl=http://b:8080/mirror/fedora/stable/\n"}},
	} {
		var all strings.Builder
		for _, file := range ClientConfig(tc.mirror, "stable", "http://b:8080/") {
			all.WriteString(file.Content)
		}
		for _, want := range tc.want {
			if !strings.Contains(all.String(), want) {
				t.Errorf("%s: missing %q in\n%s", tc.mirror.Name, want, all.String())
			}
		}
	}
}

func TestChannelNames(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	e.pacman(u)
	for name, ok := range map[string]bool{"lab": true, "latest": false, "12": false, "snapshot-3": false, "Up": false, "a/b": false} {
		if _, err := e.m.SaveChannel("arch", name, false); (err == nil) != ok {
			t.Errorf("channel %q: %v, want valid %v", name, err, ok)
		}
	}
	if err := e.m.DeleteChannel("arch", "lab"); err != nil {
		t.Error(err)
	}
}

func TestLimiterSpreadsDownloads(t *testing.T) {
	l := newLimiter(8)
	l.delay(500_000)
	if wait := l.delay(1); wait < 400*time.Millisecond || wait > 600*time.Millisecond {
		t.Errorf("wait after half a second of data = %s", wait)
	}
	if newLimiter(0).delay(1<<30) != 0 {
		t.Error("an unset limit slowed the download")
	}
}

func TestFormatBytes(t *testing.T) {
	for n, want := range map[int64]string{0: "0 bytes", 999: "999 bytes", 1500: "1.5 kB", 114_000_000_000: "114.0 GB", 2_500_000_000_000_000: "2500.0 TB"} {
		if got := FormatBytes(n); got != want {
			t.Errorf("FormatBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestMirrorDirectoriesStayInsideTheRoot(t *testing.T) {
	m := &Manager{root: filepath.Join(t.TempDir(), "mirrors")}
	if got := m.dir("arch"); got != filepath.Join(m.root, "arch") {
		t.Errorf("dir = %q", got)
	}
	for _, name := range []string{"..", "../..", "../other", "a/../../other", "/etc"} {
		if got := m.dir(name); got != m.root && !strings.HasPrefix(got, m.root+string(filepath.Separator)) {
			t.Errorf("dir(%q) = %q, outside %q", name, got, m.root)
		}
	}
}
