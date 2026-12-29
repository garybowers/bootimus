package admin

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bootimus/internal/diskimage"
	"bootimus/internal/jobs"
	"bootimus/internal/mirror"
	"bootimus/internal/models"
	"bootimus/internal/storage/storagetest"
)

func onlyJob(t *testing.T, h *Handler) jobs.Job {
	t.Helper()
	list, err := h.Jobs.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("jobs = %+v, %v", list, err)
	}
	return list[0]
}

func waitSettled(t *testing.T, h *Handler) jobs.Job {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		job := onlyJob(t, h)
		if !job.Active() {
			return job
		}
		if time.Now().After(deadline) {
			t.Fatalf("job is still %+v", job)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestMirrorSyncsAndMovesAreJobs(t *testing.T) {
	store := storagetest.New(t)
	h := newJobsHandler(t, store)
	root := t.TempDir()
	h.Mirrors = mirror.NewManager(store, filepath.Join(root, "mirrors"))
	t.Cleanup(h.Mirrors.Stop)
	h.Jobs.AddSource("mirror", MirrorJobs{h.Mirrors})
	origin := httptest.NewServer(http.NotFoundHandler())
	defer origin.Close()

	settings := &models.PackageMirror{Name: "debian", Enabled: true}
	settings.Format = mirror.FormatAPT
	settings.Upstreams = []string{origin.URL}
	settings.Repositories = []string{"./"}
	settings.Architectures = []string{"amd64"}
	if err := h.Mirrors.Create(settings, true); err != nil {
		t.Fatal(err)
	}
	if list, err := h.Jobs.List(); err != nil || len(list) != 0 {
		t.Fatalf("a mirror that never synced is listed as %+v, %v", list, err)
	}

	if err := h.Mirrors.StartSync("debian"); err != nil {
		t.Fatal(err)
	}
	failed := waitSettled(t, h)
	if failed.Kind != "mirror_sync" || failed.State != jobs.StateFailed || failed.Error == "" || !failed.CanRetry || !strings.HasPrefix(failed.ID, "mirror:debian:") {
		t.Fatalf("failed sync = %+v", failed)
	}
	if err := h.Jobs.Retry(failed.ID); err != nil {
		t.Fatal(err)
	}
	if again := waitSettled(t, h); again.Kind != "mirror_sync" || again.State != jobs.StateFailed {
		t.Fatalf("retried sync = %+v", again)
	}

	if _, err := h.Mirrors.AddLocation("big-disk", filepath.Join(root, "big"), false); err != nil {
		t.Fatal(err)
	}
	mirrorRow, err := h.Mirrors.Get("debian")
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if err := store.UpdatePackageMirrorSync(mirrorRow.ID, models.PackageSyncStatus{State: mirror.StateMoving, MoveTarget: "big-disk", StartedAt: &started}); err != nil {
		t.Fatal(err)
	}
	interrupted := onlyJob(t, h)
	if interrupted.Kind != "mirror_move" || interrupted.State != jobs.StateInterrupted || interrupted.Details["destination"] != "big-disk" || !interrupted.CanRetry {
		t.Fatalf("interrupted move = %+v", interrupted)
	}
	if err := h.Jobs.Retry(interrupted.ID); err != nil {
		t.Fatal(err)
	}
	running := onlyJob(t, h)
	if running.Active() && (running.Kind != "mirror_move" || running.Stage != "moving" || !running.CanCancel) {
		t.Errorf("running move = %+v", running)
	}
	if err := h.Jobs.Cancel(running.ID); err != nil && running.Active() {
		t.Logf("the move finished before it could be cancelled: %v", err)
	}
	moved := waitSettled(t, h)
	if moved.Kind != "mirror_move" || (moved.State != jobs.StateCancelled && moved.State != jobs.StateSucceeded) {
		t.Fatalf("stopped move = %+v", moved)
	}
	if moved.State == jobs.StateCancelled {
		if err := h.Jobs.Retry(moved.ID); err != nil {
			t.Fatal(err)
		}
		moved = waitSettled(t, h)
	}
	if moved.State != jobs.StateSucceeded || moved.FinishedAt == nil {
		t.Fatalf("move = %+v", moved)
	}
	if mirrorRow, err = h.Mirrors.Get("debian"); err != nil || mirrorRow.Location != "big-disk" {
		t.Fatalf("mirror = %+v, %v", mirrorRow, err)
	}
}

func TestDiskImageJobsCanBeCancelledButNotRepeated(t *testing.T) {
	store := storagetest.New(t)
	h := newJobsHandler(t, store)
	h.Jobs.AddSource("disk", DiskImageJobs{diskimage.New(store, diskimage.Config{DataDir: t.TempDir()}, nil)})
	image := &models.DiskImage{Name: "win11-lab", State: models.DiskImageStateReady}
	if err := store.CreateDiskImage(image); err != nil {
		t.Fatal(err)
	}
	row := &models.DiskJob{Kind: models.DiskJobKindDeploy, State: models.DiskJobStatePending, DiskImageID: &image.ID, ClientMAC: "aa:bb:cc:dd:ee:01", ClientName: "lab-01", Token: "t"}
	if err := store.CreateDiskJob(row); err != nil {
		t.Fatal(err)
	}
	waiting := onlyJob(t, h)
	if waiting.Kind != "disk_deploy" || waiting.Title != "win11-lab" || waiting.Source != "lab-01" || waiting.State != jobs.StateQueued || waiting.Stage != "waiting_for_client" || !waiting.CanCancel {
		t.Fatalf("job = %+v", waiting)
	}
	if err := h.Jobs.Cancel(waiting.ID); err != nil {
		t.Fatal(err)
	}
	cancelled := onlyJob(t, h)
	if cancelled.State != jobs.StateCancelled || cancelled.CanRetry {
		t.Fatalf("cancelled job = %+v", cancelled)
	}
	if err := h.Jobs.Retry(cancelled.ID); !errors.Is(err, jobs.ErrNotRetryable) {
		t.Fatalf("retrying a deploy answered %v", err)
	}
}
