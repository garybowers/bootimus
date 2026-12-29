package mirror

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"bootimus/internal/models"

	"github.com/shirou/gopsutil/v3/disk"
)

const (
	syncRounds       = 3
	progressInterval = 2 * time.Second
)

type SyncResult struct {
	Snapshot *models.PackageSnapshot `json:"snapshot"`
	Changed  bool                    `json:"changed"`
	Notices  []string                `json:"notices,omitempty"`
}

type Preview struct {
	Upstream      string   `json:"upstream"`
	Files         int      `json:"files"`
	Packages      int      `json:"packages"`
	Bytes         int64    `json:"bytes"`
	DownloadFiles int      `json:"download_files"`
	DownloadBytes int64    `json:"download_bytes"`
	FreeBytes     int64    `json:"free_bytes"`
	Fits          bool     `json:"fits"`
	Notices       []string `json:"notices,omitempty"`
	Changes       *Changes `json:"changes,omitempty"`
}

type progress struct {
	mu     sync.Mutex
	status models.PackageSyncStatus
	files  atomic.Int64
	bytes  atomic.Int64
}

func (p *progress) update(change func(*models.PackageSyncStatus)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change(&p.status)
}

func (p *progress) snapshot() models.PackageSyncStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	status := p.status
	status.FilesDone = min(p.files.Load(), status.FilesTotal)
	status.BytesDone = min(p.bytes.Load(), status.BytesTotal)
	return status
}

func (m *Manager) StartSync(name string) error {
	if _, err := m.Get(name); err != nil {
		return err
	}
	return m.background(name, m.startedStatus, func(ctx context.Context) {
		result, err := m.syncLocked(ctx, name, nil)
		switch {
		case err != nil:
			log.Printf("Mirrors: Sync of %s failed: %v", name, err)
		case result.Changed:
			log.Printf("Mirrors: Synced %s, new snapshot %d", name, result.Snapshot.ID)
		default:
			log.Printf("Mirrors: Synced %s, nothing has changed", name)
		}
	})
}

func (m *Manager) background(name string, started func(*models.PackageMirror) models.PackageSyncStatus, work func(ctx context.Context)) error {
	unlock, err := m.lock(name)
	if err != nil {
		return err
	}
	mirror, err := m.store.GetPackageMirror(name)
	if err == nil {
		err = m.store.UpdatePackageMirrorSync(mirror.ID, started(mirror))
	}
	if err != nil {
		unlock()
		return fmt.Errorf("start working on %s: %w", name, err)
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.mu.Lock()
	m.running[name] = cancel
	m.wg.Add(1)
	m.mu.Unlock()
	go func() {
		defer m.wg.Done()
		defer unlock()
		defer func() {
			cancel()
			m.mu.Lock()
			delete(m.running, name)
			m.mu.Unlock()
		}()
		work(ctx)
	}()
	return nil
}

func (m *Manager) CancelSync(name string) error {
	m.mu.Lock()
	cancel, ok := m.running[name]
	m.mu.Unlock()
	if !ok {
		if m.isLocked(name) {
			return errors.New("this was started from the command line; stop it there")
		}
		return errors.New("this mirror is not syncing or moving")
	}
	cancel()
	return nil
}

func (m *Manager) Sync(ctx context.Context, name string, report func(models.PackageSyncStatus)) (*SyncResult, error) {
	if _, err := m.Get(name); err != nil {
		return nil, err
	}
	unlock, err := m.lock(name)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return m.syncLocked(ctx, name, report)
}

func (m *Manager) startedStatus(mirror *models.PackageMirror) models.PackageSyncStatus {
	started := m.now()
	return models.PackageSyncStatus{
		State:     StateRunning,
		Message:   "Reading the package lists",
		StartedAt: &started,
		SuccessAt: mirror.Sync.SuccessAt,
	}
}

func (m *Manager) syncLocked(ctx context.Context, name string, report func(models.PackageSyncStatus)) (*SyncResult, error) {
	mirror, err := m.store.GetPackageMirror(name)
	if err != nil {
		return nil, fmt.Errorf("mirror %q: %w", name, ErrNotFound)
	}
	var result *SyncResult
	err = m.supervise(mirror, &progress{status: m.startedStatus(mirror)}, report, func(p *progress) error {
		result, err = m.runSync(ctx, mirror, p)
		finished := m.now()
		p.update(func(s *models.PackageSyncStatus) {
			s.FinishedAt = &finished
			switch {
			case err != nil && ctx.Err() != nil:
				s.State, s.Message = StateCancelled, "The sync was stopped. The next one carries on from where it stopped."
				err = ctx.Err()
			case err != nil:
				s.State, s.Message = StateFailed, err.Error()
			default:
				s.State, s.SuccessAt = StateOK, &finished
				s.Message = "Nothing has changed upstream."
				if result.Changed {
					s.Message = fmt.Sprintf("Created snapshot %d.", result.Snapshot.ID)
				}
			}
		})
		return err
	})
	return result, err
}

func (m *Manager) supervise(mirror *models.PackageMirror, p *progress, report func(models.PackageSyncStatus), work func(*progress) error) error {
	publish := func() {
		status := p.snapshot()
		if err := m.store.UpdatePackageMirrorSync(mirror.ID, status); err != nil {
			log.Printf("Mirrors: Failed to save progress for %s: %v", mirror.Name, err)
		}
		if report != nil {
			report(status)
		}
	}
	publish()

	done := make(chan struct{})
	var reporter sync.WaitGroup
	reporter.Add(1)
	go func() {
		defer reporter.Done()
		ticker := time.NewTicker(progressInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				publish()
			}
		}
	}()
	err := work(p)
	close(done)
	reporter.Wait()
	publish()
	return err
}

func (m *Manager) latest(mirror *models.PackageMirror, store *blobStore) (*models.PackageSnapshot, *Manifest, error) {
	snapshots, err := m.store.ListPackageSnapshots(mirror.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("list snapshots: %w", err)
	}
	if len(snapshots) == 0 {
		return nil, nil, nil
	}
	manifest, err := store.readManifest(snapshots[0].Digest)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return snapshots[0], manifest, nil
}

func (m *Manager) newFetcher(mirror *models.PackageMirror, onBytes func(int64)) *fetcher {
	f := newFetcher(mirror.Upstreams, mirror.Parallel, mirror.BandwidthMbps, onBytes)
	f.retryWait = m.retryWait
	return f
}

func (m *Manager) planFrom(ctx context.Context, mirror *models.PackageMirror, store *blobStore, f *fetcher, previous *Manifest) (*plan, error) {
	var failures []error
	for _, upstream := range mirror.Upstreams {
		s := &source{mirror: mirror, upstream: upstream, fetch: f.only(upstream), store: store, previous: previous, now: m.now()}
		p, err := s.plan(ctx)
		if err == nil {
			if len(failures) > 0 {
				p.notice("Used %s because an earlier upstream failed: %v", upstream, errors.Join(failures...))
			}
			return p, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		failures = append(failures, fmt.Errorf("%s: %w", upstream, err))
	}
	return nil, errors.Join(failures...)
}

func (m *Manager) runSync(ctx context.Context, mirror *models.PackageMirror, p *progress) (*SyncResult, error) {
	store, err := m.claim(mirror.Location, mirror.Name)
	if err != nil {
		return nil, err
	}
	if err := m.discardLeftover(mirror); err != nil {
		return nil, err
	}
	if err := store.clearTmp(); err != nil {
		return nil, fmt.Errorf("clear unfinished downloads: %w", err)
	}
	if err := store.prepare(); err != nil {
		return nil, err
	}
	latest, previous, err := m.latest(mirror, store)
	if err != nil {
		return nil, err
	}

	f := m.newFetcher(mirror, func(n int64) { p.bytes.Add(n) })
	defer f.close()
	var manifest *Manifest
	var notices []string
	for round := range syncRounds {
		if round > 0 {
			p.update(func(s *models.PackageSyncStatus) {
				s.Message = "The upstream changed during the sync, so the package lists are being read again"
				s.FilesTotal, s.BytesTotal = 0, 0
			})
			select {
			case <-time.After(m.retryWait * 5):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		var planned *plan
		planned, err = m.planFrom(ctx, mirror, store, f, previous)
		if err == nil {
			notices = planned.notices
			p.update(func(s *models.PackageSyncStatus) { s.Upstream = planned.upstream })
			manifest, err = m.download(ctx, mirror, store, f, planned, previous, p)
		}
		if err == nil || !retry(err, planned != nil) || ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		return nil, err
	}

	p.update(func(s *models.PackageSyncStatus) { s.Message = "Saving the snapshot" })
	digest, err := store.writeManifest(manifest)
	if err != nil {
		return nil, err
	}
	result := &SyncResult{Snapshot: latest, Notices: notices}
	if latest == nil || latest.Digest != digest {
		result.Changed = true
		result.Snapshot = &models.PackageSnapshot{
			MirrorID:     mirror.ID,
			Digest:       digest,
			FileCount:    len(manifest.Files),
			PackageCount: len(manifest.Packages),
			Bytes:        manifest.Bytes(),
			NewBytes:     newBytes(manifest, previous),
			Verified:     manifest.Verified,
		}
		if err := m.store.CreatePackageSnapshot(result.Snapshot); err != nil {
			return nil, fmt.Errorf("save snapshot: %w", err)
		}
	}
	channels, err := m.store.ListPackageChannels(mirror.ID)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}
	for _, c := range channels {
		if !c.Follow || (c.SnapshotID != nil && *c.SnapshotID == result.Snapshot.ID) {
			continue
		}
		err := m.settle(ctx, mirror, store, c, result.Snapshot, false)
		var blocked *BlockedError
		if errors.As(err, &blocked) {
			c.Blocked = err.Error()
			result.Notices = append(result.Notices, err.Error()+". The channel stays where it is")
			err = m.store.SavePackageChannel(c)
		}
		if err != nil {
			return nil, err
		}
	}
	if err := m.refreshPins(mirror, store); err != nil {
		return nil, err
	}
	if err := m.applyRetention(mirror); err != nil {
		return nil, err
	}
	if _, err := m.prune(mirror); err != nil {
		return nil, err
	}
	return result, nil
}

func retry(err error, planned bool) bool {
	var mismatch *mismatchError
	return errors.As(err, &mismatch) || (planned && errors.Is(err, errNotFound))
}

func newBytes(manifest, previous *Manifest) int64 {
	if previous == nil {
		return manifest.Bytes()
	}
	old := make(map[string]bool, len(previous.Files))
	for _, f := range previous.Files {
		old[f.SHA256] = true
	}
	var total int64
	for _, f := range manifest.Files {
		if !old[f.SHA256] {
			old[f.SHA256] = true
			total += f.Size
		}
	}
	return total
}

type task struct {
	want  want
	local *File
}

func pendingTasks(store *blobStore, planned *plan, previous *Manifest) (ready []File, tasks []task, unknown int) {
	trusted := map[string]bool{}
	if previous != nil && previous.Verified {
		for _, f := range previous.Files {
			trusted[f.SHA256] = true
		}
	}
	for _, w := range planned.wants {
		file, ok := store.resolve(w, previous)
		switch {
		case ok && (w.verify == nil || trusted[file.SHA256]):
			ready = append(ready, file)
		case ok:
			tasks = append(tasks, task{want: w, local: &file})
		default:
			tasks = append(tasks, task{want: w})
			if w.Size < 0 {
				unknown++
			}
		}
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].want.Path < tasks[j].want.Path })
	return ready, tasks, unknown
}

func downloadSize(tasks []task) (files int, bytes int64) {
	seen := map[string]bool{}
	for _, t := range tasks {
		if t.local != nil || seen[t.want.Sum] {
			continue
		}
		seen[t.want.Sum] = true
		files++
		bytes += max(t.want.Size, 0)
	}
	return files, bytes
}

func (m *Manager) download(ctx context.Context, mirror *models.PackageMirror, store *blobStore, f *fetcher, planned *plan, previous *Manifest, p *progress) (*Manifest, error) {
	ready, tasks, _ := pendingTasks(store, planned, previous)
	files, bytes := downloadSize(tasks)
	free, err := freeSpace(store.root)
	if err != nil {
		return nil, err
	}
	if bytes > 0 && !fits(bytes, free, mirror.MinFreeGB) {
		return nil, fmt.Errorf("not enough disk space: this sync needs %s and must leave %d GB free, but only %s is available",
			FormatBytes(bytes), mirror.MinFreeGB, FormatBytes(free))
	}
	p.files.Store(0)
	p.bytes.Store(0)
	p.update(func(s *models.PackageSyncStatus) {
		s.Message = "Downloading packages"
		s.FilesTotal, s.BytesTotal = int64(files), bytes
	})

	manifest := NewManifest()
	manifest.Verified = planned.verified
	var mu sync.Mutex
	record := func(w want, file File) {
		mu.Lock()
		defer mu.Unlock()
		for _, name := range append([]string{w.Path}, w.Aliases...) {
			manifest.Files[name] = File{Path: name, SHA256: file.SHA256, Size: file.Size}
		}
	}
	for _, file := range ready {
		record(planned.wants[file.Path], file)
	}

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	from := *f
	from.upstreams = []string{planned.upstream}
	for _, upstream := range mirror.Upstreams {
		if upstream != planned.upstream {
			from.upstreams = append(from.upstreams, upstream)
		}
	}
	queue := make(chan task)
	var workers sync.WaitGroup
	for range mirror.Parallel {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for t := range queue {
				file, err := runTask(ctx, store, &from, t)
				if t.want.Optional && errors.Is(err, errNotFound) {
					continue
				}
				if err != nil {
					cancel(err)
					continue
				}
				if t.local == nil {
					p.files.Add(1)
				}
				record(t.want, file)
			}
		}()
	}
feed:
	for _, t := range tasks {
		select {
		case queue <- t:
		case <-ctx.Done():
			break feed
		}
	}
	close(queue)
	workers.Wait()
	if cause := context.Cause(ctx); cause != nil {
		return nil, cause
	}

	for name, file := range planned.inline {
		sum, size, err := store.put(file.data)
		if err != nil {
			return nil, err
		}
		record(want{Path: name, Aliases: file.aliases}, File{SHA256: sum, Size: size})
	}
	for pkg := range planned.packages {
		manifest.Packages = append(manifest.Packages, pkg)
	}
	return manifest, nil
}

func runTask(ctx context.Context, store *blobStore, f *fetcher, t task) (File, error) {
	if t.local != nil {
		blob, err := os.Open(store.blobPath(t.local.SHA256))
		if err == nil {
			err = t.want.verify(blob)
			blob.Close()
			if err == nil {
				return *t.local, nil
			}
			return File{}, &SignatureError{What: t.want.Path, Err: err}
		}
	}
	return f.blob(ctx, store, t.want)
}

func (m *Manager) Preview(ctx context.Context, mirror *models.PackageMirror) (*Preview, error) {
	Normalise(mirror)
	if err := Validate(mirror); err != nil {
		return nil, err
	}
	var store *blobStore
	var previous *Manifest
	if mirror.ID != 0 {
		unlock, err := m.lock(mirror.Name)
		if err != nil {
			return nil, err
		}
		defer unlock()
		saved, err := m.Get(mirror.Name)
		if err != nil {
			return nil, err
		}
		mirror.Location = saved.Location
		if store, err = m.claim(mirror.Location, mirror.Name); err != nil {
			return nil, err
		}
		if _, previous, err = m.latest(mirror, store); err != nil {
			return nil, err
		}
	} else {
		base, err := m.base(mirror.Location)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(base, 0755); err != nil {
			return nil, fmt.Errorf("create mirrors directory: %w", err)
		}
		dir, err := os.MkdirTemp(base, ".preview-*")
		if err != nil {
			return nil, fmt.Errorf("create temporary directory: %w", err)
		}
		defer os.RemoveAll(dir)
		store = &blobStore{root: dir}
	}
	f := m.newFetcher(mirror, nil)
	defer f.close()
	planned, err := m.planFrom(ctx, mirror, store, f, previous)
	if err != nil {
		return nil, err
	}
	_, tasks, unknown := pendingTasks(store, planned, previous)
	files, bytes := downloadSize(tasks)
	free, err := freeSpace(store.root)
	if err != nil {
		return nil, err
	}
	preview := &Preview{
		Upstream:      planned.upstream,
		Files:         len(planned.wants) + len(planned.inline),
		Packages:      len(planned.packages),
		DownloadFiles: files,
		DownloadBytes: bytes,
		FreeBytes:     free,
		Fits:          fits(bytes, free, mirror.MinFreeGB),
		Notices:       append(Warnings(mirror), planned.notices...),
	}
	if unknown > 0 {
		preview.Notices = append(preview.Notices, fmt.Sprintf("The upstream does not say how big %d of the files are, so they are not counted in the size", unknown))
	}
	next := NewManifest()
	for _, w := range planned.wants {
		next.Files[w.Path] = File{Path: w.Path, SHA256: w.Sum, Size: max(w.Size, 0)}
	}
	for pkg := range planned.packages {
		next.Packages = append(next.Packages, pkg)
	}
	preview.Bytes = next.Bytes()
	for _, file := range planned.inline {
		preview.Bytes += int64(len(file.data))
	}
	if previous != nil {
		preview.Changes = compare(previous, next)
	}
	return preview, nil
}

func freeSpace(dir string) (int64, error) {
	for {
		usage, err := disk.Usage(dir)
		if err == nil {
			return int64(usage.Free), nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return 0, fmt.Errorf("check free disk space: %w", err)
		}
		dir = parent
	}
}

func fits(needed, free int64, minFreeGB int) bool {
	return free-needed >= int64(minFreeGB)*1e9
}

func FormatBytes(n int64) string {
	units := []string{"kB", "MB", "GB", "TB"}
	if n < 1000 {
		return fmt.Sprintf("%d bytes", n)
	}
	value := float64(n)
	unit := ""
	for _, u := range units {
		value /= 1000
		unit = u
		if value < 1000 {
			break
		}
	}
	return fmt.Sprintf("%.1f %s", value, unit)
}
