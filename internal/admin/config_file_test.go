package admin

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bootimus/internal/autoinstall"
	"bootimus/internal/configfile"
	"bootimus/internal/models"
	"bootimus/internal/storage/storagetest"
	"bootimus/internal/unattended"
)

func configHandler(t *testing.T) *Handler {
	t.Helper()
	library, err := autoinstall.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &Handler{storage: storagetest.New(t), autoInstallLib: library, isoDir: t.TempDir(), bootDir: t.TempDir(), vault: unattended.NewVault(t.TempDir())}
}

func uploadConfig(t *testing.T, handler http.HandlerFunc, query, text string) (int, configfile.Result, map[string]json.RawMessage) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("config", configfile.Filename)
	if err != nil {
		t.Fatal(err)
	}
	part.Write([]byte(text))
	form.Close()
	request := httptest.NewRequest(http.MethodPost, "/api/config/import"+query, &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	recorder := httptest.NewRecorder()
	handler(recorder, request)
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &raw); err != nil {
		t.Fatalf("%v: %s", err, recorder.Body)
	}
	var result configfile.Result
	if recorder.Code == http.StatusOK {
		if err := json.Unmarshal(raw["data"], &result); err != nil {
			t.Fatal(err)
		}
	}
	return recorder.Code, result, raw
}

func TestConfigurationExportDownload(t *testing.T) {
	h := configHandler(t)
	if err := h.autoInstallLib.Write("debian", "web.cfg", "file-secret"); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]bool{"": false, "?auto_install=true": true} {
		recorder := httptest.NewRecorder()
		h.ExportConfiguration(recorder, httptest.NewRequest(http.MethodGet, "/api/config/export"+query, nil))
		if recorder.Code != http.StatusOK || !strings.Contains(recorder.Header().Get("Content-Disposition"), `filename="bootimus-export.yaml"`) {
			t.Errorf("export%s = %d %v", query, recorder.Code, recorder.Header())
		}
		if got := strings.Contains(recorder.Body.String(), "file-secret"); got != want {
			t.Errorf("export%s contains the auto-install file = %v, want %v", query, got, want)
		}
	}
}

func TestConfigurationImport(t *testing.T) {
	h := configHandler(t)
	reloaded := 0
	h.SchedulerReload = func() error { reloaded++; return nil }
	if err := h.storage.CreateClientGroup(&models.ClientGroup{Name: "Old", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	text := "version: 1\nclient_groups:\n  - name: Lab\n"

	status, preview, _ := uploadConfig(t, h.PreviewConfigurationImport, "?prune=true", text)
	if status != http.StatusOK || preview.Applied || preview.Count(configfile.ActionAdd) != 1 || preview.Count(configfile.ActionDelete) != 1 {
		t.Fatalf("preview = %d %+v", status, preview)
	}
	if _, err := h.storage.GetClientGroupByName("Lab"); err == nil || reloaded != 0 {
		t.Error("the preview changed the server")
	}

	status, applied, _ := uploadConfig(t, h.ImportConfiguration, "?revision="+preview.Revision, text)
	if status != http.StatusOK || !applied.Applied || len(applied.Extra) != 1 || reloaded != 1 {
		t.Fatalf("import = %d %+v, reloaded %d times", status, applied, reloaded)
	}
	if _, err := h.storage.GetClientGroupByName("Old"); err != nil {
		t.Error("a group was deleted without asking")
	}

	if status, _, _ := uploadConfig(t, h.ImportConfiguration, "?prune=true&revision="+preview.Revision, text); status != http.StatusConflict {
		t.Errorf("import with an old revision = %d, want 409", status)
	}
	status, _, raw := uploadConfig(t, h.PreviewConfigurationImport, "", "version: 1\nclients:\n  - mac: nonsense\n")
	if status != http.StatusUnprocessableEntity || !strings.Contains(string(raw["data"]), `"item":"clients/nonsense"`) {
		t.Errorf("a wrong file = %d %s", status, raw["data"])
	}
	status, _, raw = uploadConfig(t, h.PreviewConfigurationImport, "", "hello")
	if status != http.StatusUnprocessableEntity || !strings.Contains(string(raw["data"]), "problems") {
		t.Errorf("not a configuration file = %d %s", status, raw["data"])
	}
}
