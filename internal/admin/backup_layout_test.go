package admin

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"bootimus/internal/unattended"
)

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func backupFileNames(t *testing.T, dataDir, isoDir, bootDir string) map[string]string {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := writeBackupTree(tw, dataDir, "", backupSkipper(dataDir, isoDir, bootDir)); err != nil {
		t.Fatal(err)
	}
	if bootloadersOutsideDefault(dataDir, bootDir) {
		if err := writeBackupTree(tw, bootDir, "bootloaders", nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	tr := tar.NewReader(&buf)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if _, duplicate := files[hdr.Name]; duplicate {
			t.Fatalf("%s written twice", hdr.Name)
		}
		files[hdr.Name] = string(body)
	}
	return files
}

func sortedKeys(files map[string]string) []string {
	keys := make([]string, 0, len(files))
	for name := range files {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	return keys
}

func TestBackupDefaultLayout(t *testing.T) {
	dataDir := t.TempDir()
	writeTestFile(t, filepath.Join(dataDir, "isos", "big.iso"), "iso")
	writeTestFile(t, filepath.Join(dataDir, "tools", "memtest.efi"), "tool")
	writeTestFile(t, filepath.Join(dataDir, "bootimus.db"), "db")
	writeTestFile(t, filepath.Join(dataDir, "bootloaders", "custom", "ipxe.efi"), "efi")
	writeTestFile(t, filepath.Join(dataDir, "files", "note.txt"), "note")

	files := backupFileNames(t, dataDir, filepath.Join(dataDir, "isos"), filepath.Join(dataDir, "bootloaders"))
	want := []string{"bootloaders/custom/ipxe.efi", "files/note.txt"}
	if got := sortedKeys(files); !slices.Equal(got, want) {
		t.Fatalf("archive holds %v, want %v", got, want)
	}
}

func TestBackupSkipsRenamedISODirInsideDataDir(t *testing.T) {
	dataDir := t.TempDir()
	isoDir := filepath.Join(dataDir, "images")
	writeTestFile(t, filepath.Join(isoDir, "big.iso"), "iso")
	writeTestFile(t, filepath.Join(dataDir, "files", "note.txt"), "note")

	files := backupFileNames(t, dataDir, isoDir, filepath.Join(dataDir, "bootloaders"))
	if got := sortedKeys(files); !slices.Equal(got, []string{"files/note.txt"}) {
		t.Fatalf("archive holds %v", got)
	}
}

func TestBackupArchivesRelocatedBootloadersUnderOneName(t *testing.T) {
	dataDir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "loaders")
	writeTestFile(t, filepath.Join(outside, "custom", "ipxe.efi"), "current")
	writeTestFile(t, filepath.Join(dataDir, "bootloaders", "stale", "ipxe.efi"), "stale")
	writeTestFile(t, filepath.Join(dataDir, "files", "note.txt"), "note")

	files := backupFileNames(t, dataDir, filepath.Join(dataDir, "isos"), outside)
	want := []string{"bootloaders/custom/ipxe.efi", "files/note.txt"}
	if got := sortedKeys(files); !slices.Equal(got, want) {
		t.Fatalf("archive holds %v, want %v", got, want)
	}
	if files["bootloaders/custom/ipxe.efi"] != "current" {
		t.Fatalf("archived the wrong bootloader set: %q", files["bootloaders/custom/ipxe.efi"])
	}

	renamed := filepath.Join(dataDir, "loaders")
	writeTestFile(t, filepath.Join(renamed, "inside", "ipxe.efi"), "inside")
	files = backupFileNames(t, dataDir, filepath.Join(dataDir, "isos"), renamed)
	want = []string{"bootloaders/inside/ipxe.efi", "files/note.txt"}
	if got := sortedKeys(files); !slices.Equal(got, want) {
		t.Fatalf("archive holds %v, want %v", got, want)
	}
}

func TestBackupLeavesOutTheSecretsKey(t *testing.T) {
	dataDir := t.TempDir()
	writeTestFile(t, filepath.Join(dataDir, unattended.KeyFile), "key")
	writeTestFile(t, filepath.Join(dataDir, "autoinstall", "ubuntu", "lab.yaml"), "x")
	for name := range backupFileNames(t, dataDir, filepath.Join(dataDir, "isos"), filepath.Join(dataDir, "bootloaders")) {
		if strings.Contains(name, unattended.KeyFile) {
			t.Errorf("the backup holds the key that protects Windows passwords: %s", name)
		}
	}
}
