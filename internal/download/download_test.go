package download

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func serve(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	origin := httptest.NewServer(handler)
	t.Cleanup(origin.Close)
	return origin.URL + "/file.iso"
}

func requireEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		t.Errorf("%s was left behind", entry.Name())
	}
}

func TestToFileSavesAndHashesTheBody(t *testing.T) {
	body := strings.Repeat("payload", 100000)
	address := serve(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) })
	path := WorkFile(t.TempDir())
	var done, total int64
	result, err := ToFile(t.Context(), address, path, Options{Progress: func(d, n int64) { done, total = d, n }})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(body))
	if result.Bytes != int64(len(body)) || result.SHA256 != hex.EncodeToString(sum[:]) {
		t.Errorf("result = %+v", result)
	}
	if done != int64(len(body)) || total > done {
		t.Errorf("progress = %d of %d", done, total)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != body {
		t.Errorf("saved %d bytes, %v", len(got), err)
	}
}

func TestToFileRejectsAShortBody(t *testing.T) {
	address := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.Write([]byte("short"))
	})
	dir := t.TempDir()
	_, err := ToFile(t.Context(), address, WorkFile(dir), Options{})
	if !errors.Is(err, ErrIncomplete) || !strings.Contains(err.Error(), "5 of 1000 bytes") {
		t.Fatalf("err = %v", err)
	}
	requireEmpty(t, dir)
}

func TestToFileGivesUpWhenTheServerStalls(t *testing.T) {
	stalls := map[string]http.HandlerFunc{
		"before the headers": func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
		"in the body": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "1000")
			w.Write([]byte("start"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		},
	}
	for name, handler := range stalls {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			_, err := ToFile(t.Context(), serve(t, handler), WorkFile(dir), Options{StallTimeout: 100 * time.Millisecond})
			if !errors.Is(err, ErrStalled) {
				t.Fatalf("err = %v", err)
			}
			requireEmpty(t, dir)
		})
	}
}

func TestToFileStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	address := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.Write([]byte("start"))
		w.(http.Flusher).Flush()
		cancel()
		<-r.Context().Done()
	})
	dir := t.TempDir()
	if _, err := ToFile(ctx, address, WorkFile(dir), Options{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	requireEmpty(t, dir)
}

func TestToFileChecksFreeSpaceFirst(t *testing.T) {
	address := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "4611686018427387904")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	dir := t.TempDir()
	if _, err := ToFile(t.Context(), address, WorkFile(dir), Options{}); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("err = %v", err)
	}
	requireEmpty(t, dir)
}

func TestToFileErrorsLeaveOutTheAddress(t *testing.T) {
	address := serve(t, func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	secret := strings.Replace(address, "http://", "http://user:hunter2@", 1) + "?token=hunter2"
	_, err := ToFile(t.Context(), secret, WorkFile(t.TempDir()), Options{})
	var status *StatusError
	if !errors.As(err, &status) || status.Code != http.StatusNotFound {
		t.Fatalf("err = %v", err)
	}
	_, err = ToFile(t.Context(), "http://user:hunter2@127.0.0.1:1/file.iso?token=hunter2", WorkFile(t.TempDir()), Options{})
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("err = %v", err)
	}
}

func TestCommitNeverReplacesAFile(t *testing.T) {
	dir := t.TempDir()
	work, destination := WorkFile(dir), filepath.Join(dir, "mine.iso")
	for path, content := range map[string]string{work: "new", destination: "mine"} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := Commit(work, destination); !errors.Is(err, ErrExists) {
		t.Fatalf("err = %v", err)
	}
	if got, _ := os.ReadFile(destination); string(got) != "mine" {
		t.Fatalf("the existing file now holds %q", got)
	}
	if err := os.Remove(destination); err != nil {
		t.Fatal(err)
	}
	if err := Commit(work, destination); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(destination); string(got) != "new" {
		t.Fatalf("the committed file holds %q", got)
	}
	if _, err := os.Stat(work); !os.IsNotExist(err) {
		t.Fatal("the work file is still there")
	}
}

func TestRemoveLeftoversOnlyTouchesOldWorkFiles(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-48 * time.Hour)
	stale, fresh := WorkFile(dir), WorkFile(dir)
	keep := []string{fresh}
	for _, name := range []string{"ubuntu.iso", "mine.iso.partial", ".bootimus-notes.partial", ".bootimus-0011223344556677.iso"} {
		keep = append(keep, filepath.Join(dir, name))
	}
	for _, path := range append([]string{stale}, keep...) {
		if err := os.WriteFile(path, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
		if path != fresh {
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	RemoveLeftovers(dir, 24*time.Hour)
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("the old work file is still there")
	}
	for _, path := range keep {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s was removed", filepath.Base(path))
		}
	}
}

func TestToFileLimitsWhatItAccepts(t *testing.T) {
	for name, test := range map[string]struct {
		length, body string
		options      Options
		want         error
	}{
		"announced size": {"100", strings.Repeat("a", 100), Options{Limit: 99}, ErrTooLarge},
		"real size":      {"", strings.Repeat("a", 5000), Options{Limit: 4999}, ErrTooLarge},
		"web page":       {"", "\n<!DOCTYPE html><title>Log in</title>", Options{RefuseHTML: true}, ErrWebPage},
		"allowed":        {"", strings.Repeat("a", 5000), Options{Limit: 5000, RefuseHTML: true}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			address := serve(t, func(w http.ResponseWriter, r *http.Request) {
				if test.length != "" {
					w.Header().Set("Content-Length", test.length)
				} else {
					w.(http.Flusher).Flush()
				}
				w.Write([]byte(test.body))
			})
			dir := t.TempDir()
			if _, err := ToFile(t.Context(), address, WorkFile(dir), test.options); !errors.Is(err, test.want) {
				t.Fatalf("err = %v, want %v", err, test.want)
			}
			if test.want != nil {
				requireEmpty(t, dir)
			}
		})
	}
}

func TestSafeRedirect(t *testing.T) {
	request := func(address string) *http.Request {
		r, err := http.NewRequest(http.MethodGet, address, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Referer", "https://factory.lan/secret?token=hunter2")
		return r
	}
	for _, test := range []struct {
		from, to string
		allowed  bool
	}{
		{"https://factory.lan/a", "https://cdn.example/b", true},
		{"http://factory.lan/a", "https://cdn.example/b", true},
		{"http://factory.lan/a", "http://cdn.example/b", true},
		{"https://factory.lan/a", "http://cdn.example/b", false},
		{"https://factory.lan/a", "ftp://cdn.example/b", false},
	} {
		next := request(test.to)
		if err := SafeRedirect(next, []*http.Request{request(test.from)}); (err == nil) != test.allowed {
			t.Errorf("%s to %s: %v", test.from, test.to, err)
		} else if err == nil && next.Header.Get("Referer") != "" {
			t.Errorf("%s to %s passes the Referer on", test.from, test.to)
		}
	}
	if err := SafeRedirect(request("https://a/"), make([]*http.Request, maxRedirects)); err == nil {
		t.Error("redirects without end were followed")
	}
	same, other := request("https://factory.lan/b"), request("https://cdn.example/b")
	from := []*http.Request{request("https://user:pw@factory.lan/a")}
	if SafeRedirect(same, from) != nil || same.URL.User == nil || SafeRedirect(other, from) != nil || other.URL.User != nil {
		t.Errorf("login after the redirect: %v, %v", same.URL.User, other.URL.User)
	}
}
