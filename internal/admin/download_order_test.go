package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"testing"

	"bootimus/internal/models"
	"bootimus/internal/storage"
	"bootimus/internal/storage/storagetest"
)

type downloadOrderStore struct {
	storage.Storage
	filename string
	seen     []string
}

func (s *downloadOrderStore) record() {
	if p := downloadMgr.Get(s.filename); p != nil {
		s.seen = append(s.seen, p.Status)
	}
}

func (s *downloadOrderStore) SyncImages(files []models.SyncFile) error {
	s.record()
	return s.Storage.SyncImages(files)
}

func (s *downloadOrderStore) UpdateImage(filename string, image *models.Image) error {
	s.record()
	return s.Storage.UpdateImage(filename, image)
}

func TestDownloadCompletesAfterImageIsRegistered(t *testing.T) {
	body := []byte("ordered iso payload")
	srv := newDownloadTestServer(t, body, "")
	defer srv.Close()
	sum := sha256.Sum256(body)
	store := &downloadOrderStore{Storage: storagetest.New(t), filename: "test.iso"}
	h := &Handler{isoDir: t.TempDir(), storage: store}
	downloadMgr.TryBegin(srv.URL+"/pub/test.iso", "test.iso")
	h.downloadISO(srv.URL+"/pub/test.iso", "test.iso", filepath.Join(h.isoDir, "test.iso"), downloadOptions{SHA256: hex.EncodeToString(sum[:])})

	if p := waitForDownload(t, "test.iso"); p.Status != "completed" {
		t.Fatalf("progress = %+v", p)
	}
	if len(store.seen) != 2 {
		t.Fatalf("expected the image to be registered and then updated, saw %d storage writes", len(store.seen))
	}
	for i, status := range store.seen {
		if status != "downloading" {
			t.Errorf("storage write %d ran with the download already marked %q", i, status)
		}
	}
	image, err := store.GetImage("test.iso")
	if err != nil {
		t.Fatalf("image is not registered once the download reports completed: %v", err)
	}
	if !image.ChecksumVerified {
		t.Error("image is not marked checksum verified once the download reports completed")
	}
}
