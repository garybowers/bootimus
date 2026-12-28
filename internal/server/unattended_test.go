package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bootimus/internal/models"
	"bootimus/internal/unattended"
)

const (
	orderMAC   = "aa:bb:cc:dd:ee:61"
	orderImage = "debian.iso"
	orderKey   = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGPKSBJm3gwfEc7jkWKOZT3KCHCXLe1sQTXEUmHyjhcl lab"
)

type orderEnv struct {
	*accessEnv
	t       *testing.T
	profile uint
}

func newOrderEnv(t *testing.T) *orderEnv {
	t.Helper()
	env := &orderEnv{accessEnv: newAccessEnv(t), t: t}
	for _, image := range []*models.Image{
		{Name: "Debian", Filename: orderImage, Enabled: true, Public: true, BootMethod: "kernel", Distro: "debian"},
		{Name: "Windows", Filename: "win.iso", Enabled: true, Public: true, BootMethod: "kernel", Distro: "windows"},
		{Name: "Netinst", Filename: "netinst.iso", Enabled: true, Public: true, BootMethod: "kernel", Distro: "debian", NetbootRequired: true},
	} {
		if err := env.store.CreateImage(image); err != nil {
			t.Fatal(err)
		}
	}
	createClient(t, env.accessEnv, &models.Client{MACAddress: orderMAC, Name: "Web 01", Enabled: true, ShowPublicImages: true, Static: true})
	env.profile = env.create("", map[string]any{"name": "web", "image_filename": orderImage, "setup": setupBody()})
	return env
}

func setupBody() map[string]any {
	return map[string]any{
		"system": "linux", "language": "en_GB", "keyboard": "gb", "timezone": "Europe/London",
		"accounts": []map[string]any{{"username": "ops", "admin": true, "ssh_keys": []string{orderKey}, "password": "hunter2-secret"}},
	}
}

func (e *orderEnv) call(method, path string, body, into any) (int, string) {
	e.t.Helper()
	code, text := e.doJSON(method, path, e.admin, body)
	if into != nil && code < 300 {
		response := struct {
			Data any `json:"data"`
		}{into}
		if err := json.Unmarshal([]byte(text), &response); err != nil {
			e.t.Fatal(err)
		}
	}
	return code, text
}

func (e *orderEnv) create(query string, body map[string]any) uint {
	e.t.Helper()
	var created struct {
		ID uint `json:"id"`
	}
	if code, text := e.call(http.MethodPost, "/api/deployment-profiles"+query, body, &created); code != http.StatusCreated {
		e.t.Fatalf("create profile: %d %s", code, text)
	}
	return created.ID
}

func (e *orderEnv) order(body map[string]any) uint {
	e.t.Helper()
	var results []struct {
		ID uint `json:"id"`
	}
	if code, text := e.call(http.MethodPost, "/api/installs/order", body, &results); code != http.StatusOK || len(results) != 1 {
		e.t.Fatalf("order: %d %s", code, text)
	}
	return results[0].ID
}

func (e *orderEnv) boot() string {
	return e.server.renderBootMenu(orderMAC, "10.0.0.9:1", true).Script
}

func (e *orderEnv) fetch(document string) (int, string) {
	recorder := httptest.NewRecorder()
	e.server.handleAutoInstallScript(recorder, httptest.NewRequest(http.MethodGet, "/autoinstall/"+orderImage+"/mac/"+orderMAC+"/"+document, nil))
	return recorder.Code, recorder.Body.String()
}

func (e *orderEnv) state(id uint) *models.InstallRecord {
	e.t.Helper()
	record, err := e.store.GetInstallRecord(id)
	if err != nil {
		e.t.Fatal(err)
	}
	return record
}

func TestOrderedInstallRunsOnce(t *testing.T) {
	env := newOrderEnv(t)
	if code, body := env.fetch(unattended.DocumentFinal); code == http.StatusOK && strings.Contains(body, "$6$") {
		t.Fatal("accounts are served without an install")
	}
	if strings.Contains(env.boot(), "bootimus_install") {
		t.Fatal("a profile alone must not install")
	}
	id := env.order(map[string]any{"clients": []string{orderMAC}, "profile_id": env.profile})

	script := env.boot()
	for _, want := range []string{"choose --default bootimus_install", "url=http://10.0.0.1:8080/autoinstall/debian.iso?mac=" + orderMAC} {
		if !strings.Contains(script, want) {
			t.Errorf("install boot lacks %q:\n%s", want, script)
		}
	}
	image, _ := env.store.GetImage(orderImage)
	client, _ := env.store.GetClient(orderMAC)
	env.server.noteImageBoot(orderMAC, image, client)
	if state := env.state(id).State; state != models.InstallStateBooted {
		t.Fatalf("after the boot: %s", state)
	}
	if code, body := env.fetch(""); code != http.StatusOK || !strings.Contains(body, "web-01") || strings.Contains(body, "$6$") {
		t.Fatalf("answer file: %d\n%s", code, body)
	}
	if state := env.state(id).State; state != models.InstallStateInstalling {
		t.Fatalf("after the answer file: %s", state)
	}
	if code, body := env.fetch(unattended.DocumentFinal); code != http.StatusOK || !strings.Contains(body, "$6$") {
		t.Fatalf("accounts: %d", code)
	}
	if code, _ := env.fetch("other.sh"); code != http.StatusNotFound {
		t.Errorf("an unknown document = %d", code)
	}
	if script = env.boot(); !strings.Contains(script, "choose --default bootimus_disk") || strings.Contains(script, "bootimus_install") {
		t.Errorf("a machine that never reports back must boot its disk:\n%s", script)
	}
	if code, body := env.call(http.MethodPost, "/api/installs/order", map[string]any{"clients": []string{orderMAC}, "profile_id": env.profile}, nil); code != http.StatusBadRequest {
		t.Errorf("a second order during an install = %d %s", code, body)
	}

	recorder := httptest.NewRecorder()
	env.server.handleInstallCallback(recorder, httptest.NewRequest(http.MethodGet, "/install/callback?token="+env.state(id).Token, nil))
	if state := env.state(id).State; recorder.Code != http.StatusOK || state != models.InstallStateCompleted {
		t.Fatalf("callback: %d, %s", recorder.Code, state)
	}
	if code, body := env.fetch(unattended.DocumentFinal); code == http.StatusOK && strings.Contains(body, "$6$") {
		t.Error("accounts are still served after the install")
	}
	if script = env.boot(); !strings.Contains(script, "choose --default localboot") && !strings.Contains(script, "--default local") {
		t.Errorf("an installed machine must default to its disk:\n%s", script)
	}
	if second := env.order(map[string]any{"clients": []string{orderMAC}, "profile_id": env.profile}); second == id || !strings.Contains(env.boot(), "bootimus_install") {
		t.Error("a new order must install again")
	}
}

func TestFirstBootInstallHappensOnce(t *testing.T) {
	env := newOrderEnv(t)
	profile, _ := env.store.GetDeploymentProfile(env.profile)
	profile.FirstBootAction = models.FirstBootActionInstall
	if err := env.store.UpdateDeploymentProfile(env.profile, profile); err != nil {
		t.Fatal(err)
	}
	client, _ := env.store.GetClient(orderMAC)
	client.ProfileID = &env.profile
	if err := env.store.UpdateClient(orderMAC, client); err != nil {
		t.Fatal(err)
	}
	env.server.renderBootMenu(orderMAC, "", false)
	if count, _ := env.store.CountInstallOrders(orderMAC, env.profile); count != 0 {
		t.Fatal("a preview must not order an install")
	}
	if !strings.Contains(env.boot(), "bootimus_install") {
		t.Fatal("the first boot must install")
	}
	order, err := env.store.LatestInstallOrder(orderMAC)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := env.call(http.MethodPost, fmt.Sprintf("/api/installs/cancel?id=%d", order.ID), nil, nil); code != http.StatusOK {
		t.Fatalf("cancel: %d %s", code, body)
	}
	if strings.Contains(env.boot(), "bootimus_install") {
		t.Error("a cancelled first-boot install must not come back")
	}
}

func TestForgottenOrderExpires(t *testing.T) {
	env := newOrderEnv(t)
	record := &models.InstallRecord{
		MACAddress: orderMAC, ImageFilename: orderImage, ImageName: "Debian", Token: "old", State: models.InstallStateWaiting,
		BootedAt: time.Now(), Ordered: true, ProfileID: &env.profile, CreatedAt: time.Now().Add(-unattended.OrderLifetime - time.Hour),
	}
	if err := env.store.PlaceInstallOrder(record); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(env.boot(), "bootimus_install") {
		t.Error("an old order must not erase a machine")
	}
	if code, body := env.fetch(unattended.DocumentFinal); code == http.StatusOK && strings.Contains(body, "$6$") {
		t.Error("an old order still serves accounts")
	}
	env.server.sweepStaleInstalls()
	if state := env.state(record.ID).State; state != models.InstallStateFailed {
		t.Errorf("old order = %s", state)
	}
}

func TestOrdersAreCheckedFirst(t *testing.T) {
	env := newOrderEnv(t)
	empty := env.create("", map[string]any{"name": "empty"})
	for name, tc := range map[string]struct {
		body map[string]any
		want string
	}{
		"nobody":         {map[string]any{"profile_id": env.profile}, "at least one machine"},
		"unknown client": {map[string]any{"clients": []string{"00:00:00:00:00:01"}, "profile_id": env.profile}, "not a known client"},
		"no profile":     {map[string]any{"clients": []string{orderMAC}}, "choose an image"},
		"nothing to do":  {map[string]any{"clients": []string{orderMAC}, "profile_id": empty, "image_filename": orderImage}, "nothing says how"},
		"wrong system":   {map[string]any{"clients": []string{orderMAC}, "profile_id": env.profile, "image_filename": "win.iso"}, "Patch SMB"},
		"netboot files":  {map[string]any{"clients": []string{orderMAC}, "profile_id": env.profile, "image_filename": "netinst.iso"}, "network boot files"},
		"bad disk":       {map[string]any{"clients": []string{orderMAC}, "profile_id": env.profile, "disk": "sda;reboot"}, "device path"},
		"bad hostname":   {map[string]any{"clients": []string{orderMAC}, "profile_id": env.profile, "hostname": "a b"}, "hostname"},
		"bad start":      {map[string]any{"clients": []string{orderMAC}, "profile_id": env.profile, "start": "soon"}, "now or wait"},
		"shared name":    {map[string]any{"clients": []string{orderMAC, "aa:bb:cc:dd:ee:62"}, "profile_id": env.profile, "hostname": "one"}, "one machine"},
	} {
		if code, body := env.call(http.MethodPost, "/api/installs/order", tc.body, nil); code != http.StatusBadRequest || !strings.Contains(body, tc.want) {
			t.Errorf("%s = %d %s, want one about %q", name, code, body, tc.want)
		}
	}
	if order, _ := env.store.LatestInstallOrder(orderMAC); order != nil {
		t.Errorf("a refused order was kept: %+v", order)
	}
}

func TestProfileSecretsStayOnTheServer(t *testing.T) {
	env := newOrderEnv(t)
	copied := env.create(fmt.Sprintf("?copy_from=%d", env.profile), map[string]any{"name": "web copy", "setup": map[string]any{
		"system": "linux", "language": "en_GB", "keyboard": "gb", "timezone": "Europe/London",
		"accounts": []map[string]any{{"username": "ops", "admin": true, "has_password": true}},
	}})
	original, _ := env.store.GetDeploymentProfile(env.profile)
	duplicate, _ := env.store.GetDeploymentProfile(copied)
	hash := original.Setup.Accounts[0].PasswordHash
	if hash == "" || duplicate.Setup.Accounts[0].PasswordHash != hash {
		t.Error("a duplicate must keep the saved password")
	}
	for _, token := range []string{env.admin, env.viewer} {
		_, body := env.do(http.MethodGet, "/api/deployment-profiles", token)
		if strings.Contains(body, "$6$") || strings.Contains(body, "hunter2") {
			t.Errorf("the profile list shows a password:\n%s", body)
		}
		if shown := strings.Contains(body, "ssh-ed25519"); shown != (token == env.admin) {
			t.Errorf("install settings shown = %v for admin = %v", shown, token == env.admin)
		}
	}
	var preview struct {
		Content string `json:"content"`
	}
	if code, body := env.call(http.MethodPost, "/api/deployment-profiles/preview", map[string]any{"setup": setupBody(), "image_filename": orderImage, "mac": orderMAC}, &preview); code != http.StatusOK {
		t.Fatalf("preview: %d %s", code, body)
	}
	if !strings.Contains(preview.Content, "web-01") || strings.Contains(preview.Content, "$6$") || strings.Contains(preview.Content, "hunter2") {
		t.Errorf("preview:\n%s", preview.Content)
	}
	if code, body := env.call(http.MethodPost, "/api/deployment-profiles", map[string]any{"name": "mixed", "image_filename": "win.iso", "setup": setupBody()}, nil); code != http.StatusBadRequest {
		t.Errorf("Linux settings for a Windows image = %d %s", code, body)
	}
}

func TestInstallsShowUpAsJobs(t *testing.T) {
	env := newOrderEnv(t)
	id := env.order(map[string]any{"clients": []string{orderMAC}, "profile_id": env.profile})
	find := func() (state, stage string, cancellable bool) {
		t.Helper()
		manager := env.server.jobs
		list, err := manager.List()
		if err != nil {
			t.Fatal(err)
		}
		for _, job := range list {
			if job.Kind == "install" {
				if job.Source != "Web 01" || job.Title != "Debian" {
					t.Errorf("job = %+v", job)
				}
				return job.State, job.Stage, job.CanCancel
			}
		}
		t.Fatal("the install is not in the job list")
		return
	}
	if state, stage, cancellable := find(); state != "queued" || stage != "waiting_for_client" || !cancellable {
		t.Errorf("waiting install = %s, %s, %v", state, stage, cancellable)
	}
	env.fetch("")
	if state, stage, _ := find(); state != "running" || stage != "installing" {
		t.Errorf("running install = %s, %s", state, stage)
	}
	env.server.finishInstall(env.state(id), models.InstallStateFailed, "no disk was found", "")
	if state, _, cancellable := find(); state != "failed" || cancellable {
		t.Errorf("failed install = %s, %v", state, cancellable)
	}
	if code, body := env.call(http.MethodPost, fmt.Sprintf("/api/installs/cancel?id=%d", id), nil, nil); code != http.StatusConflict {
		t.Errorf("cancelling a finished install = %d %s", code, body)
	}
}

func TestUbuntuInstallsOverNFS(t *testing.T) {
	env := newOrderEnv(t)
	if err := env.store.CreateImage(&models.Image{Name: "Ubuntu", Filename: "ubuntu.iso", Enabled: true, BootMethod: "nfs", Distro: "ubuntu"}); err != nil {
		t.Fatal(err)
	}
	env.order(map[string]any{"clients": []string{orderMAC}, "profile_id": env.profile, "image_filename": "ubuntu.iso"})
	script := env.boot()
	if !strings.Contains(script, "root=/dev/nfs") || !strings.Contains(script, "autoinstall ds=nocloud-net;s=http://10.0.0.1:8080/autoinstall/ubuntu.iso/mac/"+orderMAC+"/") {
		t.Errorf("low-memory boot lacks the install settings:\n%s", script)
	}
}
