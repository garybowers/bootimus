package models

import "time"

type Job struct {
	ID         uint       `gorm:"primarykey" json:"id"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	Kind       string     `gorm:"index:idx_jobs_kind_target;not null" json:"kind"`
	Target     string     `gorm:"index:idx_jobs_kind_target;not null" json:"target"`
	Title      string     `json:"title"`
	Source     string     `json:"source"`
	State      string     `gorm:"index;not null" json:"state"`
	Stage      string     `json:"stage"`
	BytesDone  int64      `json:"bytes_done"`
	BytesTotal int64      `json:"bytes_total"`
	Percent    float64    `json:"percent"`
	Error      string     `gorm:"type:text" json:"error"`
	Details    StringMap  `gorm:"type:text" json:"details"`
	Parameters string     `gorm:"type:text" json:"-"`
	WorkPath   string     `gorm:"type:text" json:"-"`
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `gorm:"index" json:"finished_at"`
}

type JobDismissal struct {
	Ref         string    `gorm:"primarykey" json:"ref"`
	DismissedAt time.Time `gorm:"index" json:"dismissed_at"`
}
