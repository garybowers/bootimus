package server

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bootimus/internal/autoinstall"
	"bootimus/internal/models"
)

type builtFile struct {
	Content   string           `json:"content"`
	State     string           `json:"state"`
	Edited    bool             `json:"edited"`
	Secrets   string           `json:"secrets"`
	Extension string           `json:"extension"`
	Setup     map[string]any   `json:"setup"`
	Conflicts []map[string]any `json:"conflicts"`
}

func newAnswerFileEnv(t *testing.T) *orderEnv {
	t.Helper()
	env := newOrderEnv(t)
	library, err := autoinstall.New(env.server.config.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	env.server.autoInstallLib = library
	for _, distro := range []string{"debian", "windows"} {
		if err := env.store.SaveDistroProfile(&models.DistroProfile{ProfileID: distro, DisplayName: distro}); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	env.server.setupAdminInterface(mux)
	env.handler = mux
	return env
}

func TestAnswerFileIsBuiltEditedAndReopened(t *testing.T) {
	env := newAnswerFileEnv(t)
	var built builtFile
	if code, text := env.call(http.MethodPost, "/api/autoinstall-files/build", map[string]any{"setup": setupBody(), "image_filename": orderImage}, &built); code != http.StatusOK {
		t.Fatalf("build: %d %s", code, text)
	}
	if built.Secrets != "hashed" || built.Extension != ".cfg" || built.Edited || !strings.Contains(built.Content, "$6$") || strings.Contains(built.Content, "hunter2-secret") {
		t.Fatalf("secrets %q, extension %q, edited %v:\n%s", built.Secrets, built.Extension, built.Edited, built.Content)
	}
	if raw, err := base64.StdEncoding.DecodeString(built.State); err != nil || strings.Contains(string(raw), "timezone") {
		t.Errorf("the state can be read: %v", err)
	}
	edited := strings.Replace(built.Content, "d-i pkgsel/upgrade select full-upgrade", "d-i pkgsel/upgrade select none", 1)
	save := map[string]any{"distro": "debian", "filename": "web.txt", "content": edited, "state": built.State}
	if code, _ := env.call(http.MethodPost, "/api/autoinstall-files/save", save, nil); code != http.StatusBadRequest {
		t.Errorf("a name with the wrong ending gave %d", code)
	}
	save["filename"] = "web.cfg"
	if code, text := env.call(http.MethodPost, "/api/autoinstall-files/save", save, nil); code != http.StatusOK {
		t.Fatalf("save: %d %s", code, text)
	}
	var opened builtFile
	_, text := env.call(http.MethodGet, "/api/autoinstall-files/get?distro=debian&filename=web.cfg", nil, &opened)
	if !opened.Edited || opened.Content != edited || opened.Setup["timezone"] != "Europe/London" || strings.Contains(text, "password_hash") {
		t.Fatalf("reopened: %s", text)
	}
	opened.Setup["timezone"] = "Europe/Paris"
	var rebuilt builtFile
	if code, text := env.call(http.MethodPost, "/api/autoinstall-files/build", map[string]any{"setup": opened.Setup, "image_filename": orderImage, "content": opened.Content, "state": opened.State}, &rebuilt); code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", code, text)
	}
	if !strings.Contains(rebuilt.Content, "d-i time/zone string Europe/Paris") || !strings.Contains(rebuilt.Content, "upgrade select none") || len(rebuilt.Conflicts) != 0 || !strings.Contains(rebuilt.Content, "$6$") {
		t.Errorf("the hand edit, password or new setting was lost: %v\n%s", rebuilt.Conflicts, rebuilt.Content)
	}
	var files []map[string]any
	env.call(http.MethodGet, "/api/autoinstall-files", nil, &files)
	if len(files) != 1 || files[0]["settings"] != true || files[0]["secrets"] != "hashed" {
		t.Errorf("listed as %v", files)
	}

	profile := env.create("", map[string]any{"name": "file", "image_filename": orderImage, "auto_install_file": "debian/web.cfg"})
	env.order(map[string]any{"clients": []string{orderMAC}, "profile_id": profile})
	recorder := httptest.NewRecorder()
	env.server.handleAutoInstallScript(recorder, httptest.NewRequest(http.MethodGet, "/autoinstall/"+orderImage+"?mac="+orderMAC, nil))
	served := recorder.Body.String()
	if !strings.Contains(served, "d-i netcfg/hostname string web-01\n") || !strings.Contains(served, "/install/callback?token=") || strings.Contains(served, "{{") {
		t.Errorf("served with %d:\n%s", recorder.Code, served)
	}
	if code, _ := env.call(http.MethodDelete, "/api/autoinstall-files/delete?distro=debian&filename=web.cfg", nil, nil); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
	if settings, _ := env.server.autoInstallLib.ReadSettings("debian", "web.cfg"); settings.State != "" {
		t.Error("the settings outlived the file")
	}
}

func TestWindowsAnswerFileWarnsAboutPasswords(t *testing.T) {
	env := newAnswerFileEnv(t)
	body := setupBody()
	body["system"] = "windows"
	for firmware, want := range map[string]string{"uefi": "<Type>EFI</Type>", "bios": "<Active>true</Active>"} {
		var built builtFile
		if code, text := env.call(http.MethodPost, "/api/autoinstall-files/build", map[string]any{"setup": body, "image_filename": "win.iso", "firmware": firmware}, &built); code != http.StatusOK {
			t.Fatalf("%s: %d %s", firmware, code, text)
		}
		if built.Secrets != "passwords" || !strings.Contains(built.Content, want) {
			t.Errorf("%s: secrets %q, content lacks %s", firmware, built.Secrets, want)
		}
	}
}
