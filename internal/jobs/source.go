package jobs

import (
	"context"
	"fmt"
	"strings"
	"time"

	"bootimus/internal/models"
)

type Source interface {
	Jobs() ([]Job, error)
	Cancel(id string) error
	Retry(id string) error
}

type namedSource struct {
	name string
	Source
}

func (m *Manager) AddSource(name string, source Source) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.sources {
		if m.sources[i].name == name {
			m.sources[i].Source = source
			return
		}
	}
	m.sources = append(m.sources, namedSource{name, source})
}

func (m *Manager) source(id string) (Source, string, error) {
	name, local, _ := strings.Cut(id, ":")
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, source := range m.sources {
		if source.name == name {
			return source.Source, local, nil
		}
	}
	return nil, "", ErrNotFound
}

func (m *Manager) external() ([]Job, error) {
	m.mu.Lock()
	sources := append([]namedSource(nil), m.sources...)
	m.mu.Unlock()
	if len(sources) == 0 {
		return nil, nil
	}
	rows, err := m.store.ListJobDismissals()
	if err != nil {
		return nil, fmt.Errorf("read dismissed jobs: %w", err)
	}
	dismissed := make(map[string]bool, len(rows))
	for _, row := range rows {
		dismissed[row.Ref] = true
	}
	oldest := time.Now().Add(-HistoryAge)
	var list []Job
	for _, source := range sources {
		found, err := source.Jobs()
		if err != nil {
			return nil, fmt.Errorf("read %s jobs: %w", source.name, err)
		}
		for _, job := range found {
			job.ID = source.name + ":" + job.ID
			job.Error = Redact(job.Error)
			expired := job.FinishedAt != nil && job.FinishedAt.Before(oldest)
			if !job.Active() && (dismissed[job.ID] || expired) {
				continue
			}
			list = append(list, job)
		}
	}
	return list, nil
}

func (m *Manager) dismissExternal(id string) error {
	list, err := m.external()
	if err != nil {
		return err
	}
	for _, job := range list {
		if job.ID != id {
			continue
		}
		if job.Active() {
			return ErrNotFinished
		}
		return m.store.SaveJobDismissal(&models.JobDismissal{Ref: id, DismissedAt: time.Now()})
	}
	return ErrNotFound
}

type HistoryTask struct {
	Store Store
}

func (HistoryTask) Name() string { return "jobs" }

func (t HistoryTask) Run(ctx context.Context, _ *models.HousekeepingSettings) (int64, error) {
	cutoff := time.Now().Add(-HistoryAge)
	removed, err := t.Store.DeleteJobsFinishedBefore(cutoff)
	if err != nil {
		return 0, err
	}
	if _, err := t.Store.DeleteJobDismissalsBefore(cutoff); err != nil {
		return removed, err
	}
	return removed, nil
}
