package admin

import (
	"fmt"
	"strconv"
	"strings"

	"bootimus/internal/diskimage"
	"bootimus/internal/jobs"
	"bootimus/internal/mirror"
	"bootimus/internal/models"
)

const diskJobsShown = 100

type MirrorJobs struct {
	Mirrors *mirror.Manager
}

var mirrorJobStates = map[string]string{
	"":                      jobs.StateSucceeded,
	mirror.StateRunning:     jobs.StateRunning,
	mirror.StateMoving:      jobs.StateRunning,
	mirror.StateOK:          jobs.StateSucceeded,
	mirror.StateFailed:      jobs.StateFailed,
	mirror.StateCancelled:   jobs.StateCancelled,
	mirror.StateInterrupted: jobs.StateInterrupted,
}

func (s MirrorJobs) Jobs() ([]jobs.Job, error) {
	mirrors, err := s.Mirrors.List()
	if err != nil {
		return nil, err
	}
	var list []jobs.Job
	for _, m := range mirrors {
		state, known := mirrorJobStates[m.Sync.State]
		moving := m.Sync.MoveTarget != ""
		if !known || m.Sync.StartedAt == nil || (m.Sync.State == "" && !moving) {
			continue
		}
		job := jobs.Job{
			ID:         fmt.Sprintf("%s:%d", m.Name, m.Sync.StartedAt.Unix()),
			Kind:       "mirror_sync",
			Target:     m.Name,
			Title:      m.Name,
			Source:     jobs.Host(m.Sync.Upstream),
			State:      state,
			BytesDone:  m.Sync.BytesDone,
			BytesTotal: m.Sync.BytesTotal,
			CreatedAt:  *m.Sync.StartedAt,
			StartedAt:  m.Sync.StartedAt,
			FinishedAt: m.Sync.FinishedAt,
		}
		if moving {
			job.Kind, job.Source = "mirror_move", ""
			job.Details = map[string]string{"destination": m.Sync.MoveTarget}
		}
		switch state {
		case jobs.StateRunning:
			job.CanCancel = true
			job.FinishedAt = nil
			job.Stage = "reading_lists"
			if m.Sync.BytesTotal > 0 {
				job.Stage = stageDownloading
				job.Percent = float64(m.Sync.BytesDone) / float64(m.Sync.BytesTotal) * 100
			}
			if moving {
				job.Stage = "moving"
			}
		case jobs.StateSucceeded:
			job.Percent = 100
		case jobs.StateFailed:
			job.Error, job.CanRetry = m.Sync.Message, true
		default:
			job.CanRetry = true
		}
		if state != jobs.StateRunning && job.FinishedAt == nil {
			job.FinishedAt = job.StartedAt
		}
		list = append(list, job)
	}
	return list, nil
}

func mirrorName(id string) string {
	name, _, _ := strings.Cut(id, ":")
	return name
}

func (s MirrorJobs) Cancel(id string) error { return s.Mirrors.CancelSync(mirrorName(id)) }

func (s MirrorJobs) Retry(id string) error {
	name := mirrorName(id)
	m, err := s.Mirrors.Get(name)
	if err != nil {
		return jobs.ErrNotFound
	}
	if m.Sync.MoveTarget != "" {
		return s.Mirrors.StartMove(name, m.Sync.MoveTarget)
	}
	return s.Mirrors.StartSync(name)
}

type DiskImageJobs struct {
	Imaging *diskimage.Manager
}

var diskJobStates = map[string]string{
	models.DiskJobStatePending:   jobs.StateQueued,
	models.DiskJobStateRunning:   jobs.StateRunning,
	models.DiskJobStateCompleted: jobs.StateSucceeded,
	models.DiskJobStateFailed:    jobs.StateFailed,
	models.DiskJobStateCancelled: jobs.StateCancelled,
}

func (s DiskImageJobs) Jobs() ([]jobs.Job, error) {
	rows, err := s.Imaging.ListJobs("", diskJobsShown)
	if err != nil {
		return nil, err
	}
	list := make([]jobs.Job, 0, len(rows))
	for _, row := range rows {
		job := jobs.Job{
			ID:         strconv.FormatUint(uint64(row.ID), 10),
			Kind:       "disk_" + row.Kind,
			Target:     row.ClientMAC,
			Title:      row.ClientMAC,
			Source:     row.ClientName,
			State:      diskJobStates[row.State],
			CreatedAt:  row.CreatedAt,
			StartedAt:  row.StartedAt,
			FinishedAt: row.FinishedAt,
			CanCancel:  row.Active(),
		}
		if row.DiskImage != nil {
			job.Title = row.DiskImage.Name
		}
		if job.Source == "" {
			job.Source = row.ClientMAC
		}
		switch job.State {
		case jobs.StateQueued:
			job.Stage = "waiting_for_client"
		case jobs.StateSucceeded:
			job.Percent = 100
		case jobs.StateFailed:
			job.Error = row.Message
		}
		if !row.Active() && job.FinishedAt == nil {
			job.FinishedAt = &row.UpdatedAt
		}
		list = append(list, job)
	}
	return list, nil
}

func (s DiskImageJobs) Cancel(id string) error {
	number, err := strconv.ParseUint(id, 10, 32)
	if err != nil {
		return jobs.ErrNotFound
	}
	return s.Imaging.Cancel(uint(number))
}

func (s DiskImageJobs) Retry(string) error { return jobs.ErrNotRetryable }
