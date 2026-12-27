package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"bootimus/internal/auth"
	"bootimus/internal/models"
)

const emulatorAttemptLimit = 20

type menuDraft struct {
	Title               *string `json:"title"`
	MenuTimeout         *int    `json:"menu_timeout"`
	DefaultMenuItem     *string `json:"default_menu_item"`
	LockedMenuLocalBoot *bool   `json:"locked_menu_local_boot"`
	LockedMenuTimeout   *int    `json:"locked_menu_timeout"`
}

func (draft *menuDraft) validate() error {
	if draft == nil {
		return nil
	}
	if draft.Title != nil && strings.ContainsAny(*draft.Title, "\r\n") {
		return fmt.Errorf("menu title must be a single line")
	}
	if draft.LockedMenuTimeout != nil && (*draft.LockedMenuTimeout < 0 || *draft.LockedMenuTimeout > 86400) {
		return fmt.Errorf("locked menu timeout must be between 0 and 86400 seconds")
	}
	return nil
}

func (draft *menuDraft) apply(theme *models.MenuTheme) {
	if draft == nil {
		return
	}
	if draft.Title != nil {
		theme.Title = *draft.Title
	}
	if draft.MenuTimeout != nil {
		theme.MenuTimeout = *draft.MenuTimeout
	}
	if draft.DefaultMenuItem != nil {
		theme.DefaultMenuItem = *draft.DefaultMenuItem
	}
	if draft.LockedMenuLocalBoot != nil {
		theme.LockedMenuLocalBoot = *draft.LockedMenuLocalBoot
	}
	if draft.LockedMenuTimeout != nil {
		theme.LockedMenuTimeout = *draft.LockedMenuTimeout
	}
}

func parseMenuDraft(raw string) (*menuDraft, error) {
	if raw == "" {
		return nil, nil
	}
	draft := &menuDraft{}
	if err := json.Unmarshal([]byte(raw), draft); err != nil {
		return nil, fmt.Errorf("parse draft: %w", err)
	}
	return draft, draft.validate()
}

func (s *Server) menuTheme(draft *menuDraft) (*models.MenuTheme, error) {
	theme, err := s.config.Storage.GetMenuTheme()
	if err != nil {
		return nil, err
	}
	draft.apply(theme)
	return theme, nil
}

func (s *Server) handleMenuPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	draft, err := parseMenuDraft(r.URL.Query().Get("draft"))
	if err != nil {
		writeEmulatorJSON(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": err.Error()})
		return
	}
	macAddress := normaliseMenuMAC(r.URL.Query().Get("mac"))
	rendered := s.renderBootMenuWithAccess(macAddress, r.RemoteAddr, false, bootMenuAccess{draft: draft, redact: s.hidesSecrets(r)})
	rendered.ScriptURL = s.bootEndpoint("/menu.ipxe") + "?" + url.Values{"mac": {macAddress}}.Encode()
	writeEmulatorJSON(w, http.StatusOK, map[string]interface{}{"success": true, "data": rendered})
}

type emulatedRequest struct {
	URL    string            `json:"url"`
	Params map[string]string `json:"params"`
	Draft  *menuDraft        `json:"draft"`
}

type emulatedReply struct {
	Handled bool   `json:"handled"`
	Kind    string `json:"kind,omitempty"`
	Status  int    `json:"status,omitempty"`
	Script  string `json:"script,omitempty"`
	Message string `json:"message,omitempty"`
}

type replyBuffer struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (buffer *replyBuffer) Header() http.Header { return buffer.header }

func (buffer *replyBuffer) WriteHeader(status int) {
	if buffer.status == 0 {
		buffer.status = status
	}
}

func (buffer *replyBuffer) Write(data []byte) (int, error) {
	buffer.WriteHeader(http.StatusOK)
	return buffer.body.Write(data)
}

func (buffer *replyBuffer) reply(kind string) emulatedReply {
	buffer.WriteHeader(http.StatusOK)
	reply := emulatedReply{Handled: true, Kind: kind, Status: buffer.status}
	if buffer.status == http.StatusOK {
		reply.Script = buffer.body.String()
	} else {
		reply.Message = strings.TrimSpace(buffer.body.String())
	}
	return reply
}

func writeEmulatorJSON(w http.ResponseWriter, status int, payload interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(payload)
}

func (s *Server) hidesSecrets(r *http.Request) bool {
	return s.config.Auth != nil && !auth.IsAdminFromContext(r.Context())
}

func (s *Server) emulatorAuthentication() *bootAuthentication {
	s.emulatorAuthOnce.Do(func() {
		s.emulatorAuth = &bootAuthentication{limit: emulatorAttemptLimit}
	})
	return s.emulatorAuth
}

func (s *Server) bootEndpoint(path string) string {
	endpoint := url.URL{Scheme: "http", Host: net.JoinHostPort(strings.Trim(s.config.ServerAddr, "[]"), strconv.Itoa(s.config.HTTPPort)), Path: path}
	return endpoint.String()
}

func readEmulatedRequest(r *http.Request) (emulatedRequest, error) {
	var request emulatedRequest
	if r.Method == http.MethodGet {
		query := r.URL.Query()
		request.URL = query.Get("url")
		request.Params = map[string]string{}
		for _, name := range []string{"action", "mac", "image"} {
			if query.Has(name) {
				request.Params[name] = query.Get(name)
			}
		}
		if query.Has("password") || query.Has("session") {
			return request, fmt.Errorf("send passwords and sessions in a POST body")
		}
		draft, err := parseMenuDraft(query.Get("draft"))
		if err != nil {
			return request, err
		}
		request.Draft = draft
	} else {
		if err := json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&request); err != nil {
			return request, fmt.Errorf("invalid request body")
		}
		if err := request.Draft.validate(); err != nil {
			return request, err
		}
	}
	if request.URL == "" {
		return request, fmt.Errorf("url is required")
	}
	return request, nil
}

func (s *Server) handleMenuPreviewRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeEmulatorJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{"success": false, "error": "Method not allowed"})
		return
	}
	if s.config.Storage == nil {
		writeEmulatorJSON(w, http.StatusServiceUnavailable, map[string]interface{}{"success": false, "error": "The boot menu emulator requires a database"})
		return
	}
	request, err := readEmulatedRequest(r)
	if err != nil {
		writeEmulatorJSON(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": err.Error()})
		return
	}
	_, testsPassword := request.Params["password"]
	if testsPassword && r.TLS == nil {
		writeEmulatorJSON(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "Boot passwords can only be tested over HTTPS"})
		return
	}
	user := auth.UsernameFromContext(r.Context())
	if user == "" {
		user = hostOf(r.RemoteAddr)
	}
	reply := s.emulateBootRequest(request, user, s.hidesSecrets(r))
	if testsPassword && reply.Kind == "boot-auth" {
		log.Printf("Boot menu emulator: %s tested a boot password, answer %d", user, reply.Status)
	}
	writeEmulatorJSON(w, http.StatusOK, map[string]interface{}{"success": true, "data": reply})
}

func (s *Server) emulateBootRequest(request emulatedRequest, user string, redact bool) emulatedReply {
	target, err := url.Parse(request.URL)
	if err != nil {
		return emulatedReply{}
	}
	query := target.Query()
	target.RawQuery, target.Fragment, target.RawFragment = "", "", ""
	caller := bootCaller{address: "emulator:" + user, guard: s.emulatorAuthentication(), draft: request.Draft, redact: redact}
	buffer := &replyBuffer{header: http.Header{}}
	authentication := s.bootAuthenticationURL()
	switch address := target.String(); {
	case authentication != "" && address == authentication:
		fields := url.Values{}
		for name, value := range request.Params {
			fields.Set(name, value)
		}
		s.answerBootAuthentication(buffer, fields, caller)
		return buffer.reply("boot-auth")
	case address == s.bootEndpoint("/boot-menu-image"):
		s.answerBootMenuImage(buffer, query, caller)
		return buffer.reply("boot-menu-image")
	case address == s.bootEndpoint("/menu.ipxe"):
		rendered := s.renderBootMenuWithAccess(normaliseMenuMAC(query.Get("mac")), "", false, bootMenuAccess{draft: request.Draft, redact: caller.redact})
		return emulatedReply{Handled: true, Kind: "menu", Status: http.StatusOK, Script: rendered.Script}
	case address == s.bootEndpoint("/boot-event"):
		return emulatedReply{Handled: true, Kind: "boot-event", Status: http.StatusOK, Script: "#!ipxe\n"}
	}
	return emulatedReply{}
}
