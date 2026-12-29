package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bootimus/internal/diskimage"
	"bootimus/internal/models"
)

const lockedNextBootLine = "chain --autofree http://192.0.2.10:8080/boot-menu-image?mac=02%3A00%3A00%3A00%3A00%3A01&next=1 ||\n:start\n"

func lockedNextBootRequest(server *Server, mac string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	server.handleBootMenuImage(response, httptest.NewRequest(http.MethodGet, "/boot-menu-image?mac="+mac+"&next=1", nil))
	return response
}

func TestLockedMenuFollowsNextBoot(test *testing.T) {
	server, store, _ := newBootAuthServer(test, true)
	image := &models.Image{Name: "Rescue", Filename: "rescue.iso", Enabled: true, Public: true, BootMethod: "kernel"}
	if err := store.CreateImage(image); err != nil {
		test.Fatal(err)
	}
	if script := server.renderBootMenu(bootTestMAC, "", true).Script; strings.Contains(script, "next=1") {
		test.Fatal("the locked menu asks for a next boot that is not set")
	}
	if response := lockedNextBootRequest(server, bootTestMAC); response.Code != http.StatusForbidden {
		test.Fatalf("nothing is scheduled, got %d", response.Code)
	}
	if err := store.SetNextBootImage(bootTestMAC, image.Filename); err != nil {
		test.Fatal(err)
	}
	rendered := server.renderBootMenu(bootTestMAC, "", true)
	if rendered.Kind != "locked" || !strings.Contains(rendered.Script, strings.Replace(lockedNextBootLine, "02%3A00%3A00%3A00%3A00%3A01", strings.ReplaceAll(bootTestMAC, ":", "%3A"), 1)) {
		test.Fatalf("the locked menu does not follow next boot:\n%s", rendered.Script)
	}
	if response := lockedNextBootRequest(server, "02:00:00:00:00:99"); response.Code != http.StatusForbidden {
		test.Fatal("another client can use this client's next boot")
	}
	response := lockedNextBootRequest(server, bootTestMAC)
	body := response.Body.String()
	if response.Code != http.StatusOK || !strings.Contains(body, "/boot/rescue/vmlinuz") {
		test.Fatalf("next boot did not start: %d %s", response.Code, body)
	}
	for _, forbidden := range []string{"Protected image", "item ", "shell", "set bootimus_session"} {
		if strings.Contains(body, forbidden) {
			test.Errorf("next boot opens the rest of the menu: %q", forbidden)
		}
	}
	client, err := store.GetClient(bootTestMAC)
	if err != nil || client.NextBootImage != "" {
		test.Fatal("next boot was not used up")
	}
	if response := lockedNextBootRequest(server, bootTestMAC); response.Code != http.StatusForbidden {
		test.Fatal("next boot can be used twice")
	}
	if response := lockedImageRequest(server, image); response.Code != http.StatusForbidden {
		test.Fatal("the image stays open after its next boot")
	}
}

func TestLockedMenuKeepsGuardedNextBoots(test *testing.T) {
	server, store, protected := newBootAuthServer(test, true)
	hidden := &models.Image{Name: "Hidden", Filename: "hidden.iso", Enabled: true, BootMethod: "kernel"}
	disabled := &models.Image{Name: "Disabled", Filename: "disabled.iso", Enabled: true, Public: true, BootMethod: "kernel"}
	for _, image := range []*models.Image{hidden, disabled} {
		if err := store.CreateImage(image); err != nil {
			test.Fatal(err)
		}
	}
	disabled.Enabled = false
	if err := store.UpdateImage(disabled.Filename, disabled); err != nil {
		test.Fatal(err)
	}
	target := &models.SANTarget{Name: "Disk", URI: "iscsi:192.0.2.30::::iqn.2026-12.test:disk", CHAPUsername: "user", CHAPPassword: "storage-secret"}
	if err := store.CreateSANTarget(target); err != nil {
		test.Fatal(err)
	}
	for name, action := range map[string]string{"image password": protected.Filename, "not visible": hidden.Filename, "disabled": disabled.Filename, "missing": "missing.iso", "SAN": fmt.Sprintf("san:%d", target.ID)} {
		test.Run(name, func(test *testing.T) {
			if err := store.SetNextBootImage(bootTestMAC, action); err != nil {
				test.Fatal(err)
			}
			if script := server.renderBootMenu(bootTestMAC, "", true).Script; strings.Contains(script, "next=1") || strings.Contains(script, "storage-secret") {
				test.Fatal("the locked menu starts a guarded action")
			}
			if response := lockedNextBootRequest(server, bootTestMAC); response.Code != http.StatusForbidden {
				test.Fatalf("guarded action answered %d", response.Code)
			}
			client, err := store.GetClient(bootTestMAC)
			if err != nil || client.NextBootImage != action {
				test.Fatal("the pending action was lost")
			}
		})
	}
}

func TestLockedMenuRunsDiskImagingJob(test *testing.T) {
	server, manager, client := newDiskImagingServer(test)
	server.config.AdminPort, server.config.AdminTLS = 8443, AdminTLSConfig{Enabled: true}
	if err := server.prepareAdminTLS(); err != nil {
		test.Fatal(err)
	}
	theme, err := server.config.Storage.GetMenuTheme()
	if err != nil {
		test.Fatal(err)
	}
	theme.BootPasswordRequired, theme.BootPasswordHash = true, bootTestHash(test, "menu&=%")
	if err := server.config.Storage.UpdateMenuTheme(theme); err != nil {
		test.Fatal(err)
	}
	if response := lockedNextBootRequest(server, client.MACAddress); response.Code != http.StatusForbidden {
		test.Fatal("no job is pending")
	}
	if _, err := manager.Capture(diskimage.CaptureRequest{MAC: client.MACAddress, Name: "lab-gold", Disk: "sda"}); err != nil {
		test.Fatal(err)
	}
	rendered := server.renderBootMenu(client.MACAddress, "", true)
	if rendered.Kind != "locked" || !strings.Contains(rendered.Script, "next=1") || strings.Contains(rendered.Script, "clonezilla") {
		test.Fatalf("the locked menu does not start the job:\n%s", rendered.Script)
	}
	body := lockedNextBootRequest(server, client.MACAddress).Body.String()
	if !strings.HasPrefix(body, "#!ipxe\n\ngoto diskimaging\n") || !strings.Contains(body, "/tools/clonezilla/live/vmlinuz") || !strings.HasSuffix(body, "exit\n") {
		test.Fatalf("job did not start:\n%s", body)
	}
	for _, forbidden := range []string{"item ", "shell", ":start"} {
		if strings.Contains(body, forbidden) {
			test.Errorf("the job opens the rest of the menu: %q", forbidden)
		}
	}
}
