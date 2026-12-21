package admin

import (
	"archive/tar"
	"bytes"
	"crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bootimus/internal/storage"
	"bootimus/internal/storage/storagetest"
)

func changeDuringWalk(target string, change func()) func(fullPath, rel string, info os.FileInfo) bool {
	return func(fullPath, rel string, info os.FileInfo) bool {
		if fullPath == target {
			change()
		}
		return false
	}
}

func TestBackupTreeFailsWhenAFileShrinksWhileItIsRead(t *testing.T) {
	dataDir := t.TempDir()
	target := filepath.Join(dataDir, "files", "answer.xml")
	writeTestFile(t, target, strings.Repeat("x", 4096))

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	err := writeBackupTree(tw, dataDir, "", changeDuringWalk(target, func() {
		if err := os.Truncate(target, 16); err != nil {
			t.Fatal(err)
		}
	}))
	if err == nil {
		t.Fatal("the walk reported success for a file that lost most of its content")
	}
	if !strings.Contains(err.Error(), "answer.xml") {
		t.Fatalf("error does not name the file: %v", err)
	}
}

func TestBackupTreeKeepsTheOriginalLengthOfAFileThatGrowsWhileItIsRead(t *testing.T) {
	dataDir := t.TempDir()
	target := filepath.Join(dataDir, "files", "boot.log")
	original := strings.Repeat("a", 1000)
	writeTestFile(t, target, original)
	writeTestFile(t, filepath.Join(dataDir, "files", "note.txt"), "note")

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	err := writeBackupTree(tw, dataDir, "", changeDuringWalk(target, func() {
		f, err := os.OpenFile(target, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(strings.Repeat("b", 500)); err != nil {
			t.Fatal(err)
		}
	}))
	if err != nil {
		t.Fatalf("a file that grew during the walk failed the backup: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	found := map[string]string{}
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
		found[hdr.Name] = string(body)
	}
	if found["files/boot.log"] != original {
		t.Fatalf("files/boot.log holds %d bytes, want the %d it had when the walk reached it", len(found["files/boot.log"]), len(original))
	}
	if found["files/note.txt"] != "note" {
		t.Fatalf("the file after the grown one is missing or wrong: %q", found["files/note.txt"])
	}
}

func newBackupExportHandler(t *testing.T) (*Handler, string) {
	t.Helper()
	dataDir := t.TempDir()
	writeTestFile(t, filepath.Join(dataDir, "files", "note.txt"), "note")
	return &Handler{storage: storagetest.New(t), dataDir: dataDir, isoDir: filepath.Join(dataDir, "isos")}, dataDir
}

func TestExportBackupProducesARestorableArchive(t *testing.T) {
	h, _ := newBackupExportHandler(t)
	server := httptest.NewServer(http.HandlerFunc(h.ExportBackup))
	defer server.Close()

	res, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}
	archive, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("reading a successful export failed: %v", err)
	}
	summary, err := storage.StageRestore(t.TempDir(), bytes.NewReader(archive))
	if err != nil {
		t.Fatalf("a successful export was rejected by restore: %v", err)
	}
	if summary.FileCount != 2 {
		t.Fatalf("restore staged %d files, want the database and files/note.txt", summary.FileCount)
	}
}

func TestExportBackupAbortsTheResponseWhenTheExportFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("directory permissions do not stop root from reading")
	}
	h, dataDir := newBackupExportHandler(t)

	filler := make([]byte, 1<<20)
	if _, err := rand.Read(filler); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "a-filler.bin"), filler, 0o644); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(dataDir, "z-locked")
	writeTestFile(t, filepath.Join(locked, "secret.txt"), "secret")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })

	server := httptest.NewServer(http.HandlerFunc(h.ExportBackup))
	defer server.Close()

	res, err := http.Get(server.URL)
	if err != nil {
		return
	}
	defer res.Body.Close()
	partial, readErr := io.ReadAll(res.Body)
	if readErr == nil {
		t.Fatalf("a failed export was delivered as a complete response (%d bytes, status %d)", len(partial), res.StatusCode)
	}
	if len(partial) == 0 {
		t.Fatal("no data had been sent before the failure, so the test did not exercise a mid-stream abort")
	}
	if _, err := storage.StageRestore(t.TempDir(), bytes.NewReader(partial)); err == nil {
		t.Fatal("restore accepted the partial archive of a failed export")
	}
}
