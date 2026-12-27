package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bootimus/internal/storage/storagetest"
)

func newDownloadTestServer(t *testing.T, body []byte, sumsPath string) *httptest.Server {
	t.Helper()
	sum := sha256.Sum256(body)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/test.iso"):
			w.Write(body)
		case sumsPath != "" && r.URL.Path == sumsPath:
			w.Write([]byte(hex.EncodeToString(sum[:]) + "  test.iso\n"))
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestDownloadRemovesFileOnChecksumMismatch(t *testing.T) {
	srv := newDownloadTestServer(t, []byte("iso payload"), "")
	defer srv.Close()
	h := newJobsHandler(t, storagetest.New(t))
	p := h.finishDownload(t, imageDownload{URL: srv.URL + "/pub/test.iso", Filename: "test.iso", SHA256: strings.Repeat("0", 64)})
	if p.Status != "error" || p.Verification != "mismatch" || !strings.Contains(p.Error, "mismatch") {
		t.Fatalf("progress = %+v", p)
	}
	if entries, err := os.ReadDir(h.isoDir); err != nil || len(entries) != 0 {
		t.Fatalf("mismatched download was not removed: %v, %v", entries, err)
	}
}

func TestDownloadVerifiesAgainstDiscoveredChecksumFile(t *testing.T) {
	body := []byte("another iso payload")
	srv := newDownloadTestServer(t, body, "/pub/SHA256SUMS")
	defer srv.Close()
	h := newJobsHandler(t, storagetest.New(t))
	p := h.finishDownload(t, imageDownload{URL: srv.URL + "/pub/test.iso", Filename: "test.iso", CatalogueID: "demo"})
	if p.Status != "completed" || p.Verification != "verified" {
		t.Fatalf("progress = %+v", p)
	}
	sum := sha256.Sum256(body)
	if p.Checksum != hex.EncodeToString(sum[:]) {
		t.Fatalf("checksum = %q", p.Checksum)
	}
	if got, err := os.ReadFile(filepath.Join(h.isoDir, "test.iso")); err != nil || string(got) != string(body) {
		t.Fatalf("file content wrong: %v", err)
	}
}

func TestDownloadWithoutChecksumIsUnverified(t *testing.T) {
	srv := newDownloadTestServer(t, []byte("plain"), "")
	defer srv.Close()
	h := newJobsHandler(t, storagetest.New(t))
	p := h.finishDownload(t, imageDownload{URL: srv.URL + "/plain/test.iso", Filename: "test.iso"})
	if p.Status != "completed" || p.Verification != "unverified" {
		t.Fatalf("progress = %+v", p)
	}
}
