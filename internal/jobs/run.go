package jobs

import (
	"encoding/json"
	"net/url"
	"regexp"
	"time"

	"bootimus/internal/models"
)

const (
	meterInterval = time.Second
	meterIdle     = 5 * time.Second
	meterWeight   = 0.3
)

type Run struct {
	manager *Manager
	entry   *entry
}

func (r *Run) Decode(target interface{}) error {
	return json.Unmarshal([]byte(r.entry.row.Parameters), target)
}

func (r *Run) update(change func(row *models.Job)) {
	r.entry.mu.Lock()
	defer r.entry.mu.Unlock()
	change(&r.entry.row)
	r.entry.changed = true
}

func (r *Run) Stage(stage string) {
	r.update(func(row *models.Job) { row.Stage = stage })
}

func (r *Run) Detail(key, value string) {
	r.update(func(row *models.Job) {
		if row.Details == nil {
			row.Details = models.StringMap{}
		}
		row.Details[key] = value
	})
}

func (r *Run) Progress(done, total int64) {
	r.update(func(row *models.Job) {
		row.BytesDone, row.BytesTotal = done, max(total, 0)
		if total > 0 {
			row.Percent = min(100, float64(done)/float64(total)*100)
		}
		r.entry.meter.add(time.Now(), done)
	})
}

func (r *Run) WorkPath(path string) error {
	r.update(func(row *models.Job) { row.WorkPath = path })
	row := r.entry.snapshot()
	return r.manager.store.UpdateJob(&row)
}

type meter struct {
	at    time.Time
	done  int64
	speed float64
}

func (m *meter) add(now time.Time, done int64) {
	if m.at.IsZero() || done < m.done {
		*m = meter{at: now, done: done}
		return
	}
	elapsed := now.Sub(m.at)
	if elapsed < meterInterval {
		return
	}
	current := float64(done-m.done) / elapsed.Seconds()
	if m.speed == 0 {
		m.speed = current
	} else {
		m.speed = meterWeight*current + (1-meterWeight)*m.speed
	}
	m.at, m.done = now, done
}

func (m *meter) rate(now time.Time) int64 {
	if now.Sub(m.at) > meterIdle {
		return 0
	}
	return int64(m.speed)
}

var addressPattern = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s"'<>]+`)

func Redact(text string) string {
	return addressPattern.ReplaceAllStringFunc(text, func(match string) string {
		address, err := url.Parse(match)
		if err != nil {
			return "[address]"
		}
		return (&url.URL{Scheme: address.Scheme, Host: address.Host, Path: address.Path}).String()
	})
}

func Host(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return parsed.Host
}
