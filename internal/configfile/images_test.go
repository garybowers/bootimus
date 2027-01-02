package configfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bootimus/internal/models"
)

const imageText = `version: 1
images:
  - filename: demo.iso
    name: Demo
    enabled: true
    distro: debian
    boot_method: kernel
    boot_params: console=ttyS0
    source_url: https://user:secret@mirror.example.org/demo.iso?token=secret#part
    sha256: ABABABABABABABABABABABABABABABABABABABABABABABABABABABABABABABAB
    extracted: true
    netboot_files: true
`

func TestImportedImagesWaitForTheirISO(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	for name, test := range map[string]struct {
		text     string
		file     bool
		current  *models.Image
		download bool
		note     string
		want     *models.PendingImage
	}{
		"missing":                 {text: imageText, note: NoteImageDownload, want: &models.PendingImage{SHA256: sum, Missing: true, Extract: true, Netboot: true}},
		"missing, to be fetched":  {text: imageText, download: true, note: NoteImageDownload, want: &models.PendingImage{SHA256: sum, Missing: true, Extract: true, Netboot: true, Requested: true}},
		"missing, no address":     {text: "version: 1\nimages:\n  - {filename: demo.iso, name: Demo}\n", download: true, note: NoteImageMissing, want: &models.PendingImage{Missing: true}},
		"copied before":           {text: imageText, file: true, note: NoteImageUnfinished, want: &models.PendingImage{SHA256: sum, Extract: true, Netboot: true}},
		"already here":            {text: imageText, file: true, current: &models.Image{Name: "Demo", Filename: "demo.iso", Checksum: sum, Extracted: true}},
		"another file":            {text: imageText, file: true, current: &models.Image{Name: "Demo", Filename: "demo.iso", Checksum: strings.Repeat("cd", 32), Extracted: true}, note: NoteImageDiffers},
		"extracted, file removed": {text: imageText, current: &models.Image{Name: "Demo", Filename: "demo.iso", Checksum: sum, Extracted: true}, note: NoteImageDownload, want: &models.PendingImage{SHA256: sum, Missing: true}},
		"older file":              {text: "version: 1\nimages:\n  - {filename: demo.iso, name: Demo, boot_method: kernel}\n", file: true, note: NoteImageUnfinished, want: &models.PendingImage{Extract: true}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t)
			if test.file {
				must(t, os.WriteFile(filepath.Join(s.isoDir, "demo.iso"), []byte("iso"), 0o644))
			}
			if test.current != nil {
				must(t, s.store.CreateImage(test.current))
			}
			result := s.apply(t, parse(t, test.text), func(o *ImportOptions) { o.DownloadISOs = test.download })
			image, err := s.store.GetImage("demo.iso")
			must(t, err)
			if (image.Pending == nil) != (test.want == nil) || test.want != nil && *image.Pending != *test.want {
				t.Errorf("pending = %+v, want %+v", image.Pending, test.want)
			}
			if strings.Contains(image.SourceURL, "secret") || test.text == imageText && image.SourceURL != "https://mirror.example.org/demo.iso" {
				t.Errorf("source address = %q", image.SourceURL)
			}
			if test.note != "" && codes(result)[test.note] != 1 || test.note == "" && len(result.Notes) != 0 {
				t.Errorf("notes = %+v, want %q", result.Notes, test.note)
			}
			if waiting := test.want != nil; (result.Waiting == 1) != waiting {
				t.Errorf("waiting = %d", result.Waiting)
			}
			if asked := test.want != nil && test.want.Requested; (result.Requested == 1) != asked {
				t.Errorf("requested = %d", result.Requested)
			}
			again := s.apply(t, s.export(t, true), nil)
			if len(again.Changes) != 0 || again.Waiting != 0 {
				t.Errorf("importing its own export changed %+v, waiting %d", again.Changes, again.Waiting)
			}
		})
	}
}

func TestInvalidImageSources(t *testing.T) {
	for field, want := range map[string]string{
		"source_url: file:///etc/passwd": "must start with http",
		"source_url: ftp://host/a.iso":   "must start with http",
		"sha256: 1234":                   "images/demo.iso",
	} {
		s := newSite(t)
		_, err := Import(s.store, parse(t, "version: 1\nimages:\n  - {filename: demo.iso, name: Demo, \""+strings.Replace(field, ": ", "\": \"", 1)+"\"}\n"), s.options())
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", field, err)
		}
	}
}
