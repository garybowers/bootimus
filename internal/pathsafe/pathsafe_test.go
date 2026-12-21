package pathsafe

import (
	"path/filepath"
	"testing"
)

func TestSegment(t *testing.T) {
	valid := []string{"rescue", "my-tool_2", "a.b", "..hidden", "name with space"}
	for _, name := range valid {
		if !Segment(name) {
			t.Errorf("Segment(%q) = false, want true", name)
		}
	}
	invalid := []string{"", ".", "..", "a/b", `a\b`, "/a", "a/", "../a", `..\a`, "a\x00b"}
	for _, name := range invalid {
		if Segment(name) {
			t.Errorf("Segment(%q) = true, want false", name)
		}
	}
}

func TestEntryName(t *testing.T) {
	valid := []string{"vmlinuz", "filesystem.squashfs", "..data", "name with space"}
	for _, name := range valid {
		if !EntryName(name) {
			t.Errorf("EntryName(%q) = false, want true", name)
		}
	}
	invalid := []string{"", ".", "..", "a/b", "/a", "a/", "../a", "a/../b", "a\x00b"}
	for _, name := range invalid {
		if EntryName(name) {
			t.Errorf("EntryName(%q) = true, want false", name)
		}
	}
}

func TestLocal(t *testing.T) {
	valid := map[string]string{
		"vmlinuz":            "vmlinuz",
		"live/vmlinuz":       filepath.Join("live", "vmlinuz"),
		"group/sub/disk.iso": filepath.Join("group", "sub", "disk.iso"),
		"a/./b":              filepath.Join("a", "b"),
		"a/b/../c":           filepath.Join("a", "c"),
		"..data/file":        filepath.Join("..data", "file"),
	}
	for rel, want := range valid {
		got, ok := Local(rel)
		if !ok || got != want {
			t.Errorf("Local(%q) = %q, %v, want %q, true", rel, got, ok, want)
		}
	}
	invalid := []string{"", ".", "..", "../a", "a/../..", "a/../../b", "/etc/passwd", "a/..", "a\x00b"}
	for _, rel := range invalid {
		if got, ok := Local(rel); ok {
			t.Errorf("Local(%q) = %q, true, want false", rel, got)
		}
	}
}

func TestJoin(t *testing.T) {
	root := filepath.Join("data", "isos")
	got, ok := Join(root, "group/disk.iso")
	if want := filepath.Join(root, "group", "disk.iso"); !ok || got != want {
		t.Errorf("Join = %q, %v, want %q, true", got, ok, want)
	}
	for _, rel := range []string{"", ".", "..", "../isos-old/disk.iso", "/etc/passwd", "a/../.."} {
		if got, ok := Join(root, rel); ok {
			t.Errorf("Join(%q) = %q, true, want false", rel, got)
		}
	}
}
