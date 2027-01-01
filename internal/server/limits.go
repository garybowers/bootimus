package server

import (
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	anonymousBodyLimit   = 1 << 20
	headerTimeout        = 20 * time.Second
	idleTimeout          = 3 * time.Minute
	newMachinesPerWindow = 3000
	newMachineWindow     = time.Hour
)

func limitAnonymousBodies(next http.Handler, trusted func(r *http.Request) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && !trusted(r) {
			r.Body = http.MaxBytesReader(w, r.Body, anonymousBodyLimit)
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) carriesCredentials(r *http.Request) bool {
	if r.URL.Path == "/api/login" || strings.HasPrefix(r.URL.Path, "/api/oidc/") {
		return false
	}
	return s.config.Auth == nil || strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
}

func adminHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "same-origin")
		header.Set("Content-Security-Policy", "frame-ancestors 'none'; object-src 'none'; base-uri 'self'")
		next.ServeHTTP(w, r)
	})
}

type machineLimit struct {
	mu     sync.Mutex
	since  time.Time
	seen   int
	warned bool
}

func (l *machineLimit) admit(now time.Time) (admitted, firstRefusal bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.since) >= newMachineWindow {
		l.since, l.seen, l.warned = now, 0, false
	}
	if l.seen < newMachinesPerWindow {
		l.seen++
		return true, false
	}
	first := !l.warned
	l.warned = true
	return false, first
}

func (s *Server) admitMachine(mac string) bool {
	if _, err := s.config.Storage.GetClient(mac); err == nil {
		return true
	}
	admitted, firstRefusal := s.newMachines.admit(time.Now())
	if firstRefusal {
		s.logAndBroadcast("More than %d unknown machines reported within an hour; new ones still boot but are not recorded until the hour is over", newMachinesPerWindow)
	}
	return admitted
}
