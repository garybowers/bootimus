package admin

import (
	"runtime/debug"
	"testing"

	"bootimus/internal/storage/storagetest"
)

func TestDescribeBuild(t *testing.T) {
	stamped := func(module, modified string) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Version: module}, Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "eb8252b0"},
			{Key: "vcs.time", Value: "2026-12-27T15:00:00Z"},
			{Key: "vcs.modified", Value: modified},
		}}
	}
	for name, test := range map[string]struct {
		info     *debug.BuildInfo
		commit   string
		modified bool
		release  bool
	}{
		"release":              {stamped("v0.1.82", "false"), "eb8252b0", false, true},
		"later commit":         {stamped("v0.1.83-0.20261227150000-eb8252b0aaaa", "false"), "eb8252b0", false, false},
		"changed release":      {stamped("v0.1.82+dirty", "true"), "eb8252b0", true, false},
		"no version control":   {&debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, "", false, false},
		"no build information": {nil, "", false, false},
	} {
		build := describeBuild("0.1.82", test.info)
		if build.Commit != test.commit || build.Modified != test.modified || build.Release != test.release {
			t.Errorf("%s: %+v", name, build)
		}
		if build.GoVersion == "" || build.OS == "" || build.Arch == "" {
			t.Errorf("%s: platform missing: %+v", name, build)
		}
	}
}

func TestDatabaseEngine(t *testing.T) {
	if got := databaseEngine(storagetest.New(t)); got != "SQLite" && got != "PostgreSQL" {
		t.Errorf("engine = %q", got)
	}
	if got := databaseEngine(nil); got != "" {
		t.Errorf("engine without storage = %q", got)
	}
}
