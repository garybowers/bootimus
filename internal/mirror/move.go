package mirror

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"bootimus/internal/models"
)

type storedFile struct {
	rel  string
	sum  string
	size int64
	kept bool
}

func (m *Manager) StartMove(name, target string) error {
	mirror, err := m.Get(name)
	if err != nil {
		return err
	}
	if err := m.checkMove(mirror, target); err != nil {
		return err
	}
	return m.background(name, m.movingStatus(target), func(ctx context.Context) {
		if err := m.moveLocked(ctx, name, target, nil); err != nil {
			log.Printf("Mirrors: Moving %s to storage location %s failed: %v", name, target, err)
			return
		}
		log.Printf("Mirrors: Moved %s to storage location %s", name, target)
	})
}

func (m *Manager) Move(ctx context.Context, name, target string, report func(models.PackageSyncStatus)) error {
	mirror, err := m.Get(name)
	if err != nil {
		return err
	}
	if err := m.checkMove(mirror, target); err != nil {
		return err
	}
	unlock, err := m.lock(name)
	if err != nil {
		return err
	}
	defer unlock()
	return m.moveLocked(ctx, name, target, report)
}

func (m *Manager) checkMove(mirror *models.PackageMirror, target string) error {
	if mirror.Location == target {
		return fmt.Errorf("mirror %q is already stored in %q", mirror.Name, target)
	}
	if _, err := m.openAt(mirror.Location, mirror.Name); err != nil {
		return err
	}
	_, err := m.base(target)
	return err
}

func (m *Manager) movingStatus(target string) func(*models.PackageMirror) models.PackageSyncStatus {
	return func(mirror *models.PackageMirror) models.PackageSyncStatus {
		started := m.now()
		return models.PackageSyncStatus{
			State:      StateMoving,
			Message:    fmt.Sprintf("Moving to %s", target),
			Upstream:   mirror.Sync.Upstream,
			MoveTarget: target,
			StartedAt:  &started,
			SuccessAt:  mirror.Sync.SuccessAt,
		}
	}
}

func (m *Manager) moveLocked(ctx context.Context, name, target string, report func(models.PackageSyncStatus)) error {
	mirror, err := m.store.GetPackageMirror(name)
	if err != nil {
		return fmt.Errorf("mirror %q: %w", name, ErrNotFound)
	}
	return m.supervise(mirror, &progress{status: m.movingStatus(target)(mirror)}, report, func(p *progress) error {
		from := mirror.Location
		err := m.runMove(ctx, mirror, target, p)
		stopped := ctx.Err() != nil
		if err != nil && mirror.Location == from && m.ctx.Err() == nil {
			if discardErr := m.discardLeftover(mirror); discardErr != nil {
				log.Printf("Mirrors: Failed to tidy up after moving %s: %v", name, discardErr)
			}
		}
		finished := m.now()
		p.update(func(s *models.PackageSyncStatus) {
			s.FinishedAt = &finished
			switch {
			case err != nil && stopped:
				s.State, s.Message = StateCancelled, fmt.Sprintf("The move was stopped. The mirror is still stored in %s.", from)
				err = ctx.Err()
			case err != nil:
				s.State, s.Message = StateFailed, fmt.Sprintf("The move failed, so the mirror is still stored in %s: %v", from, err)
			default:
				s.State = StateOK
				if s.SuccessAt == nil {
					s.State = ""
				}
				s.Message = strings.TrimSpace(fmt.Sprintf("Moved to %s. %s", target, s.Message))
			}
		})
		return err
	})
}

func (m *Manager) runMove(ctx context.Context, mirror *models.PackageMirror, target string, p *progress) error {
	if mirror.Location == target {
		return fmt.Errorf("mirror %q is already stored in %q", mirror.Name, target)
	}
	source, err := m.openAt(mirror.Location, mirror.Name)
	if err != nil {
		return err
	}
	if mirror.Leftover != target {
		if err := m.discardLeftover(mirror); err != nil {
			return err
		}
	}
	destination, err := m.claim(target, mirror.Name)
	if err != nil {
		return err
	}
	if sameFolder(source.root, destination.root) {
		return fmt.Errorf("%s and %s are the same folder", source.root, destination.root)
	}
	if err := m.relocate(mirror, mirror.Location, target); err != nil {
		return err
	}
	damaged, err := m.copyFiles(ctx, mirror, source, destination, p)
	if err != nil {
		return err
	}
	if err := flush(destination.root); err != nil {
		return fmt.Errorf("write %s to disk: %w", destination.root, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	old := mirror.Location
	if err := m.relocate(mirror, target, old); err != nil {
		return err
	}
	m.routes.forget(mirror.Name)
	m.forgetUsage(mirror.Name)

	notice := ""
	if damaged > 0 {
		notice = fmt.Sprintf("%d damaged files were left out; sync the mirror to download them again.", damaged)
	}
	p.update(func(s *models.PackageSyncStatus) { s.Message = "Deleting the old copy" })
	select {
	case <-time.After(m.moveGrace):
	case <-m.ctx.Done():
	}
	if err := m.discardLeftover(mirror); err != nil {
		log.Printf("Mirrors: Failed to delete the old copy of %s: %v", mirror.Name, err)
		notice = strings.TrimSpace(notice + " The old copy could not be deleted; the next sync tries again.")
	}
	p.update(func(s *models.PackageSyncStatus) { s.Message = notice })
	return nil
}

func (m *Manager) relocate(mirror *models.PackageMirror, location, leftover string) error {
	if err := m.store.SetPackageMirrorLocation(mirror.ID, location, leftover); err != nil {
		return fmt.Errorf("save where the mirror is stored: %w", err)
	}
	mirror.Location, mirror.Leftover = location, leftover
	return nil
}

func (m *Manager) discardLeftover(mirror *models.PackageMirror) error {
	if mirror.Leftover == "" {
		return nil
	}
	if mirror.Leftover != mirror.Location {
		store, err := m.openAt(mirror.Leftover, mirror.Name)
		if errors.Is(err, ErrUnavailable) || errors.Is(err, ErrNotFound) {
			log.Printf("Mirrors: Files of %s may be left behind: %v", mirror.Name, err)
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(store.root, mirrorMarker)); err == nil || mirror.Leftover == DefaultLocation {
			if err := store.remove(); err != nil {
				return fmt.Errorf("delete files left behind by a move: %w", err)
			}
		}
	}
	return m.relocate(mirror, mirror.Location, "")
}

func (s *blobStore) files() ([]storedFile, error) {
	var files []storedFile
	for _, top := range []string{"pool", "snapshots"} {
		err := filepath.WalkDir(filepath.Join(s.root, top), func(p string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			sum := d.Name()
			if top == "snapshots" {
				sum = strings.TrimSuffix(sum, ".gz")
			}
			if !validSHA256(sum) {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(s.root, p)
			if err != nil {
				return err
			}
			file := storedFile{rel: rel, size: info.Size()}
			if top == "pool" {
				file.sum = sum
			}
			files = append(files, file)
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("list the mirror's files: %w", err)
		}
	}
	return files, nil
}

func (m *Manager) copyFiles(ctx context.Context, mirror *models.PackageMirror, source, destination *blobStore, p *progress) (int, error) {
	files, err := source.files()
	if err != nil {
		return 0, err
	}
	if err := errors.Join(destination.clearTmp(), destination.prepare()); err != nil {
		return 0, err
	}
	var pending []storedFile
	var total int64
	for _, file := range files {
		info, err := os.Stat(filepath.Join(destination.root, file.rel))
		file.kept = err == nil && file.sum != "" && info.Mode().IsRegular() && info.Size() == file.size
		pending = append(pending, file)
		if !file.kept {
			total += file.size
		}
	}
	linked := len(pending) > 0 && destination.canLink(source, pending[0])
	if total > 0 && !linked {
		free, err := freeSpace(destination.root)
		if err != nil {
			return 0, err
		}
		if !fits(total, free, mirror.MinFreeGB) {
			return 0, fmt.Errorf("not enough disk space: this move needs %s and must leave %d GB free, but only %s is available",
				FormatBytes(total), mirror.MinFreeGB, FormatBytes(free))
		}
	}
	p.update(func(s *models.PackageSyncStatus) { s.FilesTotal, s.BytesTotal = int64(len(pending)), total })

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	queue := make(chan storedFile)
	var workers sync.WaitGroup
	var mu sync.Mutex
	damaged := 0
	for range max(mirror.Parallel, 1) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for file := range queue {
				err := destination.take(ctx, source, file, p)
				var broken *damagedError
				if errors.As(err, &broken) {
					log.Printf("Mirrors: Left out of the move of %s: %v", mirror.Name, err)
					mu.Lock()
					damaged++
					mu.Unlock()
				} else if err != nil {
					cancel(err)
					continue
				}
				p.files.Add(1)
			}
		}()
	}
feed:
	for _, file := range pending {
		select {
		case queue <- file:
		case <-ctx.Done():
			break feed
		}
	}
	close(queue)
	workers.Wait()
	return damaged, context.Cause(ctx)
}

var linkFile = os.Link

type damagedError struct{ path string }

func (e *damagedError) Error() string { return e.path + " is damaged" }

func (s *blobStore) canLink(source *blobStore, file storedFile) bool {
	probe := filepath.Join(s.tmpDir(), "link-test")
	if err := linkFile(filepath.Join(source.root, file.rel), probe); err != nil {
		return false
	}
	return os.Remove(probe) == nil
}

func (s *blobStore) take(ctx context.Context, source *blobStore, file storedFile, p *progress) error {
	from, to := filepath.Join(source.root, file.rel), filepath.Join(s.root, file.rel)
	if file.kept && sameContents(ctx, to, file.sum) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(to), 0755); err != nil {
		return fmt.Errorf("create pool directory: %w", err)
	}
	if err := os.Remove(to); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("replace an unfinished copy: %w", err)
	}
	if err := linkFile(from, to); err == nil {
		p.bytes.Add(file.size)
		return nil
	}
	in, err := os.Open(from)
	if err != nil {
		return fmt.Errorf("read mirror file: %w", err)
	}
	defer in.Close()
	w, err := s.create()
	if err != nil {
		return err
	}
	if _, err := io.Copy(io.MultiWriter(w, counted(func(n int) { p.bytes.Add(int64(n)) })), stoppable{ctx, in}); err != nil {
		w.abort()
		return fmt.Errorf("copy mirror file: %w", err)
	}
	if w.size != file.size || (file.sum != "" && w.sum() != file.sum) {
		w.abort()
		return &damagedError{path: from}
	}
	return w.commitAs(to)
}

func sameContents(ctx context.Context, path, sum string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	digest := sha256.New()
	_, err = io.Copy(digest, stoppable{ctx, f})
	return err == nil && hex.EncodeToString(digest.Sum(nil)) == sum
}

type counted func(int)

func (c counted) Write(p []byte) (int, error) {
	c(len(p))
	return len(p), nil
}

type stoppable struct {
	ctx context.Context
	io.Reader
}

func (s stoppable) Read(p []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.Reader.Read(p)
}
