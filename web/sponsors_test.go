package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

type sponsor struct {
	Name  string   `json:"name"`
	URL   string   `json:"url"`
	Logo  string   `json:"logo"`
	Show  []string `json:"show"`
	Until string   `json:"until"`
}

func checkSponsors(dir fs.FS) error {
	data, err := fs.ReadFile(dir, "sponsors.json")
	if err != nil {
		return fmt.Errorf("read sponsors.json: %w", err)
	}
	var list struct {
		Sponsors []sponsor `json:"sponsors"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&list); err != nil {
		return fmt.Errorf("parse sponsors.json: %w", err)
	}
	for i, s := range list.Sponsors {
		if err := checkSponsor(dir, s); err != nil {
			return fmt.Errorf("sponsor %d (%q): %w", i+1, s.Name, err)
		}
	}
	return nil
}

func checkSponsor(dir fs.FS, s sponsor) error {
	if strings.TrimSpace(s.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if s.URL != "" {
		link, err := url.Parse(s.URL)
		if err != nil || link.Scheme != "https" || link.Host == "" {
			return fmt.Errorf("url %q is not an https address", s.URL)
		}
	}
	if s.Logo != "" {
		if path.Base(s.Logo) != s.Logo || !slices.Contains([]string{".png", ".webp"}, path.Ext(s.Logo)) {
			return fmt.Errorf("logo %q must be a .png or .webp file name", s.Logo)
		}
		if _, err := fs.Stat(dir, s.Logo); err != nil {
			return fmt.Errorf("find logo: %w", err)
		}
	}
	if len(s.Show) == 0 {
		return fmt.Errorf("show must list app, website or both")
	}
	for _, place := range s.Show {
		if place != "app" && place != "website" {
			return fmt.Errorf("show has unknown place %q", place)
		}
	}
	if s.Until != "" {
		if _, err := time.Parse(time.DateOnly, s.Until); err != nil {
			return fmt.Errorf("parse until: %w", err)
		}
	}
	return nil
}

func TestEmbeddedSponsorsAreValid(t *testing.T) {
	dir, err := fs.Sub(Static, "static/sponsors")
	if err != nil {
		t.Fatal(err)
	}
	if err := checkSponsors(dir); err != nil {
		t.Fatal(err)
	}
}

func TestCheckSponsors(t *testing.T) {
	tests := []struct {
		name    string
		entry   string
		wantErr string
	}{
		{"complete", `{"name":"Example","url":"https://example.com","logo":"example.png","show":["app","website"],"until":"2027-12-31"}`, ""},
		{"name only", `{"name":"Example","show":["app"]}`, ""},
		{"missing name", `{"show":["app"]}`, "name is required"},
		{"script url", `{"name":"Example","url":"javascript:alert(1)","show":["app"]}`, "not an https address"},
		{"missing logo", `{"name":"Example","logo":"other.png","show":["app"]}`, "find logo"},
		{"svg logo", `{"name":"Example","logo":"example.svg","show":["app"]}`, "must be a .png or .webp"},
		{"logo outside folder", `{"name":"Example","logo":"../favicon.png","show":["app"]}`, "must be a .png or .webp"},
		{"no place", `{"name":"Example"}`, "show must list"},
		{"unknown place", `{"name":"Example","show":["readme"]}`, "unknown place"},
		{"bad date", `{"name":"Example","show":["app"],"until":"31/12/2027"}`, "parse until"},
		{"misspelt field", `{"name":"Example","show":["app"],"link":"https://example.com"}`, "unknown field"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkSponsors(fstest.MapFS{
				"sponsors.json": {Data: []byte(`{"sponsors":[` + tt.entry + `]}`)},
				"example.png":   {Data: []byte("png")},
			})
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("got error %v, want one containing %q", err, tt.wantErr)
			}
		})
	}
}
