package server

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestPathWithinKeepsRequestsInsideRoot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "isos")
	sibling := filepath.Join(base, "isos-old")
	for _, dir := range []string{filepath.Join(root, "ubuntu", "casper"), sibling} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(sibling, "private.iso"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	allowed := map[string]string{
		"ubuntu.iso":            filepath.Join(root, "ubuntu.iso"),
		"ubuntu/casper/vmlinuz": filepath.Join(root, "ubuntu", "casper", "vmlinuz"),
		"ubuntu/../ubuntu.iso":  filepath.Join(root, "ubuntu.iso"),
		"/ubuntu.iso":           filepath.Join(root, "ubuntu.iso"),
		"name with spaces.iso":  filepath.Join(root, "name with spaces.iso"),
		"":                      root,
		"ubuntu/casper/../../":  root,
		"isos-old/private.iso":  filepath.Join(root, "isos-old", "private.iso"),
		"..hidden/file":         filepath.Join(root, "..hidden", "file"),
	}
	for rel, want := range allowed {
		got, ok := pathWithin(root, rel)
		if !ok || got != want {
			t.Errorf("pathWithin(%q) = %q, %v; want %q, true", rel, got, ok, want)
		}
	}

	rejected := []string{
		"..",
		"../",
		"../isos-old/private.iso",
		"../isos-old",
		"ubuntu/../../isos-old/private.iso",
		"../../etc/passwd",
	}
	for _, rel := range rejected {
		if got, ok := pathWithin(root, rel); ok {
			t.Errorf("pathWithin(%q) = %q, true; want it rejected", rel, got)
		}
	}

	encoded := "%2e%2e/isos-old/private.iso"
	decoded, err := url.PathUnescape(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := pathWithin(root, decoded); ok {
		t.Errorf("pathWithin(%q) = %q, true; want it rejected", decoded, got)
	}
}

func TestPathWithinRelativeRoot(t *testing.T) {
	root := filepath.Join(".", "data", "isos")
	if got, ok := pathWithin(root, "../isos-old/private.iso"); ok {
		t.Errorf("pathWithin = %q, true; want it rejected", got)
	}
	got, ok := pathWithin(root, "debian.iso")
	if !ok || got != filepath.Join("data", "isos", "debian.iso") {
		t.Errorf("pathWithin = %q, %v", got, ok)
	}
}
