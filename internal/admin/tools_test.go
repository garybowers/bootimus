package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"bootimus/internal/jobs"
	"bootimus/internal/models"
	"bootimus/internal/storage/storagetest"
	"bootimus/internal/tools"
)

func TestDownloadToolAcceptsCustomTools(t *testing.T) {
	dataDir := t.TempDir()
	store := storagetest.New(t)
	tm := tools.NewManager(store, dataDir)

	origin := httptest.NewServer(http.NotFoundHandler())
	defer origin.Close()

	if err := store.SaveBootTool(&models.BootTool{
		Name:        "my-rescue",
		DisplayName: "My Rescue",
		Custom:      true,
		DownloadURL: origin.URL + "/my-rescue.efi",
		KernelPath:  "my-rescue.efi",
		ArchiveType: "bin",
		BootMethod:  "chain",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveBootTool(&models.BootTool{Name: "stale", DisplayName: "Stale"}); err != nil {
		t.Fatal(err)
	}

	h := newJobsHandler(t, store)
	h.toolsManager = tm

	cases := []struct {
		name string
		want int
	}{
		{"my-rescue", http.StatusOK},
		{"stale", http.StatusNotFound},
		{"missing", http.StatusNotFound},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		h.DownloadTool(rec, httptest.NewRequest(http.MethodPost, "/api/tools/download?name="+c.name, nil))
		if rec.Code != c.want {
			var resp Response
			json.Unmarshal(rec.Body.Bytes(), &resp)
			t.Errorf("DownloadTool(%s) = %d (%s), want %d", c.name, rec.Code, resp.Error, c.want)
		}
	}

	job, ok := h.Jobs.Latest(jobToolDownload, "my-rescue")
	if !ok {
		t.Fatal("the tool download is not in the job list")
	}
	job, err := h.Jobs.Wait(t.Context(), job.ID)
	if err != nil || job.State != jobs.StateFailed || job.Title != "My Rescue" || !job.CanRetry {
		t.Fatalf("job = %+v, %v", job, err)
	}
	if progress := tm.GetProgress("my-rescue"); progress.Status != "error" {
		t.Errorf("tool progress = %+v", progress)
	}
}
