package server

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bootimus/internal/models"
)

func TestAnonymousBodiesAreLimited(t *testing.T) {
	read := func(trusted bool) error {
		var err error
		handler := limitAnonymousBodies(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			_, err = io.Copy(io.Discard, r.Body)
		}), func(*http.Request) bool { return trusted })
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("x", anonymousBodyLimit+1))))
		return err
	}
	if read(false) == nil {
		t.Error("a large anonymous body was accepted")
	}
	if err := read(true); err != nil {
		t.Errorf("a signed-in upload was refused: %v", err)
	}
}

func TestAdminHeaders(t *testing.T) {
	response := httptest.NewRecorder()
	adminHeaders(http.NotFoundHandler()).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	for name, want := range map[string]string{"X-Frame-Options": "DENY", "X-Content-Type-Options": "nosniff", "Content-Security-Policy": "frame-ancestors 'none'"} {
		if got := response.Header().Get(name); !strings.Contains(got, want) {
			t.Errorf("%s = %q", name, got)
		}
	}
}

func TestNewMachinesPerHour(t *testing.T) {
	limit, now := &machineLimit{}, time.Now()
	for range newMachinesPerWindow {
		if admitted, _ := limit.admit(now); !admitted {
			t.Fatal("refused too early")
		}
	}
	if admitted, first := limit.admit(now); admitted || !first {
		t.Fatalf("admitted = %v, first refusal = %v", admitted, first)
	}
	if admitted, first := limit.admit(now); admitted || first {
		t.Fatalf("admitted = %v, first refusal = %v", admitted, first)
	}
	if admitted, _ := limit.admit(now.Add(newMachineWindow)); !admitted {
		t.Fatal("the limit never ends")
	}
}

func TestMachineConfigKeepsTheApprovedHardware(t *testing.T) {
	srv, store := newTalosTestServer(t)
	mac := "aa:bb:cc:dd:ee:06"
	setupApprovedNode(t, store, mac, "uuid-real", "good-token")
	for range 60 {
		if err := store.SaveHardwareInventory(&models.HardwareInventory{MACAddress: mac, UUID: "uuid-forged"}); err != nil {
			t.Fatal(err)
		}
	}
	if rec := fetchMachineConfig(srv, mac, "uuid-forged", "good-token"); rec.Code != http.StatusForbidden {
		t.Errorf("a later inventory replaced the approved one: %d", rec.Code)
	}
	if rec := fetchMachineConfig(srv, mac, "uuid-real", "good-token"); rec.Code != http.StatusOK {
		t.Errorf("the approved machine was refused: %d", rec.Code)
	}
	history, err := store.GetHardwareInventoryHistory(mac, 200)
	if err != nil || len(history) > 51 {
		t.Errorf("history holds %d entries, %v", len(history), err)
	}
}

func TestServedFilesStayInTheirFolders(t *testing.T) {
	srv, store := newTalosTestServer(t)
	data := srv.config.DataDir
	srv.config.ISODir = filepath.Join(data, "isos")
	srv.config.BootDir = filepath.Join(data, "bootloaders")
	srv.activeSessions = &ActiveSessions{sessions: make(map[string]*ActiveSession)}
	secret := filepath.Join(data, "secret")
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(secret, "secret")
	image := &models.Image{Name: "demo", Filename: "demo.iso", Enabled: true, Public: true}
	if err := store.CreateImage(image); err != nil {
		t.Fatal(err)
	}
	for name, file := range map[string]*models.CustomFile{
		"files":           {Filename: "shared.sh", Public: true},
		"isos/demo/files": {Filename: "own.sh", ImageID: &image.ID},
	} {
		write(filepath.Join(data, name, file.Filename), "fine")
		if err := store.CreateCustomFile(file); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.CreateCustomFile(&models.CustomFile{Filename: "link.sh", Public: true}); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(data, "isos", "demo", "iso", "vmlinuz"), "fine")
	write(filepath.Join(data, "tools", "memtest", "memtest.efi"), "fine")
	for _, link := range []string{"isos/demo/iso/link", "tools/memtest/link", "files/link.sh"} {
		if err := os.Symlink(secret, filepath.Join(data, link)); err != nil {
			t.Fatal(err)
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.startHTTPServer(listener)
	t.Cleanup(func() { listener.Close() })
	get := func(path string) (int, string) {
		t.Helper()
		response, err := http.Get(fmt.Sprintf("http://%s%s", listener.Addr(), path))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		return response.StatusCode, string(body)
	}
	for _, path := range []string{"/boot/demo/iso/vmlinuz", "/tools/memtest/memtest.efi", "/files/shared.sh", "/files/own.sh"} {
		if code, body := get(path); code != http.StatusOK || body != "fine" {
			t.Errorf("%s answered %d %q", path, code, body)
		}
	}
	for _, path := range []string{"/boot/demo/iso/link", "/tools/memtest/link", "/files/link.sh", "/isos/demo/iso/link", "/isos/..%2fsecret", "/boot/..%2fsecret", "/tools/..%2fsecret", "/files/..%2fsecret"} {
		if code, body := get(path); code == http.StatusOK || strings.Contains(body, "secret") && !strings.Contains(path, "secret") {
			t.Errorf("%s answered %d %q", path, code, body)
		}
	}
}
