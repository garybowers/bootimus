package checksums

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseChecksumsHandlesGNUAndBSDFormats(t *testing.T) {
	input := strings.Join([]string{
		"# comment",
		"e7b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90  ubuntu-24.04.4-desktop-amd64.iso",
		"f7b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f91 *ubuntu-24.04.4-live-server-amd64.iso",
		"SHA256 (debian-13.5.0-amd64-netinst.iso) = A7B2C3D4E5F60718293A4B5C6D7E8F90A1B2C3D4E5F60718293A4B5C6D7E8F92",
		"not a checksum line",
		"abcd  short.iso",
	}, "\n")
	sums := ParseChecksums(strings.NewReader(input))
	if len(sums) != 3 {
		t.Fatalf("parsed %d entries, want 3: %v", len(sums), sums)
	}
	if sums["ubuntu-24.04.4-live-server-amd64.iso"] != "f7b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f91" {
		t.Fatalf("binary-mode entry not parsed: %v", sums)
	}
	if sums["debian-13.5.0-amd64-netinst.iso"] != "a7b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f92" {
		t.Fatalf("BSD entry not parsed or not lower-cased: %v", sums)
	}
	if _, ok := LookupChecksum(sums, "UBUNTU-24.04.4-DESKTOP-AMD64.ISO"); !ok {
		t.Fatal("lookup should be case-insensitive")
	}
}

func TestNormaliseSHA256RejectsBadInput(t *testing.T) {
	if _, err := NormaliseSHA256("abc"); err == nil {
		t.Fatal("short checksum accepted")
	}
	if _, err := NormaliseSHA256(strings.Repeat("g", 64)); err == nil {
		t.Fatal("non-hex checksum accepted")
	}
	got, err := NormaliseSHA256("  " + strings.Repeat("AB", 32) + "\n")
	if err != nil || got != strings.Repeat("ab", 32) {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestChecksumURLFor(t *testing.T) {
	iso := "https://releases.ubuntu.com/24.04.4/ubuntu-24.04.4-desktop-amd64.iso?x=1"
	cases := map[string]string{
		"":                             "",
		"SHA256SUMS":                   "https://releases.ubuntu.com/24.04.4/SHA256SUMS",
		"/other/SHA256SUMS":            "https://releases.ubuntu.com/other/SHA256SUMS",
		"https://example.org/sums.txt": "https://example.org/sums.txt",
	}
	for in, want := range cases {
		if got := ChecksumURLFor(iso, in); got != want {
			t.Errorf("ChecksumURLFor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDiscoverChecksumTriesCandidatesInOrder(t *testing.T) {
	sum := strings.Repeat("1a", 32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dl/sha256sum.txt":
			w.Write([]byte(sum + "  thing-1.0.iso\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	got, source, err := DiscoverChecksum(context.Background(), srv.URL+"/dl/thing-1.0.iso", "thing-1.0.iso")
	if err != nil || got != sum {
		t.Fatalf("got %q from %q, err %v", got, source, err)
	}
	if !strings.HasSuffix(source, "/dl/sha256sum.txt") {
		t.Fatalf("unexpected source %q", source)
	}
	if _, _, err := DiscoverChecksum(context.Background(), srv.URL+"/dl/other.iso", "other.iso"); !errors.Is(err, ErrChecksumNotFound) {
		t.Fatalf("expected ErrChecksumNotFound, got %v", err)
	}
}

func TestFetchChecksumAtMatchesTheWholePath(t *testing.T) {
	right, wrong := strings.Repeat("1a", 32), strings.Repeat("2b", 32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/SHA256SUMS" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(wrong + "  ./netboot/gtk/netboot.tar.gz\n" + right + "  ./netboot/netboot.tar.gz\n" + wrong + "  ./other/netboot.tar.gz\n"))
	}))
	defer srv.Close()
	got, err := FetchChecksumAt(context.Background(), srv.URL+"/SHA256SUMS", "netboot/netboot.tar.gz")
	if err != nil || got != right {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := FetchChecksumAt(context.Background(), srv.URL+"/SHA256SUMS", "netboot.tar.gz"); !IsChecksumMissing(err) {
		t.Fatalf("a file that is not listed: %v", err)
	}
	if _, err := FetchChecksumAt(context.Background(), srv.URL+"/missing", "netboot/netboot.tar.gz"); !IsChecksumMissing(err) {
		t.Fatalf("a missing checksum file: %v", err)
	}
}
