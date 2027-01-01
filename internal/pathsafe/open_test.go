package pathsafe

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func contentOf(file *os.File, _ os.FileInfo, err error) string {
	if err != nil {
		return "error"
	}
	defer file.Close()
	data, _ := io.ReadAll(file)
	return string(data)
}

func TestOpenImage(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "secret")
	write(t, outside, "secret")
	dir := t.TempDir()
	write(t, filepath.Join(dir, "evil.iso"), "image")
	write(t, filepath.Join(dir, "evil", "vmlinuz"), "kernel")
	write(t, filepath.Join(dir, "evil", "iso", "live", "root"), "root")
	link(t, "live/root", filepath.Join(dir, "evil", "iso", "alias"))
	link(t, outside, filepath.Join(dir, "evil", "iso", "absolute"))
	link(t, "../../evil.iso", filepath.Join(dir, "evil", "iso", "relative"))
	link(t, filepath.Dir(outside), filepath.Join(dir, "evil", "iso", "folder"))
	link(t, outside, filepath.Join(dir, "linked.iso"))
	if err := syscall.Mkfifo(filepath.Join(dir, "evil", "iso", "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"evil.iso":               "image",
		"evil/vmlinuz":           "kernel",
		"evil/iso/live/root":     "root",
		"evil/iso/alias":         "root",
		"linked.iso":             "secret",
		"evil/iso/absolute":      "error",
		"evil/iso/relative":      "error",
		"evil/iso/folder/secret": "error",
		"evil/iso/pipe":          "error",
		"../secret":              "error",
		"missing":                "error",
	}
	for name, expected := range want {
		if got := contentOf(OpenImage(dir, name)); got != expected {
			t.Errorf("OpenImage(%q) = %q, want %q", name, got, expected)
		}
	}
}

func TestRemoveUnsafeEntries(t *testing.T) {
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret"), "secret")
	dir := t.TempDir()
	write(t, filepath.Join(dir, "live", "root"), "root")
	link(t, ".", filepath.Join(dir, "ubuntu"))
	link(t, "live/root", filepath.Join(dir, "alias"))
	link(t, filepath.Join(outside, "secret"), filepath.Join(dir, "absolute"))
	link(t, outside, filepath.Join(dir, "folder"))
	link(t, "folder/secret", filepath.Join(dir, "chained"))
	link(t, "missing", filepath.Join(dir, "dangling"))
	if err := syscall.Mkfifo(filepath.Join(dir, "live", "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	removed, err := RemoveUnsafeEntries(dir)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(removed)
	if want := []string{"absolute", "chained", "dangling", "folder", "live/pipe"}; !slices.Equal(removed, want) {
		t.Fatalf("removed %v, want %v", removed, want)
	}
	for _, kept := range []string{"ubuntu", "alias", "live/root"} {
		if _, err := os.Stat(filepath.Join(dir, kept)); err != nil {
			t.Errorf("%s should be kept: %v", kept, err)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "secret")); err != nil {
		t.Errorf("the file outside was touched: %v", err)
	}
}
