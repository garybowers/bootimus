package mirror

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"bootimus/internal/models"

	"github.com/robfig/cron/v3"
)

const (
	StateRunning     = "running"
	StateOK          = "ok"
	StateFailed      = "failed"
	StateCancelled   = "cancelled"
	StateInterrupted = "interrupted"

	DefaultKeepSnapshots = 4
	snapshotPrefix       = "snapshot-"
	scheduleInterval     = 30 * time.Second
	lockWait             = 2 * time.Second
	usageLifetime        = 30 * time.Second
)

var (
	ErrBusy     = errors.New("this mirror is already syncing or being changed")
	ErrNotFound = errors.New("not found")
	ErrInUse    = errors.New("in use")
)

type Store interface {
	ListPackageMirrors() ([]*models.PackageMirror, error)
	GetPackageMirror(name string) (*models.PackageMirror, error)
	CreatePackageMirror(mirror *models.PackageMirror, channels []*models.PackageChannel) error
	UpdatePackageMirror(mirror *models.PackageMirror) error
	UpdatePackageMirrorSync(id uint, status models.PackageSyncStatus) error
	DeletePackageMirror(id uint) error
	ListPackageSnapshots(mirrorID uint) ([]*models.PackageSnapshot, error)
	CreatePackageSnapshot(snapshot *models.PackageSnapshot) error
	DeletePackageSnapshot(id uint) error
	ListPackageChannels(mirrorID uint) ([]*models.PackageChannel, error)
	SavePackageChannel(channel *models.PackageChannel) error
	DeletePackageChannel(id uint) error
}

type Manager struct {
	store     Store
	root      string
	now       func() time.Time
	retryWait time.Duration

	mu      sync.Mutex
	running map[string]context.CancelFunc
	wg      sync.WaitGroup
	ctx     context.Context
	stop    context.CancelFunc

	usage map[string]measuredUsage

	routes *routeCache
}

type measuredUsage struct {
	bytes    int64
	measured time.Time
}

func NewManager(store Store, root string) *Manager {
	ctx, stop := context.WithCancel(context.Background())
	m := &Manager{
		store:     store,
		root:      root,
		now:       time.Now,
		retryWait: time.Second,
		running:   map[string]context.CancelFunc{},
		usage:     map[string]measuredUsage{},
		ctx:       ctx,
		stop:      stop,
	}
	m.routes = newRouteCache(m)
	return m
}

func (m *Manager) Root() string {
	return m.root
}

func (m *Manager) Start() {
	m.wg.Add(1)
	go m.runSchedules()
}

func (m *Manager) Stop() {
	m.stop()
	m.wg.Wait()
}

func (m *Manager) runSchedules() {
	defer m.wg.Done()
	ticker := time.NewTicker(scheduleInterval)
	defer ticker.Stop()
	last := m.now()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			now := m.now()
			m.startDue(last, now)
			m.routes.expire(now)
			last = now
		}
	}
}

func (m *Manager) startDue(last, now time.Time) {
	mirrors, err := m.store.ListPackageMirrors()
	if err != nil {
		log.Printf("Mirrors: Failed to read schedules: %v", err)
		return
	}
	for _, mirror := range mirrors {
		if !Due(mirror, last, now) {
			continue
		}
		if err := m.StartSync(mirror.Name); err != nil && !errors.Is(err, ErrBusy) {
			log.Printf("Mirrors: Failed to start scheduled sync of %s: %v", mirror.Name, err)
		}
	}
}

func Due(mirror *models.PackageMirror, last, now time.Time) bool {
	if !mirror.Enabled || mirror.Schedule == "" {
		return false
	}
	schedule, err := cron.ParseStandard(mirror.Schedule)
	if err != nil {
		return false
	}
	next := schedule.Next(last)
	return !next.IsZero() && !next.After(now)
}

func (m *Manager) dir(name string) string {
	return filepath.Join(m.root, filepath.Clean("/"+name))
}

func (m *Manager) files(name string) *blobStore {
	return &blobStore{root: m.dir(name)}
}

func (m *Manager) lock(name string) (func(), error) {
	if !ValidName(name) {
		return nil, fmt.Errorf("invalid mirror name %q", name)
	}
	dir := m.dir(name)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("create mirror directory: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0644)
	if err != nil {
		return nil, fmt.Errorf("open mirror lock: %w", err)
	}
	deadline := time.Now().Add(lockWait)
	for lockFile(f) != nil {
		if time.Now().After(deadline) {
			f.Close()
			return nil, ErrBusy
		}
		time.Sleep(50 * time.Millisecond)
	}
	return func() { f.Close() }, nil
}

func (m *Manager) isLocked(name string) bool {
	if !ValidName(name) {
		return false
	}
	f, err := os.OpenFile(filepath.Join(m.dir(name), ".lock"), os.O_RDWR, 0644)
	if err != nil {
		return false
	}
	defer f.Close()
	return lockFile(f) != nil
}

func (m *Manager) Get(name string) (*models.PackageMirror, error) {
	mirror, err := m.store.GetPackageMirror(name)
	if err != nil {
		return nil, fmt.Errorf("mirror %q: %w", name, ErrNotFound)
	}
	m.correctState(mirror)
	return mirror, nil
}

func (m *Manager) List() ([]*models.PackageMirror, error) {
	mirrors, err := m.store.ListPackageMirrors()
	if err != nil {
		return nil, fmt.Errorf("list mirrors: %w", err)
	}
	for _, mirror := range mirrors {
		m.correctState(mirror)
	}
	return mirrors, nil
}

func (m *Manager) correctState(mirror *models.PackageMirror) {
	if mirror.Sync.State == StateRunning && !m.isLocked(mirror.Name) {
		mirror.Sync.State = StateInterrupted
		mirror.Sync.Message = "The last sync was interrupted. The next one carries on from where it stopped."
	}
}

func (m *Manager) Create(mirror *models.PackageMirror) error {
	Normalise(mirror)
	if err := Validate(mirror); err != nil {
		return err
	}
	if _, err := m.store.GetPackageMirror(mirror.Name); err == nil {
		return fmt.Errorf("a mirror called %q already exists", mirror.Name)
	}
	mirror.ID = 0
	mirror.Sync = models.PackageSyncStatus{}
	channels := make([]*models.PackageChannel, len(DefaultChannels))
	for i, name := range DefaultChannels {
		channels[i] = &models.PackageChannel{Name: name, Follow: i == 0}
	}
	if err := m.store.CreatePackageMirror(mirror, channels); err != nil {
		return fmt.Errorf("create mirror: %w", err)
	}
	return nil
}

func (m *Manager) Update(mirror *models.PackageMirror) error {
	existing, err := m.Get(mirror.Name)
	if err != nil {
		return err
	}
	Normalise(mirror)
	if err := Validate(mirror); err != nil {
		return err
	}
	if mirror.Format != existing.Format {
		return errors.New("the format of a mirror cannot change; add a new mirror instead")
	}
	mirror.ID = existing.ID
	if err := m.store.UpdatePackageMirror(mirror); err != nil {
		return fmt.Errorf("update mirror: %w", err)
	}
	m.routes.forget(mirror.Name)
	return nil
}

func (m *Manager) Remove(name string) error {
	mirror, err := m.Get(name)
	if err != nil {
		return err
	}
	unlock, err := m.lock(name)
	if err != nil {
		return err
	}
	if err := m.store.DeletePackageMirror(mirror.ID); err != nil {
		unlock()
		return fmt.Errorf("remove mirror: %w", err)
	}
	m.routes.forget(name)
	m.forgetUsage(name)
	dir := m.dir(name)
	for _, sub := range []string{"pool", "snapshots", "tmp", "keys"} {
		if err := os.RemoveAll(filepath.Join(dir, sub)); err != nil {
			unlock()
			return fmt.Errorf("remove mirror files: %w", err)
		}
	}
	unlock()
	if err := os.Remove(filepath.Join(dir, ".lock")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove mirror files: %w", err)
	}
	_ = os.Remove(dir)
	return nil
}

func (m *Manager) Snapshots(name string) ([]*models.PackageSnapshot, error) {
	mirror, err := m.Get(name)
	if err != nil {
		return nil, err
	}
	snapshots, err := m.store.ListPackageSnapshots(mirror.ID)
	if err != nil {
		return nil, fmt.Errorf("list snapshots: %w", err)
	}
	return snapshots, nil
}

func (m *Manager) Channels(name string) ([]*models.PackageChannel, error) {
	mirror, err := m.Get(name)
	if err != nil {
		return nil, err
	}
	channels, err := m.store.ListPackageChannels(mirror.ID)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}
	return channels, nil
}

func (m *Manager) channel(name, channel string) (*models.PackageChannel, error) {
	channels, err := m.Channels(name)
	if err != nil {
		return nil, err
	}
	for _, c := range channels {
		if c.Name == channel {
			return c, nil
		}
	}
	return nil, fmt.Errorf("channel %q: %w", channel, ErrNotFound)
}

func (m *Manager) FindSnapshot(name, ref string) (*models.PackageSnapshot, error) {
	snapshots, err := m.Snapshots(name)
	if err != nil {
		return nil, err
	}
	if len(snapshots) == 0 {
		return nil, fmt.Errorf("mirror %q has no snapshots yet; sync it first", name)
	}
	if ref == "" || ref == "latest" {
		return snapshots[0], nil
	}
	var id uint
	if n, err := strconv.ParseUint(strings.TrimPrefix(ref, snapshotPrefix), 10, 32); err == nil {
		id = uint(n)
	} else {
		channel, err := m.channel(name, ref)
		if err != nil {
			return nil, fmt.Errorf("snapshot %q: %w", ref, ErrNotFound)
		}
		if channel.SnapshotID == nil {
			return nil, fmt.Errorf("channel %q has no snapshot yet", ref)
		}
		id = *channel.SnapshotID
	}
	for _, snapshot := range snapshots {
		if snapshot.ID == id {
			return snapshot, nil
		}
	}
	return nil, fmt.Errorf("snapshot %q: %w", ref, ErrNotFound)
}

func (m *Manager) SaveChannel(name, channel string, follow bool) (*models.PackageChannel, error) {
	mirror, err := m.Get(name)
	if err != nil {
		return nil, err
	}
	if !ValidName(channel) || strings.HasPrefix(channel, snapshotPrefix) || channel == "latest" || isNumber(channel) {
		return nil, fmt.Errorf("channel names use lowercase letters, digits, dots, dashes and underscores, and cannot be a number, \"latest\" or start with %q", snapshotPrefix)
	}
	c, err := m.channel(name, channel)
	if errors.Is(err, ErrNotFound) {
		c = &models.PackageChannel{MirrorID: mirror.ID, Name: channel}
	} else if err != nil {
		return nil, err
	}
	c.Follow = follow
	if err := m.store.SavePackageChannel(c); err != nil {
		return nil, fmt.Errorf("save channel: %w", err)
	}
	m.routes.forget(name)
	if !follow || c.SnapshotID != nil {
		return c, nil
	}
	latest, err := m.Promote(name, channel, "latest")
	if errors.Is(err, ErrNotFound) {
		return c, nil
	}
	return latest, err
}

func isNumber(s string) bool {
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil
}

func (m *Manager) DeleteChannel(name, channel string) error {
	c, err := m.channel(name, channel)
	if err != nil {
		return err
	}
	if err := m.store.DeletePackageChannel(c.ID); err != nil {
		return fmt.Errorf("delete channel: %w", err)
	}
	m.routes.forget(name)
	return nil
}

func (m *Manager) Promote(name, channel, ref string) (*models.PackageChannel, error) {
	c, err := m.channel(name, channel)
	if err != nil {
		return nil, err
	}
	snapshot, err := m.FindSnapshot(name, ref)
	if err != nil {
		return nil, err
	}
	if _, err := m.files(name).readManifest(snapshot.Digest); err != nil {
		return nil, fmt.Errorf("snapshot %d cannot be used: %w", snapshot.ID, err)
	}
	return c, m.move(name, c, snapshot.ID)
}

func (m *Manager) Rollback(name, channel string) (*models.PackageChannel, error) {
	c, err := m.channel(name, channel)
	if err != nil {
		return nil, err
	}
	if c.PreviousID == nil {
		return nil, fmt.Errorf("channel %q has no earlier snapshot to go back to", channel)
	}
	return m.Promote(name, channel, strconv.FormatUint(uint64(*c.PreviousID), 10))
}

func (m *Manager) move(name string, c *models.PackageChannel, snapshotID uint) error {
	if c.SnapshotID != nil && *c.SnapshotID == snapshotID {
		return nil
	}
	now := m.now().UTC().Truncate(time.Second)
	c.PreviousID, c.SnapshotID, c.MovedAt = c.SnapshotID, &snapshotID, &now
	if err := m.store.SavePackageChannel(c); err != nil {
		return fmt.Errorf("move channel: %w", err)
	}
	m.routes.forget(name)
	return nil
}

func (m *Manager) DeleteSnapshot(name string, id uint) (int64, error) {
	mirror, err := m.Get(name)
	if err != nil {
		return 0, err
	}
	snapshot, err := m.FindSnapshot(name, strconv.FormatUint(uint64(id), 10))
	if err != nil {
		return 0, err
	}
	channels, err := m.Channels(name)
	if err != nil {
		return 0, err
	}
	for _, c := range channels {
		if c.SnapshotID != nil && *c.SnapshotID == snapshot.ID {
			return 0, fmt.Errorf("snapshot %d is %w by the %s channel", snapshot.ID, ErrInUse, c.Name)
		}
	}
	unlock, err := m.lock(name)
	if err != nil {
		return 0, err
	}
	defer unlock()
	if err := m.store.DeletePackageSnapshot(snapshot.ID); err != nil {
		return 0, fmt.Errorf("delete snapshot: %w", err)
	}
	return m.prune(mirror)
}

func (m *Manager) Prune(name string) (int64, error) {
	mirror, err := m.Get(name)
	if err != nil {
		return 0, err
	}
	unlock, err := m.lock(name)
	if err != nil {
		return 0, err
	}
	defer unlock()
	if err := m.applyRetention(mirror); err != nil {
		return 0, err
	}
	if err := m.files(name).clearTmp(); err != nil {
		return 0, fmt.Errorf("clear unfinished downloads: %w", err)
	}
	return m.prune(mirror)
}

func (m *Manager) applyRetention(mirror *models.PackageMirror) error {
	if mirror.KeepSnapshots <= 0 {
		return nil
	}
	snapshots, err := m.store.ListPackageSnapshots(mirror.ID)
	if err != nil {
		return fmt.Errorf("list snapshots: %w", err)
	}
	channels, err := m.store.ListPackageChannels(mirror.ID)
	if err != nil {
		return fmt.Errorf("list channels: %w", err)
	}
	var protected []uint
	for _, c := range channels {
		for _, id := range []*uint{c.SnapshotID, c.PreviousID} {
			if id != nil {
				protected = append(protected, *id)
			}
		}
	}
	for i, snapshot := range snapshots {
		if i < mirror.KeepSnapshots || slices.Contains(protected, snapshot.ID) {
			continue
		}
		if err := m.store.DeletePackageSnapshot(snapshot.ID); err != nil {
			return fmt.Errorf("delete old snapshot: %w", err)
		}
	}
	return nil
}

func (m *Manager) prune(mirror *models.PackageMirror) (int64, error) {
	snapshots, err := m.store.ListPackageSnapshots(mirror.ID)
	if err != nil {
		return 0, fmt.Errorf("list snapshots: %w", err)
	}
	digests := make([]string, len(snapshots))
	for i, snapshot := range snapshots {
		digests[i] = snapshot.Digest
	}
	_, freed, err := m.files(mirror.Name).prune(digests)
	m.forgetUsage(mirror.Name)
	return freed, err
}

func (m *Manager) Usage(name string) int64 {
	if !ValidName(name) {
		return 0
	}
	m.mu.Lock()
	cached, ok := m.usage[name]
	m.mu.Unlock()
	if ok && time.Since(cached.measured) < usageLifetime {
		return cached.bytes
	}
	bytes := m.files(name).usage()
	m.mu.Lock()
	m.usage[name] = measuredUsage{bytes: bytes, measured: time.Now()}
	m.mu.Unlock()
	return bytes
}

func (m *Manager) forgetUsage(name string) {
	m.mu.Lock()
	delete(m.usage, name)
	m.mu.Unlock()
}
