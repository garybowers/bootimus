package jobs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"bootimus/internal/models"
	"bootimus/internal/storage"
	"bootimus/internal/storage/storagetest"
)

type environment struct {
	*Manager
	store   storage.Storage
	started chan string
	results chan error
}

func newEnvironment(t *testing.T) *environment {
	t.Helper()
	return onStore(t, storagetest.New(t))
}

func onStore(t *testing.T, store storage.Storage) *environment {
	t.Helper()
	e := &environment{Manager: New(store), store: store, started: make(chan string, 20), results: make(chan error)}
	e.Limit("slow", 2)
	e.Register("copy", Definition{Queue: "slow", Run: func(ctx context.Context, run *Run) error {
		var name string
		if err := run.Decode(&name); err != nil {
			return err
		}
		e.started <- name
		run.Stage("copying")
		run.Progress(50, 200)
		select {
		case err := <-e.results:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}})
	t.Cleanup(e.Stop)
	return e
}

func (e *environment) submit(t *testing.T, target string) Job {
	t.Helper()
	job, err := e.Submit(Request{Kind: "copy", Target: target, Title: target, Parameters: target})
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func (e *environment) waitStarted(t *testing.T) string {
	t.Helper()
	select {
	case name := <-e.started:
		return name
	case <-time.After(5 * time.Second):
		t.Fatal("no job started")
		return ""
	}
}

func (e *environment) wait(t *testing.T, id string) Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	job, err := e.Wait(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func (e *environment) state(t *testing.T, id string) string {
	t.Helper()
	job, err := e.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return job.State
}

func TestJobRunsAndKeepsItsResult(t *testing.T) {
	e := newEnvironment(t)
	job := e.submit(t, "a")
	e.waitStarted(t)
	e.results <- nil
	done := e.wait(t, job.ID)
	if done.State != StateSucceeded || done.Percent != 100 || done.StartedAt == nil || done.FinishedAt == nil || done.CanCancel || done.CanRetry {
		t.Fatalf("job = %+v", done)
	}
	list, err := onStore(t, e.store).List()
	if err != nil || len(list) != 1 || list[0].State != StateSucceeded || list[0].BytesTotal != 200 {
		t.Fatalf("list after a restart = %+v, %v", list, err)
	}
}

func TestQueueLimitHoldsTheRestBack(t *testing.T) {
	e := newEnvironment(t)
	first, second, third := e.submit(t, "a"), e.submit(t, "b"), e.submit(t, "c")
	e.waitStarted(t)
	e.waitStarted(t)
	if got := e.state(t, third.ID); got != StateQueued {
		t.Fatalf("third job is %s", got)
	}
	select {
	case name := <-e.started:
		t.Fatalf("%s started beyond the limit", name)
	case <-time.After(50 * time.Millisecond):
	}
	e.results <- nil
	if name := e.waitStarted(t); name != "c" {
		t.Fatalf("%s started next", name)
	}
	e.results <- nil
	e.results <- nil
	for _, job := range []Job{first, second, third} {
		if got := e.wait(t, job.ID).State; got != StateSucceeded {
			t.Errorf("%s is %s", job.Target, got)
		}
	}
}

func TestSameWorkIsNotQueuedTwice(t *testing.T) {
	e := newEnvironment(t)
	job := e.submit(t, "a")
	again, err := e.Submit(Request{Kind: "copy", Target: "a", Parameters: "a"})
	if !errors.Is(err, ErrActive) || again.ID != job.ID {
		t.Fatalf("second submit = %+v, %v", again, err)
	}
	e.waitStarted(t)
	e.results <- errors.New("broken")
	e.wait(t, job.ID)
	next := e.submit(t, "a")
	list, err := e.List()
	if err != nil || len(list) != 1 || list[0].ID != next.ID {
		t.Fatalf("list = %+v, %v", list, err)
	}
}

func TestCancelRunningAndQueuedJobs(t *testing.T) {
	e := newEnvironment(t)
	running, _, queued := e.submit(t, "a"), e.submit(t, "b"), e.submit(t, "c")
	e.waitStarted(t)
	e.waitStarted(t)
	for _, job := range []Job{queued, running} {
		if err := e.Cancel(job.ID); err != nil {
			t.Fatal(err)
		}
		if done := e.wait(t, job.ID); done.State != StateCancelled || done.Error != "" || !done.CanRetry {
			t.Errorf("cancelled job = %+v", done)
		}
	}
	if err := e.Cancel(running.ID); !errors.Is(err, ErrNotActive) {
		t.Errorf("cancelling twice: %v", err)
	}
	if err := e.Cancel("9999"); !errors.Is(err, ErrNotFound) {
		t.Errorf("cancelling an unknown job: %v", err)
	}
}

func TestRetryReusesTheJob(t *testing.T) {
	e := newEnvironment(t)
	job := e.submit(t, "a")
	e.waitStarted(t)
	if err := e.Retry(job.ID); !errors.Is(err, ErrActive) {
		t.Fatalf("retry of a running job: %v", err)
	}
	e.results <- errors.New("get https://user:hunter2@example.com/a.iso?token=hunter2: refused")
	failed := e.wait(t, job.ID)
	if failed.State != StateFailed || strings.Contains(failed.Error, "hunter2") || !strings.Contains(failed.Error, "https://example.com/a.iso") {
		t.Fatalf("failed job = %+v", failed)
	}
	if err := e.Retry(job.ID); err != nil {
		t.Fatal(err)
	}
	if name := e.waitStarted(t); name != "a" {
		t.Fatalf("retried with parameters %q", name)
	}
	e.results <- nil
	if done := e.wait(t, job.ID); done.State != StateSucceeded || done.Error != "" {
		t.Fatalf("retried job = %+v", done)
	}
	if err := e.Retry(job.ID); !errors.Is(err, ErrNotRetryable) {
		t.Fatalf("retry of a finished job: %v", err)
	}
}

func TestRestartMarksJobsAsInterrupted(t *testing.T) {
	e := newEnvironment(t)
	now := time.Now()
	running := &models.Job{Kind: "copy", Target: "a", Title: "a", State: StateRunning, StartedAt: &now, Parameters: `"a"`, WorkPath: "/work"}
	queued := &models.Job{Kind: "copy", Target: "b", Title: "b", State: StateQueued, Parameters: `"b"`}
	for _, row := range []*models.Job{running, queued} {
		if err := e.store.CreateJob(row); err != nil {
			t.Fatal(err)
		}
	}
	var cleaned []string
	definition := e.kinds["copy"]
	definition.Interrupted = func(job *models.Job) { cleaned = append(cleaned, job.WorkPath) }
	e.Register("copy", definition)
	if err := e.Start(); err != nil {
		t.Fatal(err)
	}
	if len(cleaned) != 1 || cleaned[0] != "/work" {
		t.Errorf("cleaned up %q", cleaned)
	}
	list, err := e.List()
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	for _, job := range list {
		if job.State != StateInterrupted || !job.CanRetry || job.FinishedAt == nil {
			t.Errorf("job = %+v", job)
		}
	}
	if err := e.Retry(fmt.Sprint(running.ID)); err != nil {
		t.Fatal(err)
	}
	e.waitStarted(t)
	e.results <- nil
	if got := e.wait(t, fmt.Sprint(running.ID)).State; got != StateSucceeded {
		t.Errorf("retried job is %s", got)
	}
}

func TestStopInterruptsJobs(t *testing.T) {
	e := newEnvironment(t)
	jobs := []Job{e.submit(t, "a"), e.submit(t, "b"), e.submit(t, "c")}
	e.waitStarted(t)
	e.waitStarted(t)
	e.Stop()
	for _, job := range jobs {
		if got := e.state(t, job.ID); got != StateInterrupted {
			t.Errorf("%s is %s", job.Target, got)
		}
	}
	if _, err := e.Submit(Request{Kind: "copy", Target: "d"}); !errors.Is(err, ErrStopped) {
		t.Errorf("submit after stop: %v", err)
	}
}

func TestPanicFailsTheJobOnly(t *testing.T) {
	e := newEnvironment(t)
	e.Register("panic", Definition{Run: func(context.Context, *Run) error { panic("boom") }})
	job, err := e.Submit(Request{Kind: "panic", Target: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if done := e.wait(t, job.ID); done.State != StateFailed || strings.Contains(done.Error, "boom") {
		t.Fatalf("job = %+v", done)
	}
}

type fakeSource struct {
	jobs    []Job
	retried string
}

func (s *fakeSource) Jobs() ([]Job, error)   { return s.jobs, nil }
func (s *fakeSource) Cancel(id string) error { return ErrNotActive }
func (s *fakeSource) Retry(id string) error  { s.retried = id; return nil }

func TestOtherJobsShareTheList(t *testing.T) {
	e := newEnvironment(t)
	recent, old := time.Now().Add(-time.Hour), time.Now().Add(-2*HistoryAge)
	source := &fakeSource{jobs: []Job{
		{ID: "live", State: StateRunning},
		{ID: "arch:12", State: StateFailed, FinishedAt: &recent, Error: "https://user:hunter2@example.com/x"},
		{ID: "old", State: StateSucceeded, FinishedAt: &old},
	}}
	e.AddSource("mirror", source)
	list, err := e.List()
	if err != nil || len(list) != 2 || list[0].ID != "mirror:live" || list[1].ID != "mirror:arch:12" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if strings.Contains(list[1].Error, "hunter2") {
		t.Errorf("error = %q", list[1].Error)
	}
	if err := e.Retry("mirror:arch:12"); err != nil || source.retried != "arch:12" {
		t.Errorf("retried %q, %v", source.retried, err)
	}
	if err := e.Dismiss("mirror:live"); !errors.Is(err, ErrNotFinished) {
		t.Errorf("dismissing a running job: %v", err)
	}
	if cleared, err := e.ClearFinished(); err != nil || cleared != 1 {
		t.Errorf("cleared %d, %v", cleared, err)
	}
	if list, _ := e.List(); len(list) != 1 || list[0].ID != "mirror:live" {
		t.Errorf("list after clearing = %+v", list)
	}
}

type slowResults struct {
	storage.Storage
	saving  chan struct{}
	release chan struct{}
}

func (s slowResults) UpdateJob(job *models.Job) error {
	if job.FinishedAt != nil {
		s.saving <- struct{}{}
		<-s.release
	}
	return s.Storage.UpdateJob(job)
}

func TestFinishedJobsAreClearedWhileTheirResultIsSaved(t *testing.T) {
	store := slowResults{storagetest.New(t), make(chan struct{}, 1), make(chan struct{})}
	e := onStore(t, store)
	job := e.submit(t, "a")
	e.waitStarted(t)
	e.results <- nil
	<-store.saving
	if state := e.state(t, job.ID); state != StateSucceeded {
		t.Fatalf("state = %s", state)
	}
	time.AfterFunc(100*time.Millisecond, func() { close(store.release) })
	cleared, err := e.ClearFinished()
	if err != nil || cleared != 1 {
		t.Fatalf("cleared %d, %v", cleared, err)
	}
	if list, err := e.List(); err != nil || len(list) != 0 {
		t.Fatalf("list = %+v, %v", list, err)
	}
}

func TestHistoryIsLimited(t *testing.T) {
	e := newEnvironment(t)
	old, recent := time.Now().Add(-2*HistoryAge), time.Now()
	for i := range historyLimit + 5 {
		finished := &recent
		if i == historyLimit+4 {
			finished = &old
		}
		if err := e.store.CreateJob(&models.Job{Kind: "copy", Target: fmt.Sprint("t", i), State: StateSucceeded, FinishedAt: finished}); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := HistoryTask{Store: e.store}.Run(t.Context(), nil)
	if err != nil || removed != 1 {
		t.Fatalf("removed %d, %v", removed, err)
	}
	e.submit(t, "new")
	list, err := e.List()
	if err != nil || len(list) != historyLimit {
		t.Fatalf("%d jobs kept, %v", len(list), err)
	}
}

func TestRedact(t *testing.T) {
	for text, want := range map[string]string{
		`Get "https://a:b@example.com/x.iso?sig=1#f": EOF`: `Get "https://example.com/x.iso": EOF`,
		"nothing here":              "nothing here",
		"ftp://bad host:%zz/secret": "ftp://bad host:%zz/secret",
	} {
		if got := Redact(text); got != want {
			t.Errorf("Redact(%q) = %q, want %q", text, got, want)
		}
	}
}
