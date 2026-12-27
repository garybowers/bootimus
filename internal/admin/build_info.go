package admin

import (
	"runtime"
	"runtime/debug"
	"strings"

	"bootimus/internal/storage"
)

type buildInfo struct {
	Commit     string `json:"commit"`
	CommitTime string `json:"commit_time"`
	Modified   bool   `json:"modified"`
	Release    bool   `json:"release"`
	GoVersion  string `json:"go_version"`
	OS         string `json:"os"`
	Arch       string `json:"arch"`
}

func describeBuild(version string, info *debug.BuildInfo) buildInfo {
	build := buildInfo{GoVersion: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH}
	if info == nil {
		return build
	}
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			build.Commit = setting.Value
		case "vcs.time":
			build.CommitTime = setting.Value
		case "vcs.modified":
			build.Modified = setting.Value == "true"
		}
	}
	build.Release = !build.Modified && info.Main.Version == "v"+strings.TrimPrefix(version, "v")
	return build
}

func currentBuild(version string) buildInfo {
	info, _ := debug.ReadBuildInfo()
	return describeBuild(version, info)
}

func databaseEngine(store storage.Storage) string {
	switch store.(type) {
	case *storage.PostgresStore:
		return "PostgreSQL"
	case *storage.SQLiteStore:
		return "SQLite"
	}
	return ""
}
