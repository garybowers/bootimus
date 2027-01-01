package extractor

import (
	"archive/tar"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kdomanski/iso9660"
)

func TestExtractTree(t *testing.T) {
	files := map[string]string{
		"sysresccd/boot/x86_64/vmlinuz":       "kernel-data",
		"sysresccd/boot/x86_64/sysresccd.img": "initrd-data",
		"top.txt":                             "hello",
	}

	writer, err := iso9660.NewWriter()
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	defer writer.Cleanup()
	for path, content := range files {
		if err := writer.AddFile(strings.NewReader(content), path); err != nil {
			t.Fatalf("AddFile(%s): %v", path, err)
		}
	}

	isoPath := filepath.Join(t.TempDir(), "test.iso")
	isoFile, err := os.Create(isoPath)
	if err != nil {
		t.Fatalf("create iso: %v", err)
	}
	if err := writer.WriteTo(isoFile, "TEST"); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	if err := isoFile.Close(); err != nil {
		t.Fatalf("close iso: %v", err)
	}

	destDir := t.TempDir()
	if err := ExtractTree(t.Context(), isoPath, destDir); err != nil {
		t.Fatalf("ExtractTree: %v", err)
	}

	for path, content := range files {
		data, err := os.ReadFile(filepath.Join(destDir, path))
		if err != nil {
			t.Fatalf("expected %s to be extracted: %v", path, err)
		}
		if string(data) != content {
			t.Errorf("%s content = %q, want %q", path, data, content)
		}
	}
}

func TestExtractTreeDropsLinksThatLeaveTheImage(t *testing.T) {
	if _, err := exec.LookPath("bsdtar"); err != nil {
		t.Skip("bsdtar is not installed")
	}
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	isoPath := filepath.Join(t.TempDir(), "evil.iso")
	isoFile, err := os.Create(isoPath)
	if err != nil {
		t.Fatal(err)
	}
	archive := tar.NewWriter(isoFile)
	for _, header := range []*tar.Header{
		{Name: "casper/vmlinuz", Typeflag: tar.TypeSymlink, Linkname: secret, Mode: 0o777},
		{Name: "casper/initrd", Typeflag: tar.TypeReg, Size: 6, Mode: 0o644},
		{Name: "ubuntu", Typeflag: tar.TypeSymlink, Linkname: ".", Mode: 0o777},
	} {
		if err := archive.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if header.Typeflag == tar.TypeReg {
			archive.Write([]byte("initrd"))
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	isoFile.Close()

	destDir := t.TempDir()
	if err := ExtractTree(t.Context(), isoPath, destDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(destDir, "casper", "vmlinuz")); !os.IsNotExist(err) {
		t.Errorf("the link to a file on the server was kept: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(destDir, "ubuntu", "casper", "initrd")); err != nil || string(data) != "initrd" {
		t.Errorf("a link inside the image should be kept: %q, %v", data, err)
	}

	extract, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if files, err := extract.extractViaBsdtar(isoPath); err == nil {
		t.Errorf("a linked kernel was accepted: %+v", files)
	}
}
