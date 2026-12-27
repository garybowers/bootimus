package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"bootimus/internal/auth"
	"bootimus/internal/models"
	"bootimus/internal/storage"
	"bootimus/internal/storage/storagetest"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func init() {
	viewerReadRoutes["/api/clients/menu-preview/request"] = true
}

type emulatorEnv struct {
	test    *testing.T
	server  *Server
	store   storage.Storage
	image   *models.Image
	handler http.Handler
	admin   string
	viewer  string
}

func newEmulatorEnv(test *testing.T, global bool, store storage.Storage) *emulatorEnv {
	test.Helper()
	manager, err := auth.NewManager(store, nil, nil)
	if err != nil {
		test.Fatal(err)
	}
	server := &Server{config: &Config{Storage: store, Auth: manager, DataDir: test.TempDir(), ServerAddr: "192.0.2.10", HTTPPort: 8080, AdminPort: 8443, AdminTLS: AdminTLSConfig{Enabled: true}}}
	if err := server.prepareAdminTLS(); err != nil {
		test.Fatal(err)
	}
	mux := http.NewServeMux()
	server.setupAdminInterface(mux)
	test.Cleanup(server.audit.wait)
	if err := store.CreateClient(&models.Client{MACAddress: bootTestMAC, Enabled: true, ShowPublicImages: true}); err != nil {
		test.Fatal(err)
	}
	image := &models.Image{Name: "Protected image", Filename: "protected.iso", Enabled: true, Public: true, BootMethod: "kernel", BootPasswordRequired: true, BootPasswordHash: bootTestHash(test, "image&=%")}
	if err := store.CreateImage(image); err != nil {
		test.Fatal(err)
	}
	if global {
		theme, err := store.GetMenuTheme()
		if err != nil {
			test.Fatal(err)
		}
		theme.BootPasswordRequired, theme.BootPasswordHash = true, bootTestHash(test, "menu&=%")
		if err := store.UpdateMenuTheme(theme); err != nil {
			test.Fatal(err)
		}
	}
	for _, name := range []string{"operator", "viewer"} {
		if err := store.CreateUser(&models.User{Username: name, Enabled: true, IsAdmin: name == "operator", Source: models.UserSourceLocal}); err != nil {
			test.Fatal(err)
		}
	}
	admin, _ := manager.GenerateToken("operator", true)
	viewer, _ := manager.GenerateToken("viewer", false)
	return &emulatorEnv{test: test, server: server, store: store, image: image, handler: mux, admin: admin, viewer: viewer}
}

func (env *emulatorEnv) call(method, target, token, body string) (int, emulatedReply, string) {
	env.test.Helper()
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.RemoteAddr = "192.0.2.20:12345"
	recorder := httptest.NewRecorder()
	env.handler.ServeHTTP(recorder, request)
	env.server.audit.wait()
	var response struct {
		Data emulatedReply `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		env.test.Fatalf("decode %s: %v", recorder.Body.String(), err)
	}
	return recorder.Code, response.Data, recorder.Body.String()
}

func (env *emulatorEnv) post(target string, params map[string]string) emulatedReply {
	env.test.Helper()
	body, err := json.Marshal(map[string]interface{}{"url": target, "params": params})
	if err != nil {
		env.test.Fatal(err)
	}
	code, reply, raw := env.call(http.MethodPost, "https://192.0.2.10:8443/api/clients/menu-preview/request", env.admin, string(body))
	if code != http.StatusOK {
		env.test.Fatalf("emulated request: %d %s", code, raw)
	}
	return reply
}

func (env *emulatorEnv) get(token string, fields url.Values) (int, emulatedReply, string) {
	env.test.Helper()
	return env.call(http.MethodGet, "https://192.0.2.10:8443/api/clients/menu-preview/request?"+fields.Encode(), token, "")
}

func (env *emulatorEnv) authURL() string { return env.server.bootAuthenticationURL() }

func emulatorSession(test *testing.T, script string) string {
	test.Helper()
	match := regexp.MustCompile(`set bootimus_session ([0-9]+\.[a-f0-9]+)`).FindStringSubmatch(script)
	if len(match) != 2 {
		test.Fatalf("no session in %s", script)
	}
	return match[1]
}

func databaseDump(test *testing.T, dir string) map[string]string {
	test.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.db"))
	if err != nil || len(files) != 1 {
		test.Fatalf("database files: %v %v", files, err)
	}
	db, err := gorm.Open(sqlite.Open(files[0]), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		test.Fatal(err)
	}
	defer func() {
		if handle, err := db.DB(); err == nil {
			handle.Close()
		}
	}()
	var tables []string
	if err := db.Raw("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name").Scan(&tables).Error; err != nil {
		test.Fatal(err)
	}
	dump := map[string]string{}
	for _, table := range tables {
		var rows []map[string]interface{}
		if err := db.Raw("SELECT * FROM \"" + table + "\" ORDER BY rowid").Scan(&rows).Error; err != nil {
			test.Fatalf("read %s: %v", table, err)
		}
		dump[table] = fmt.Sprint(rows)
	}
	return dump
}

func TestEmulatorChecksMenuPassword(test *testing.T) {
	env := newEmulatorEnv(test, true, storagetest.New(test))
	wrong := env.post(env.authURL(), map[string]string{"action": "menu", "mac": bootTestMAC, "password": "nope"})
	if !wrong.Handled || wrong.Status != http.StatusForbidden || wrong.Script != "" {
		test.Fatalf("wrong menu password: %+v", wrong)
	}
	right := env.post(env.authURL(), map[string]string{"action": "menu", "mac": bootTestMAC, "password": "menu&=%"})
	if right.Status != http.StatusOK || !strings.Contains(right.Script, "Protected image") || !strings.Contains(right.Script, "item lock Lock network-boot menu") {
		test.Fatalf("right menu password: %+v", right)
	}
	session := emulatorSession(test, right.Script)
	fields := map[string]string{"action": "image", "mac": bootTestMAC, "image": strconvImage(env.image), "session": session}
	if form := env.post(env.authURL(), fields); !strings.Contains(form.Script, "form Image password") {
		test.Fatalf("image prompt missing: %+v", form)
	}
	fields["password"] = "wrong"
	if refused := env.post(env.authURL(), fields); refused.Status != http.StatusForbidden || refused.Script != "" {
		test.Fatalf("wrong image password: %+v", refused)
	}
	fields["password"] = "image&=%"
	if opened := env.post(env.authURL(), fields); opened.Status != http.StatusOK || !strings.Contains(opened.Script, "/boot/protected/vmlinuz") {
		test.Fatalf("right image password: %+v", opened)
	}
	real := bootAuthRequest(env.server, url.Values{"action": {"image"}, "mac": {bootTestMAC}, "image": {strconvImage(env.image)}, "session": {session}, "password": {"image&=%"}})
	if real.Code != http.StatusForbidden {
		test.Fatalf("an emulator session works on the real boot endpoint: %d", real.Code)
	}
}

func TestEmulatorMatchesRealAnswers(test *testing.T) {
	env := newEmulatorEnv(test, true, storagetest.New(test))
	session := regexp.MustCompile(`[0-9]{10}\.[a-f0-9]{64}`)
	for _, params := range []map[string]string{
		{"action": "menu", "password": "menu&=%"},
		{"action": "menu", "password": "wrong"},
		{"action": "menu", "password": ""},
		{"action": "image", "image": strconvImage(env.image)},
		{"action": "image", "image": "999"},
		{"action": "other"},
	} {
		fields := url.Values{"mac": {bootTestMAC}}
		emulated := map[string]string{"mac": bootTestMAC}
		for name, value := range params {
			fields.Set(name, value)
			emulated[name] = value
		}
		reply := env.post(env.authURL(), emulated)
		real := bootAuthRequest(env.server, fields)
		if reply.Status != real.Code {
			test.Errorf("%v: emulator answered %d, a client gets %d", params, reply.Status, real.Code)
		}
		if real.Code == http.StatusOK && session.ReplaceAllString(reply.Script, "S") != session.ReplaceAllString(real.Body.String(), "S") {
			test.Errorf("%v: emulator script differs from the client's", params)
		}
	}
}

func TestEmulatorImagePasswordAndLockedMenuException(test *testing.T) {
	for _, global := range []bool{false, true} {
		test.Run(fmt.Sprintf("global=%v", global), func(test *testing.T) {
			env := newEmulatorEnv(test, global, storagetest.New(test))
			env.image.BootMenuExempt = global
			if err := env.store.UpdateImage(env.image.Filename, env.image); err != nil {
				test.Fatal(err)
			}
			fields := url.Values{"url": {env.authURL()}, "action": {"image"}, "mac": {bootTestMAC}, "image": {strconvImage(env.image)}}
			if global {
				fields = url.Values{"url": {env.server.bootEndpoint("/boot-menu-image") + "?mac=" + bootTestMAC + "&image=" + strconvImage(env.image)}}
			}
			for _, token := range []string{env.admin, env.viewer} {
				code, form, raw := env.get(token, fields)
				if code != http.StatusOK || !strings.Contains(form.Script, "form Image password") || strings.Contains(form.Script, "kernel ") {
					test.Fatalf("prompt: %d %s", code, raw)
				}
			}
			params := map[string]string{"action": "image", "mac": bootTestMAC, "image": strconvImage(env.image), "session": "", "password": "wrong"}
			if refused := env.post(env.authURL(), params); refused.Status != http.StatusForbidden {
				test.Fatalf("wrong image password: %+v", refused)
			}
			params["password"] = "image&=%"
			if opened := env.post(env.authURL(), params); opened.Status != http.StatusOK || !strings.Contains(opened.Script, "kernel ") {
				test.Fatalf("right image password: %+v", opened)
			}
		})
	}
}

func TestEmulatorRefusesViewersAndPlainHTTP(test *testing.T) {
	env := newEmulatorEnv(test, true, storagetest.New(test))
	body := fmt.Sprintf(`{"url":%q,"params":{"action":"menu","mac":%q,"password":"menu&=%%"}}`, env.authURL(), bootTestMAC)
	if code, _, raw := env.call(http.MethodPost, "https://192.0.2.10:8443/api/clients/menu-preview/request", env.viewer, body); code != http.StatusForbidden || strings.Contains(raw, "script") {
		test.Fatalf("viewer tested a password: %d %s", code, raw)
	}
	for _, secret := range []string{"password", "session"} {
		if code, _, _ := env.get(env.admin, url.Values{"url": {env.authURL()}, "action": {"menu"}, "mac": {bootTestMAC}, secret: {"menu&=%"}}); code != http.StatusBadRequest {
			test.Fatalf("%s accepted in a query string: %d", secret, code)
		}
	}
	if code, _, _ := env.call(http.MethodPost, "http://192.0.2.10:8081/api/clients/menu-preview/request", env.admin, body); code != http.StatusBadRequest {
		test.Fatalf("password accepted over HTTP: %d", code)
	}
	if code, _, _ := env.call(http.MethodPost, "https://192.0.2.10:8443/api/clients/menu-preview/request", "nonsense", body); code != http.StatusUnauthorized {
		test.Fatalf("password tested without signing in: %d", code)
	}
}

func TestEmulatorRateLimitIsSeparate(test *testing.T) {
	env := newEmulatorEnv(test, true, storagetest.New(test))
	params := map[string]string{"action": "menu", "mac": bootTestMAC, "password": "wrong"}
	for attempt := 0; attempt < emulatorAttemptLimit; attempt++ {
		if reply := env.post(env.authURL(), params); reply.Status != http.StatusForbidden {
			test.Fatalf("attempt %d: %+v", attempt, reply)
		}
	}
	params["mac"], params["password"] = "52:54:00:12:34:57", "menu&=%"
	if reply := env.post(env.authURL(), params); reply.Status != http.StatusTooManyRequests || reply.Script != "" {
		test.Fatalf("rate limit missing: %+v", reply)
	}
	if len(env.server.bootAuth.attempts) != 0 {
		test.Fatal("emulator tests count against real clients")
	}
	if real := bootAuthRequest(env.server, url.Values{"action": {"menu"}, "mac": {bootTestMAC}, "password": {"menu&=%"}}); real.Code != http.StatusOK {
		test.Fatalf("emulator tests locked a real client out: %d", real.Code)
	}
}

func TestEmulatorNeverFetchesOtherURLs(test *testing.T) {
	env := newEmulatorEnv(test, false, storagetest.New(test))
	for _, target := range []string{
		"http://example.invalid/boot.ipxe",
		env.server.bootEndpoint("/inventory") + "?mac=" + bootTestMAC,
		env.server.bootEndpoint("/isos/protected.iso"),
		"https://192.0.2.99:8443/boot-auth",
		"?",
		"::",
	} {
		if reply := env.post(target, nil); reply.Handled || reply.Script != "" {
			test.Errorf("%s was answered: %+v", target, reply)
		}
	}
	if reply := env.post(env.server.bootEndpoint("/menu.ipxe")+"?mac="+bootTestMAC, nil); reply.Script != env.server.renderBootMenu(bootTestMAC, "", false).Script {
		test.Error("a chain back to the menu differs from the menu")
	}
	env.server.adminTLS = nil
	if reply := env.post("?", map[string]string{"action": "menu"}); reply.Handled {
		test.Error("an empty URL reached boot authentication without HTTPS")
	}
}

func TestEmulatorHasNoSideEffectsAndLeaksNothing(test *testing.T) {
	if storagetest.UsingPostgres() {
		test.Skip("the row comparison reads the SQLite file")
	}
	dir := test.TempDir()
	store, err := storage.NewSQLiteStore(dir)
	if err != nil {
		test.Fatal(err)
	}
	if err := store.AutoMigrate(); err != nil {
		test.Fatal(err)
	}
	test.Cleanup(func() { store.Close() })
	env := newEmulatorEnv(test, true, store)
	env.image.BootMenuExempt = true
	if err := store.UpdateImage(env.image.Filename, env.image); err != nil {
		test.Fatal(err)
	}
	if err := store.SetNextBootImage(bootTestMAC, env.image.Filename); err != nil {
		test.Fatal(err)
	}
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previous)
	before := databaseDump(test, dir)

	env.post(env.authURL(), map[string]string{"action": "menu", "mac": bootTestMAC, "password": "wrong-secret"})
	unlocked := env.post(env.authURL(), map[string]string{"action": "menu", "mac": bootTestMAC, "password": "menu&=%"})
	env.post(env.authURL(), map[string]string{"action": "image", "mac": bootTestMAC, "image": strconvImage(env.image), "session": emulatorSession(test, unlocked.Script), "password": "image&=%"})
	env.get(env.viewer, url.Values{"url": {env.server.bootEndpoint("/boot-menu-image") + "?mac=" + bootTestMAC + "&image=" + strconvImage(env.image)}})
	if reply := env.post(env.server.bootEndpoint("/boot-event")+"?mac="+bootTestMAC+"&image="+strconvImage(env.image), nil); reply.Script != "#!ipxe\n" {
		test.Fatalf("boot event: %+v", reply)
	}
	env.post(env.server.bootEndpoint("/menu.ipxe")+"?mac="+bootTestMAC, nil)

	after := databaseDump(test, dir)
	audit := after["audit_logs"]
	delete(before, "audit_logs")
	delete(after, "audit_logs")
	delete(before, "sqlite_sequence")
	delete(after, "sqlite_sequence")
	for table, rows := range after {
		if rows != before[table] {
			test.Errorf("table %s changed\nbefore %s\nafter  %s", table, before[table], rows)
		}
	}
	if !strings.Contains(audit, "/api/clients/menu-preview/request") {
		test.Error("password tests are missing from the audit log")
	}
	if !strings.Contains(logs.String(), "operator tested a boot password, answer 403") {
		test.Errorf("password test not logged: %s", logs.String())
	}
	theme, err := store.GetMenuTheme()
	if err != nil {
		test.Fatal(err)
	}
	for _, secret := range []string{"wrong-secret", "menu&=%", "image&=%", url.QueryEscape("menu&=%"), theme.BootPasswordHash, env.image.BootPasswordHash, emulatorSession(test, unlocked.Script)} {
		if strings.Contains(audit, secret) || strings.Contains(logs.String(), secret) {
			test.Errorf("secret %q reached the audit log or server log", secret)
		}
	}
	if strings.Contains(unlocked.Script, "menu&=%") || strings.Contains(unlocked.Script, theme.BootPasswordHash) {
		test.Error("the unlocked menu contains the password or its hash")
	}
}

func TestMenuPreviewDraftUsesUnsavedSettings(test *testing.T) {
	env := newAccessEnv(test)
	draft := url.QueryEscape(`{"title":"Draft title","menu_timeout":0,"default_menu_item":"reboot"}`)
	script := previewResponse(test, env, "/api/clients/menu-preview?draft="+draft).Script
	if !strings.Contains(script, "menu Draft title\n") || !strings.Contains(script, "choose --default reboot selected") {
		test.Errorf("draft not rendered:\n%s", script)
	}
	theme, err := env.store.GetMenuTheme()
	if err != nil {
		test.Fatal(err)
	}
	if theme.Title == "Draft title" || theme.MenuTimeout == 0 {
		test.Error("the draft was saved")
	}
	for _, invalid := range []string{`{"title":"a\nshell"}`, `{"locked_menu_timeout":-1}`, `nonsense`} {
		if code, _ := env.do(http.MethodGet, "/api/clients/menu-preview?draft="+url.QueryEscape(invalid), env.admin); code != http.StatusBadRequest {
			test.Errorf("draft %s: want 400, got %d", invalid, code)
		}
	}
}

func TestEmulatorLockedMenuDraft(test *testing.T) {
	env := newEmulatorEnv(test, true, storagetest.New(test))
	draft := &menuDraft{}
	if err := json.Unmarshal([]byte(`{"title":"Draft title","locked_menu_local_boot":true,"locked_menu_timeout":7}`), draft); err != nil {
		test.Fatal(err)
	}
	locked := env.server.renderBootMenuWithAccess(bootTestMAC, "", false, bootMenuAccess{draft: draft})
	if !strings.Contains(locked.Script, "choose --default local --timeout 7000 --retimeout 0 selected") {
		test.Errorf("locked menu ignores the draft:\n%s", locked.Script)
	}
	reply := env.server.emulateBootRequest(emulatedRequest{URL: env.authURL(), Params: map[string]string{"action": "menu", "mac": bootTestMAC, "password": "menu&=%"}, Draft: draft}, "operator", false)
	if !strings.Contains(reply.Script, "menu Draft title\n") {
		test.Errorf("unlocked menu ignores the draft: %+v", reply)
	}
}

func TestBootAnswersArePlainText(test *testing.T) {
	env := newEmulatorEnv(test, true, storagetest.New(test))
	exempt := &models.Image{Name: "Kiosk", Filename: "kiosk.iso", Enabled: true, Public: true, BootMenuExempt: true}
	if err := env.store.CreateImage(exempt); err != nil {
		test.Fatal(err)
	}
	caller := func() bootCaller { return bootCaller{address: "192.0.2.30", guard: &bootAuthentication{}} }
	menu := url.Values{"action": {"menu"}, "mac": {bootTestMAC}, "password": {"menu&=%"}}
	for name, answer := range map[string]func(http.ResponseWriter){
		"menu": func(w http.ResponseWriter) { env.server.answerBootAuthentication(w, menu, caller()) },
		"refused": func(w http.ResponseWriter) {
			env.server.answerBootAuthentication(w, url.Values{"mac": {"<b>"}}, caller())
		},
		"exempt image": func(w http.ResponseWriter) {
			env.server.answerBootMenuImage(w, url.Values{"mac": {bootTestMAC}, "image": {strconvImage(exempt)}}, caller())
		},
		"refused image": func(w http.ResponseWriter) { env.server.answerBootMenuImage(w, url.Values{"mac": {"<b>"}}, caller()) },
		"served image": func(w http.ResponseWriter) {
			env.server.serveBootMenuImage(w, bootTestMAC, exempt, bootMenuAccess{imageID: exempt.ID}, false)
		},
	} {
		test.Run(name, func(test *testing.T) {
			recorder := httptest.NewRecorder()
			answer(recorder)
			if got := recorder.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
				test.Errorf("Content-Type is %q", got)
			}
			if got := recorder.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				test.Errorf("X-Content-Type-Options is %q", got)
			}
			if recorder.Body.Len() == 0 {
				test.Error("no answer")
			}
		})
	}
}
