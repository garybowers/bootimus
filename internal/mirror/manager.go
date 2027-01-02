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
	StateMoving      = "moving"
	StateOK          = "ok"
	StateFailed      = "failed"
	StateCancelled   = "cancelled"
	StateInterrupted = "interrupted"

	DefaultKeepSnapshots = 4
	snapshotPrefix       = "snapshot-"
	stopTimeout          = 10 * time.Second
	scheduleInterval     = 30 * time.Second
	lockWait             = 2 * time.Second
	usageLifetime        = 30 * time.Second
)

var (
	ErrBusy     = errors.New("this mirror is already syncing or being changed")
	ErrNotFound = errors.New("not found")
	ErrEmpty    = errors.New("no snapshot yet")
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
	ListPackagePins(mirrorID uint) ([]*models.PackagePin, error)
	SavePackagePins(channel *models.PackageChannel, save []*models.PackagePin, remove []uint) error
	SetPackageMirrorLocation(id uint, location, leftover string) error
	ListPackageLocations() ([]*models.PackageLocation, error)
	SavePackageLocation(location *models.PackageLocation) error
	DeletePackageLocation(id uint) error
}

type Manager struct {
	store     Store
	root      string
	reserved  []Reserved
	now       func() time.Time
	retryWait time.Duration
	moveGrace time.Duration

	mu      sync.Mutex
	running map[string]context.CancelFunc
	wg      sync.WaitGroup
	ctx     context.Context
	stop    context.CancelFunc

	usage map[string]measuredUsage

	routes    *routeCache
	libraries *libraryCache
	archives  map[string]archivedIndex
	presets   func() ([]Preset, error)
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
		moveGrace: routeLifetime + time.Second,
		running:   map[string]context.CancelFunc{},
		usage:     map[string]measuredUsage{},
		ctx:       ctx,
		stop:      stop,
		libraries: newLibraryCache(),
		archives:  map[string]archivedIndex{},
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
	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(stopTimeout):
		log.Printf("Mirrors: Some work did not stop in time, and carries on at the next sync")
	}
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
	if mirror.Location == "" {
		mirror.Location = DefaultLocation
	}
	active := func() bool { return mirror.Sync.State == StateRunning || mirror.Sync.State == StateMoving }
	if !active() || m.isLocked(mirror.Name) {
		return
	}
	if fresh, err := m.store.GetPackageMirror(mirror.Name); err == nil {
		mirror.Sync = fresh.Sync
		if fresh.Location != "" {
			mirror.Location = fresh.Location
		}
		if !active() || m.isLocked(mirror.Name) {
			return
		}
	}
	message := "The last sync was interrupted. The next one carries on from where it stopped."
	if mirror.Sync.State == StateMoving {
		message = fmt.Sprintf("The move was interrupted. The mirror is stored in %s. Move it again to carry on from where it stopped.", mirror.Location)
	}
	mirror.Sync.State, mirror.Sync.Message = StateInterrupted, message
}

func (m *Manager) Create(mirror *models.PackageMirror, manual bool) error {
	Normalise(mirror)
	if err := Validate(mirror); err != nil {
		return err
	}
	if _, err := m.store.GetPackageMirror(mirror.Name); err == nil {
		return fmt.Errorf("a mirror called %q already exists", mirror.Name)
	}
	mirror.ID, mirror.Leftover = 0, ""
	mirror.Sync = models.PackageSyncStatus{}
	if _, err := m.claim(mirror.Location, mirror.Name); err != nil {
		return err
	}
	channels := make([]*models.PackageChannel, len(DefaultChannels))
	for i, name := range DefaultChannels {
		channels[i] = &models.PackageChannel{Name: name, Follow: i == 0 || !manual}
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
	if mirror.Location != existing.Location {
		return errors.New("move the mirror to change where it is stored")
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

func (m *Manager) SettingsChanged(name string) {
	m.routes.forget(name)
}

func (m *Manager) Remove(name string, force bool) error {
	if _, err := m.Get(name); err != nil {
		return err
	}
	unlock, err := m.lock(name)
	if err != nil {
		return err
	}
	mirror, err := m.store.GetPackageMirror(name)
	if err != nil {
		unlock()
		return fmt.Errorf("mirror %q: %w", name, ErrNotFound)
	}
	store, err := m.openAt(mirror.Location, name)
	if err != nil && !(force && (errors.Is(err, ErrUnavailable) || errors.Is(err, ErrNotFound))) {
		unlock()
		return err
	}
	if err := m.discardLeftover(mirror); err != nil && !force {
		unlock()
		return err
	}
	if err := m.store.DeletePackageMirror(mirror.ID); err != nil {
		unlock()
		return fmt.Errorf("remove mirror: %w", err)
	}
	m.routes.forget(name)
	m.forgetUsage(name)
	if store != nil {
		if err := store.remove(); err != nil {
			unlock()
			return fmt.Errorf("remove mirror files: %w", err)
		}
	}
	unlock()
	dir := m.dir(name)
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
		return nil, fmt.Errorf("mirror %q has %w; sync it first", name, ErrEmpty)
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
			return nil, fmt.Errorf("channel %q has %w; promote one to it first", ref, ErrEmpty)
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
	if err := CheckChannelName(channel); err != nil {
		return nil, err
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
	if errors.Is(err, ErrEmpty) || errors.Is(err, ErrBusy) {
		return c, nil
	}
	return latest, err
}

func CheckChannelName(channel string) error {
	if !ValidName(channel) || strings.HasPrefix(channel, snapshotPrefix) || channel == "latest" || isNumber(channel) {
		return fmt.Errorf("channel names use lowercase letters, digits, dots, dashes and underscores, and cannot be a number, \"latest\" or start with %q", snapshotPrefix)
	}
	return nil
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
	return m.PromoteWith(m.ctx, name, channel, ref, false)
}

func (m *Manager) PromoteWith(ctx context.Context, name, channel, ref string, force bool) (*models.PackageChannel, error) {
	mirror, err := m.Get(name)
	if err != nil {
		return nil, err
	}
	pins, err := m.store.ListPackagePins(mirror.ID)
	if err != nil {
		return nil, fmt.Errorf("list held packages: %w", err)
	}
	if len(pinsOf(pins, channel)) > 0 && mirror.Format != FormatAPT {
		unlock, err := m.lock(name)
		if err != nil {
			return nil, err
		}
		defer unlock()
	}
	c, err := m.channel(name, channel)
	if err != nil {
		return nil, err
	}
	snapshot, err := m.FindSnapshot(name, ref)
	if err != nil {
		return nil, err
	}
	store, err := m.open(name)
	if err != nil {
		return nil, err
	}
	if _, err := store.readManifest(snapshot.Digest); err != nil {
		return nil, fmt.Errorf("snapshot %d cannot be used: %w", snapshot.ID, err)
	}
	if err := m.settle(ctx, mirror, store, c, snapshot, force); err != nil {
		return nil, err
	}
	return c, nil
}

func (m *Manager) Rollback(name, channel string) (*models.PackageChannel, error) {
	return m.RollbackWith(m.ctx, name, channel, false)
}

func (m *Manager) RollbackWith(ctx context.Context, name, channel string, force bool) (*models.PackageChannel, error) {
	c, err := m.channel(name, channel)
	if err != nil {
		return nil, err
	}
	if c.PreviousID == nil {
		return nil, fmt.Errorf("channel %q has no earlier snapshot to go back to", channel)
	}
	return m.PromoteWith(ctx, name, channel, strconv.FormatUint(uint64(*c.PreviousID), 10), force)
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
	if _, err := m.open(name); err != nil {
		return 0, err
	}
	if err := m.store.DeletePackageSnapshot(snapshot.ID); err != nil {
		return 0, fmt.Errorf("delete snapshot: %w", err)
	}
	return m.prune(mirror)
}

func (m *Manager) Prune(name string) (int64, error) {
	if _, err := m.Get(name); err != nil {
		return 0, err
	}
	unlock, err := m.lock(name)
	if err != nil {
		return 0, err
	}
	defer unlock()
	mirror, err := m.Get(name)
	if err != nil {
		return 0, err
	}
	store, err := m.open(name)
	if err != nil {
		return 0, err
	}
	if err := m.discardLeftover(mirror); err != nil {
		return 0, err
	}
	if err := m.applyRetention(mirror); err != nil {
		return 0, err
	}
	if err := store.clearTmp(); err != nil {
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
	channels, err := m.store.ListPackageChannels(mirror.ID)
	if err != nil {
		return 0, fmt.Errorf("list channels: %w", err)
	}
	pins, err := m.store.ListPackagePins(mirror.ID)
	if err != nil {
		return 0, fmt.Errorf("list held packages: %w", err)
	}
	for _, c := range channels {
		if c.Digest != "" {
			digests = append(digests, c.Digest)
		}
	}
	for _, pin := range pins {
		if pin.Digest != "" {
			digests = append(digests, pin.Digest)
		}
	}
	store, err := m.open(mirror.Name)
	if err != nil {
		return 0, err
	}
	_, freed, err := store.prune(digests)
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
	store, err := m.open(name)
	if err != nil {
		return 0
	}
	bytes := store.usage()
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
