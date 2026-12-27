package jobs

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"slices"
	"strconv"
	"sync"
	"time"

	"bootimus/internal/models"
)

const (
	StateQueued      = "queued"
	StateRunning     = "running"
	StateSucceeded   = "succeeded"
	StateFailed      = "failed"
	StateCancelled   = "cancelled"
	StateInterrupted = "interrupted"

	HistoryAge   = 30 * 24 * time.Hour
	historyLimit = 100
	saveInterval = 5 * time.Second
	stopTimeout  = 10 * time.Second

	saveAttempts   = 5
	saveRetryDelay = 2 * time.Second
)

var (
	ErrActive       = errors.New("this job is already queued or running")
	ErrNotFound     = errors.New("job not found")
	ErrNotActive    = errors.New("this job is not queued or running")
	ErrNotFinished  = errors.New("this job has not finished yet")
	ErrNotRetryable = errors.New("this job cannot be started again from here")
	ErrStopped      = errors.New("the server is shutting down")
	ErrUnknownKind  = errors.New("unknown kind of job")
	ErrStorage      = errors.New("the job list could not be read or saved")
)

type Store interface {
	ListJobs() ([]*models.Job, error)
	GetJob(id uint) (*models.Job, error)
	CreateJob(job *models.Job) error
	UpdateJob(job *models.Job) error
	DeleteJobs(ids []uint) error
	DeleteJobsFinishedBefore(cutoff time.Time) (int64, error)
	ListJobDismissals() ([]models.JobDismissal, error)
	SaveJobDismissal(dismissal *models.JobDismissal) error
	DeleteJobDismissalsBefore(cutoff time.Time) (int64, error)
}

type Job struct {
	ID             string            `json:"id"`
	Kind           string            `json:"kind"`
	Target         string            `json:"target"`
	Title          string            `json:"title"`
	Source         string            `json:"source,omitempty"`
	State          string            `json:"state"`
	Stage          string            `json:"stage,omitempty"`
	BytesDone      int64             `json:"bytes_done"`
	BytesTotal     int64             `json:"bytes_total"`
	BytesPerSecond int64             `json:"bytes_per_second"`
	Percent        float64           `json:"percent"`
	Error          string            `json:"error,omitempty"`
	Details        map[string]string `json:"details,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
	StartedAt      *time.Time        `json:"started_at,omitempty"`
	FinishedAt     *time.Time        `json:"finished_at,omitempty"`
	CanCancel      bool              `json:"can_cancel"`
	CanRetry       bool              `json:"can_retry"`
}

func (j Job) Active() bool {
	return active(j.State)
}

func active(state string) bool {
	return state == StateQueued || state == StateRunning
}

type Definition struct {
	Queue       string
	Run         func(ctx context.Context, run *Run) error
	Interrupted func(job *models.Job)
}

type Request struct {
	Kind       string
	Target     string
	Title      string
	Source     string
	Parameters interface{}
}

type entry struct {
	mu        sync.Mutex
	row       models.Job
	queue     string
	cancelled bool
	cancel    context.CancelFunc
	done      chan struct{}
	meter     meter
	changed   bool
}

type Manager struct {
	store Store
	ctx   context.Context
	stop  context.CancelFunc
	wg    sync.WaitGroup

	mu      sync.Mutex
	kinds   map[string]Definition
	limits  map[string]int
	active  map[uint]*entry
	waiting []*entry
	running map[string]int
	stopped bool
	sources []namedSource
}

func New(store Store) *Manager {
	ctx, stop := context.WithCancel(context.Background())
	return &Manager{
		store:   store,
		ctx:     ctx,
		stop:    stop,
		kinds:   map[string]Definition{},
		limits:  map[string]int{},
		active:  map[uint]*entry{},
		running: map[string]int{},
	}
}

func (m *Manager) Register(kind string, definition Definition) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.kinds[kind] = definition
}

func (m *Manager) Limit(queue string, simultaneous int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.limits[queue] = simultaneous
}

func (m *Manager) Start() error {
	rows, err := m.store.ListJobs()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrStorage, err)
	}
	for _, row := range rows {
		if !active(row.State) {
			continue
		}
		m.mu.Lock()
		_, live := m.active[row.ID]
		definition := m.kinds[row.Kind]
		m.mu.Unlock()
		if live {
			continue
		}
		if definition.Interrupted != nil && row.StartedAt != nil {
			definition.Interrupted(row)
		}
		now := time.Now()
		row.State, row.FinishedAt, row.WorkPath = StateInterrupted, &now, ""
		if err := m.store.UpdateJob(row); err != nil {
			return fmt.Errorf("mark job %d as interrupted: %w", row.ID, err)
		}
		log.Printf("Jobs: %s was interrupted by a restart", row.Title)
	}
	return nil
}

func (m *Manager) Stop() {
	m.mu.Lock()
	m.stopped = true
	queued := m.waiting
	m.waiting = nil
	m.mu.Unlock()
	for _, e := range queued {
		m.finish(e, ErrStopped)
	}
	m.stop()
	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(stopTimeout):
		log.Printf("Jobs: some jobs did not stop in time and will be shown as interrupted")
	}
}

func (m *Manager) Submit(request Request) (Job, error) {
	parameters, err := json.Marshal(request.Parameters)
	if err != nil {
		return Job{}, fmt.Errorf("encode job parameters: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.admissible(request.Kind); err != nil {
		return Job{}, err
	}
	if e := m.find(request.Kind, request.Target); e != nil {
		return e.view(), ErrActive
	}
	rows, err := m.store.ListJobs()
	if err != nil {
		return Job{}, fmt.Errorf("%w: %w", ErrStorage, err)
	}
	row := models.Job{
		Kind:       request.Kind,
		Target:     request.Target,
		Title:      request.Title,
		Source:     request.Source,
		State:      StateQueued,
		Parameters: string(parameters),
	}
	if err := m.store.CreateJob(&row); err != nil {
		return Job{}, fmt.Errorf("%w: %w", ErrStorage, err)
	}
	m.forgetOld(rows, row)
	return m.enqueue(row), nil
}

func (m *Manager) forgetOld(rows []*models.Job, latest models.Job) {
	var old []uint
	kept := 0
	for _, row := range rows {
		if active(row.State) {
			continue
		}
		kept++
		if kept >= historyLimit || (row.Kind == latest.Kind && row.Target == latest.Target) {
			old = append(old, row.ID)
		}
	}
	if err := m.store.DeleteJobs(old); err != nil {
		log.Printf("Jobs: failed to delete old jobs: %v", err)
	}
}

func (m *Manager) admissible(kind string) error {
	if m.stopped {
		return ErrStopped
	}
	if _, ok := m.kinds[kind]; !ok {
		return fmt.Errorf("%w: %s", ErrUnknownKind, kind)
	}
	return nil
}

func (m *Manager) find(kind, target string) *entry {
	for _, e := range m.active {
		if e.row.Kind == kind && e.row.Target == target {
			return e
		}
	}
	return nil
}

func (m *Manager) enqueue(row models.Job) Job {
	e := &entry{row: row, queue: m.kinds[row.Kind].Queue, done: make(chan struct{})}
	m.active[row.ID] = e
	m.waiting = append(m.waiting, e)
	m.dispatch()
	return e.view()
}

func (m *Manager) dispatch() {
	if m.stopped {
		return
	}
	m.waiting = slices.DeleteFunc(m.waiting, func(e *entry) bool {
		limit := m.limits[e.queue]
		if limit > 0 && m.running[e.queue] >= limit {
			return false
		}
		m.running[e.queue]++
		ctx, cancel := context.WithCancel(m.ctx)
		now := time.Now()
		e.mu.Lock()
		e.cancel = cancel
		e.row.State, e.row.StartedAt = StateRunning, &now
		e.mu.Unlock()
		m.wg.Add(1)
		go m.execute(ctx, e, m.kinds[e.row.Kind])
		return true
	})
}

func (m *Manager) execute(ctx context.Context, e *entry, definition Definition) {
	defer m.wg.Done()
	defer e.cancel()
	m.save(e)
	stopSaving := m.saveRegularly(e)
	err := runSafely(ctx, &Run{manager: m, entry: e}, definition.Run)
	stopSaving()
	m.finish(e, err)
}

func runSafely(ctx context.Context, run *Run, work func(context.Context, *Run) error) (err error) {
	defer func() {
		if cause := recover(); cause != nil {
			log.Printf("Jobs: %s stopped unexpectedly: %v\n%s", run.entry.row.Title, cause, debug.Stack())
			err = errors.New("the job stopped because of an internal error; see the server log")
		}
	}()
	return work(ctx, run)
}

func (m *Manager) saveRegularly(e *entry) func() {
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(saveInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				e.mu.Lock()
				changed := e.changed
				e.changed = false
				e.mu.Unlock()
				if changed {
					m.save(e)
				}
			}
		}
	}()
	return func() {
		close(stop)
		wg.Wait()
	}
}

func (m *Manager) save(e *entry) bool {
	row := e.snapshot()
	if err := m.store.UpdateJob(&row); err != nil {
		log.Printf("Jobs: failed to save the state of %s: %v", row.Title, err)
		return false
	}
	return true
}

func (m *Manager) saveResult(e *entry) {
	for range saveAttempts {
		if m.save(e) {
			return
		}
		select {
		case <-time.After(saveRetryDelay):
		case <-m.ctx.Done():
			return
		}
	}
}

func (m *Manager) finish(e *entry, err error) {
	now := time.Now()
	e.mu.Lock()
	ran := e.row.State == StateRunning
	e.row.FinishedAt, e.row.WorkPath, e.row.Error = &now, "", ""
	switch {
	case err == nil:
		e.row.State, e.row.Percent, e.row.Parameters = StateSucceeded, 100, ""
	case e.cancelled:
		e.row.State = StateCancelled
	case m.ctx.Err() != nil || errors.Is(err, ErrStopped):
		e.row.State = StateInterrupted
	default:
		e.row.State, e.row.Error = StateFailed, Redact(err.Error())
	}
	row := e.row
	e.mu.Unlock()
	m.saveResult(e)
	if row.Error != "" {
		log.Printf("Jobs: %s failed: %s", row.Title, row.Error)
	} else {
		log.Printf("Jobs: %s %s", row.Title, row.State)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.active, row.ID)
	if ran {
		m.running[e.queue]--
	}
	close(e.done)
	m.dispatch()
}

func (m *Manager) Wait(ctx context.Context, id string) (Job, error) {
	number, ok := ownID(id)
	if !ok {
		return Job{}, ErrNotFound
	}
	m.mu.Lock()
	e := m.active[number]
	m.mu.Unlock()
	if e == nil {
		return m.Get(id)
	}
	select {
	case <-e.done:
		return e.view(), nil
	case <-ctx.Done():
		return e.view(), ctx.Err()
	}
}

func (m *Manager) Get(id string) (Job, error) {
	number, ok := ownID(id)
	if !ok {
		return Job{}, ErrNotFound
	}
	m.mu.Lock()
	e := m.active[number]
	m.mu.Unlock()
	if e != nil {
		return e.view(), nil
	}
	row, err := m.store.GetJob(number)
	if err != nil {
		return Job{}, ErrNotFound
	}
	return view(*row, false), nil
}

func (m *Manager) Latest(kind, target string) (Job, bool) {
	own, err := m.own()
	if err != nil {
		log.Printf("Jobs: failed to read jobs: %v", err)
		return Job{}, false
	}
	for _, job := range own {
		if job.Kind == kind && job.Target == target {
			return job, true
		}
	}
	return Job{}, false
}

func (m *Manager) ListKind(kind string) ([]Job, error) {
	own, err := m.own()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(own, func(job Job) bool { return job.Kind != kind }), nil
}

func (m *Manager) own() ([]Job, error) {
	m.mu.Lock()
	live := make(map[uint]*entry, len(m.active))
	for id, e := range m.active {
		live[id] = e
	}
	m.mu.Unlock()
	rows, err := m.store.ListJobs()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStorage, err)
	}
	list := make([]Job, 0, len(rows))
	for _, row := range rows {
		if e, ok := live[row.ID]; ok {
			list = append(list, e.view())
			continue
		}
		list = append(list, view(*row, false))
	}
	return list, nil
}

func (m *Manager) List() ([]Job, error) {
	list, err := m.own()
	if err != nil {
		return nil, err
	}
	external, err := m.external()
	if err != nil {
		return nil, err
	}
	list = append(list, external...)
	slices.SortStableFunc(list, compare)
	return list, nil
}

func compare(a, b Job) int {
	rank := func(j Job) int {
		switch j.State {
		case StateRunning:
			return 0
		case StateQueued:
			return 1
		}
		return 2
	}
	if order := cmp.Compare(rank(a), rank(b)); order != 0 {
		return order
	}
	if a.FinishedAt != nil && b.FinishedAt != nil {
		return b.FinishedAt.Compare(*a.FinishedAt)
	}
	return a.CreatedAt.Compare(b.CreatedAt)
}

func (m *Manager) Cancel(id string) error {
	number, ok := ownID(id)
	if !ok {
		source, local, err := m.source(id)
		if err != nil {
			return err
		}
		return source.Cancel(local)
	}
	m.mu.Lock()
	e := m.active[number]
	if e == nil {
		m.mu.Unlock()
		if _, err := m.store.GetJob(number); err != nil {
			return ErrNotFound
		}
		return ErrNotActive
	}
	position := slices.Index(m.waiting, e)
	if position >= 0 {
		m.waiting = slices.Delete(m.waiting, position, position+1)
	}
	e.mu.Lock()
	e.cancelled = true
	cancel := e.cancel
	e.mu.Unlock()
	m.mu.Unlock()
	if position >= 0 {
		m.finish(e, context.Canceled)
		return nil
	}
	if cancel != nil {
		cancel()
	}
	return nil
}

func (m *Manager) awaitResult(id uint) {
	m.mu.Lock()
	e := m.active[id]
	m.mu.Unlock()
	if e != nil && !e.view().Active() {
		<-e.done
	}
}

func (m *Manager) Retry(id string) error {
	number, ok := ownID(id)
	if !ok {
		source, local, err := m.source(id)
		if err != nil {
			return err
		}
		return source.Retry(local)
	}
	m.awaitResult(number)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active[number] != nil {
		return ErrActive
	}
	row, err := m.store.GetJob(number)
	if err != nil {
		return ErrNotFound
	}
	if !retryable(row.State) {
		return ErrNotRetryable
	}
	if err := m.admissible(row.Kind); err != nil {
		return err
	}
	if m.find(row.Kind, row.Target) != nil {
		return ErrActive
	}
	row.State, row.Stage, row.Error, row.Details, row.WorkPath = StateQueued, "", "", nil, ""
	row.BytesDone, row.BytesTotal, row.Percent = 0, 0, 0
	row.StartedAt, row.FinishedAt = nil, nil
	if err := m.store.UpdateJob(row); err != nil {
		return fmt.Errorf("%w: %w", ErrStorage, err)
	}
	m.enqueue(*row)
	return nil
}

func (m *Manager) Dismiss(id string) error {
	number, ok := ownID(id)
	if !ok {
		return m.dismissExternal(id)
	}
	m.awaitResult(number)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active[number] != nil {
		return ErrNotFinished
	}
	if _, err := m.store.GetJob(number); err != nil {
		return ErrNotFound
	}
	if err := m.store.DeleteJobs([]uint{number}); err != nil {
		return fmt.Errorf("%w: %w", ErrStorage, err)
	}
	return nil
}

func (m *Manager) ClearFinished() (int, error) {
	list, err := m.List()
	if err != nil {
		return 0, err
	}
	cleared := 0
	for _, job := range list {
		if job.Active() {
			continue
		}
		err := m.Dismiss(job.ID)
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrNotFinished) {
			continue
		}
		if err != nil {
			return cleared, err
		}
		cleared++
	}
	return cleared, nil
}

func ownID(id string) (uint, bool) {
	number, err := strconv.ParseUint(id, 10, 32)
	return uint(number), err == nil && number > 0
}

func retryable(state string) bool {
	return state == StateFailed || state == StateCancelled || state == StateInterrupted
}

func (e *entry) snapshot() models.Job {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.copyRow()
}

func (e *entry) copyRow() models.Job {
	row := e.row
	row.Details = models.StringMap{}
	for key, value := range e.row.Details {
		row.Details[key] = value
	}
	return row
}

func (e *entry) view() Job {
	e.mu.Lock()
	defer e.mu.Unlock()
	job := view(e.copyRow(), !e.cancelled)
	if job.State == StateRunning {
		job.BytesPerSecond = e.meter.rate(time.Now())
	}
	return job
}

func view(row models.Job, cancellable bool) Job {
	return Job{
		ID:         strconv.FormatUint(uint64(row.ID), 10),
		Kind:       row.Kind,
		Target:     row.Target,
		Title:      row.Title,
		Source:     row.Source,
		State:      row.State,
		Stage:      row.Stage,
		BytesDone:  row.BytesDone,
		BytesTotal: row.BytesTotal,
		Percent:    row.Percent,
		Error:      row.Error,
		Details:    row.Details,
		CreatedAt:  row.CreatedAt,
		StartedAt:  row.StartedAt,
		FinishedAt: row.FinishedAt,
		CanCancel:  cancellable && active(row.State),
		CanRetry:   retryable(row.State),
	}
}
