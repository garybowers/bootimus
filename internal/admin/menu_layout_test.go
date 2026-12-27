package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bootimus/internal/models"
	"bootimus/internal/storage"
	"bootimus/internal/storage/storagetest"
)

type layoutReply struct {
	Success bool       `json:"success"`
	Error   string     `json:"error"`
	Data    layoutView `json:"data"`
}

func layoutCall(test *testing.T, handler *Handler, method, body string) (int, layoutReply) {
	test.Helper()
	response := httptest.NewRecorder()
	handler.MenuLayout(response, httptest.NewRequest(method, "/api/boot-menu/layout", strings.NewReader(body)))
	var reply layoutReply
	if err := json.Unmarshal(response.Body.Bytes(), &reply); err != nil {
		test.Fatal(err)
	}
	return response.Code, reply
}

func groupCall(call http.HandlerFunc, method string, id uint, body string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	call(response, httptest.NewRequest(method, fmt.Sprintf("/api/groups?id=%d", id), strings.NewReader(body)))
	return response
}

func viewKeys(view layoutView, menu uint) string {
	for _, candidate := range view.Menus {
		if candidate.ID == menu {
			var keys []string
			for _, entry := range candidate.Entries {
				keys = append(keys, entry.Key)
			}
			return strings.Join(keys, " ")
		}
	}
	return "missing"
}

func newLayoutHandler(test *testing.T) (*Handler, storage.Storage) {
	test.Helper()
	store := storagetest.New(test)
	for _, err := range []error{
		store.CreateImageGroup(&models.ImageGroup{Name: "Outer", Enabled: true}),
		store.CreateImage(&models.Image{Name: "A", Filename: "a.iso", Enabled: true}),
		store.CreateImage(&models.Image{Name: "B", Filename: "b.iso", Enabled: true}),
		store.SaveBootTool(&models.BootTool{Name: "memtest", DisplayName: "Memtest", Enabled: true, Downloaded: true}),
	} {
		if err != nil {
			test.Fatal(err)
		}
	}
	return &Handler{storage: store}, store
}

func TestMenuLayoutMovesEntries(test *testing.T) {
	handler, store := newLayoutHandler(test)
	status, reply := layoutCall(test, handler, http.MethodGet, "")
	if status != http.StatusOK || viewKeys(reply.Data, 0) != "heading:Tools: tools heading:Groups: group:1 heading:Images: image:a.iso image:b.iso heading:Options: local shell reboot" || reply.Data.Menus[0].Arranged {
		test.Fatalf("automatic layout: %d %q", status, viewKeys(reply.Data, 0))
	}
	if reply.Data.Menus[0].Entries[3].State != "empty" {
		test.Error("an empty submenu is not marked")
	}

	revision := reply.Data.Revision
	status, reply = layoutCall(test, handler, http.MethodPut, `{"revision":"`+revision+`","menus":[{"id":1,"entries":["image:b.iso","tool:memtest","back"]}]}`)
	if status != http.StatusOK || viewKeys(reply.Data, 1) != "image:b.iso tool:memtest back" || strings.Contains(viewKeys(reply.Data, 0), "b.iso") || strings.Contains(viewKeys(reply.Data, 0), " tools ") {
		test.Fatalf("move into a submenu: %d %s %+v", status, reply.Error, reply.Data)
	}
	image, _ := store.GetImage("b.iso")
	if image.GroupID == nil || *image.GroupID != 1 || !image.MenuPlaced {
		test.Fatal("the image did not change group")
	}

	status, _ = layoutCall(test, handler, http.MethodPut, `{"revision":"`+revision+`","menus":[{"id":0,"entries":["local"]}]}`)
	if status != http.StatusConflict {
		test.Errorf("stale update: %d", status)
	}

	status, reply = layoutCall(test, handler, http.MethodPut, `{"menus":[{"id":0,"entries":["image:b.iso","tool:memtest","group:1","image:a.iso","local"]}]}`)
	if status != http.StatusOK || viewKeys(reply.Data, 0) != "image:b.iso tool:memtest group:1 image:a.iso local" || viewKeys(reply.Data, 1) != "back" {
		test.Fatalf("move to the top level: %d %s %+v", status, reply.Error, reply.Data)
	}
	if image, _ = store.GetImage("b.iso"); image.GroupID != nil {
		test.Fatal("the image is still in the submenu")
	}

	status, reply = layoutCall(test, handler, http.MethodPut, `{"menus":[{"id":0,"entries":null}]}`)
	if status != http.StatusOK || reply.Data.Menus[0].Arranged {
		test.Fatalf("reset: %d %+v", status, reply.Data)
	}
}

func TestMenuLayoutRefusesInvalidUpdates(test *testing.T) {
	handler, store := newLayoutHandler(test)
	parent := uint(1)
	if err := store.CreateImageGroup(&models.ImageGroup{Name: "Inner", Enabled: true, ParentID: &parent}); err != nil {
		test.Fatal(err)
	}
	if err := store.CreateImageGroup(&models.ImageGroup{Name: "Inner", Enabled: true}); err != nil {
		test.Fatal(err)
	}
	_, before := layoutCall(test, handler, http.MethodGet, "")
	for body, want := range map[string]int{
		`nonsense`:                          400,
		`{"menus":[]}`:                      400,
		`{"menus":[{"id":9,"entries":[]}]}`: 409,
		`{"menus":[{"id":0},{"id":0}]}`:     400,
		`{"menus":[{"id":0,"entries":["image:gone.iso"]}]}`:                                 409,
		`{"menus":[{"id":0,"entries":["group:9"]}]}`:                                        409,
		`{"menus":[{"id":0,"entries":["tool:gone"]}]}`:                                      409,
		`{"menus":[{"id":0,"entries":["back"]}]}`:                                           400,
		`{"menus":[{"id":0,"entries":["local","local"]}]}`:                                  400,
		`{"menus":[{"id":0,"entries":["image:a.iso"]},{"id":1,"entries":["image:a.iso"]}]}`: 400,
		`{"menus":[{"id":1,"entries":["group:1"]}]}`:                                        400,
		`{"menus":[{"id":2,"entries":["group:1"]}]}`:                                        400,
		`{"menus":[{"id":0,"entries":["group:2"]}]}`:                                        409,
		`{"menus":[{"id":0,"entries":["heading:a\nb"]}]}`:                                   400,
	} {
		if status, reply := layoutCall(test, handler, http.MethodPut, body); status != want || reply.Error == "" {
			test.Errorf("%s: %d %q, want %d", body, status, reply.Error, want)
		}
	}
	if _, after := layoutCall(test, handler, http.MethodGet, ""); after.Data.Revision != before.Data.Revision {
		test.Error("a refused update changed the menu")
	}
	if status, _ := layoutCall(test, handler, http.MethodDelete, ""); status != http.StatusMethodNotAllowed {
		test.Errorf("DELETE: %d", status)
	}
}

func TestImageGroupUpdatesAreValidated(test *testing.T) {
	handler, store := newLayoutHandler(test)
	if created := groupCall(handler.CreateImageGroup, http.MethodPost, 0, `{"name":" Inner ","parent_id":1,"menu_entries":["local"]}`); created.Code != http.StatusOK {
		test.Fatal(created.Body)
	}
	inner, err := store.GetImageGroup(2)
	if err != nil || inner.Name != "Inner" || len(inner.MenuEntries) != 0 {
		test.Fatalf("created %+v %v", inner, err)
	}
	if _, reply := layoutCall(test, handler, http.MethodPut, `{"menus":[{"id":2,"entries":["shell","back"]}]}`); reply.Error != "" {
		test.Fatal(reply.Error)
	}
	for body, want := range map[string]int{
		`{"name":"  "}`:                   400,
		`{"name":"a\nb"}`:                 400,
		`{"parent_id":2}`:                 400,
		`{"parent_id":77}`:                400,
		`{"name":"Inner","parent_id":1}`:  200,
		`{"description":"for the bench"}`: 200,
		`{"enabled":false}`:               200,
	} {
		if response := groupCall(handler.UpdateImageGroup, http.MethodPut, 2, body); response.Code != want {
			test.Errorf("%s: %d %s", body, response.Code, response.Body)
		}
	}
	if response := groupCall(handler.UpdateImageGroup, http.MethodPut, 1, `{"parent_id":2}`); response.Code != http.StatusBadRequest {
		test.Errorf("a loop was accepted: %d", response.Code)
	}
	if response := groupCall(handler.CreateImageGroup, http.MethodPost, 0, `{"name":"Inner","parent_id":1}`); response.Code != http.StatusConflict {
		test.Errorf("a duplicate name was accepted: %d", response.Code)
	}
	updated, err := store.GetImageGroup(2)
	if err != nil || updated.Name != "Inner" || updated.Description != "for the bench" || updated.Enabled || updated.ParentID == nil || !updated.CreatedAt.Equal(inner.CreatedAt) || len(updated.MenuEntries) != 2 {
		test.Fatalf("a partial update lost fields: %+v %v", updated, err)
	}
}

func TestThemeUpdateKeepsMenuLayout(test *testing.T) {
	handler, store := newLayoutHandler(test)
	if _, reply := layoutCall(test, handler, http.MethodPut, `{"menus":[{"id":0,"entries":["reboot","local"]}]}`); reply.Error != "" {
		test.Fatal(reply.Error)
	}
	response := httptest.NewRecorder()
	handler.UpdateMenuTheme(response, httptest.NewRequest(http.MethodPut, "/api/theme", strings.NewReader(`{"title":"New","menu_entries":["shell"]}`)))
	theme, err := store.GetMenuTheme()
	if err != nil || response.Code != http.StatusOK || theme.Title != "New" || strings.Join(theme.MenuEntries, " ") != "reboot local" {
		test.Fatalf("theme update: %d %+v %v", response.Code, theme, err)
	}
}
