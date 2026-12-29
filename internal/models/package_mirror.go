package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"
)

type PackageMirrorConfig struct {
	Format           string      `json:"format"`
	Upstreams        StringSlice `gorm:"type:text" json:"upstreams"`
	Repositories     StringSlice `gorm:"type:text" json:"repositories"`
	Components       StringSlice `gorm:"type:text" json:"components,omitempty"`
	Architectures    StringSlice `gorm:"type:text" json:"architectures"`
	Layout           string      `json:"layout,omitempty"`
	VerifySignatures bool        `json:"verify_signatures"`
	Keyring          string      `gorm:"type:text" json:"keyring,omitempty"`
	KeyURLs          StringSlice `gorm:"type:text" json:"key_urls,omitempty"`
	TrustedKeys      StringSlice `gorm:"type:text" json:"trusted_keys,omitempty"`
	KeyringPackage   string      `json:"keyring_package,omitempty"`
	AllowExpired     bool        `json:"allow_expired,omitempty"`
	ClientKey        string      `json:"client_key,omitempty"`
	Archive          string      `json:"archive,omitempty"`
}

type PackageMirrorPreset struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	SizeHint string `json:"size_hint,omitempty"`
	Notes    string `json:"notes,omitempty"`
	PackageMirrorConfig
}

type PackageMirrorPresets []PackageMirrorPreset

func (p PackageMirrorPresets) Value() (driver.Value, error) {
	if len(p) == 0 {
		return "[]", nil
	}
	data, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return string(data), nil
}

func (p *PackageMirrorPresets) Scan(value interface{}) error {
	var data []byte
	switch v := value.(type) {
	case nil:
		*p = nil
		return nil
	case []byte:
		data = v
	case string:
		data = []byte(v)
	default:
		return fmt.Errorf("scan package mirror presets: unexpected type %T", value)
	}
	if len(data) == 0 {
		*p = nil
		return nil
	}
	return json.Unmarshal(data, p)
}

type PackageMirror struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	Name    string `gorm:"uniqueIndex;not null" json:"name"`
	Preset  string `json:"preset,omitempty"`
	Enabled bool   `json:"enabled"`

	Location string `gorm:"default:default" json:"location"`
	Leftover string `json:"-"`

	PackageMirrorConfig

	Schedule      string `json:"schedule"`
	Parallel      int    `json:"parallel"`
	BandwidthMbps int    `json:"bandwidth_mbps"`
	KeepSnapshots int    `json:"keep_snapshots"`
	MinFreeGB     int    `json:"min_free_gb"`

	Sync PackageSyncStatus `gorm:"embedded;embeddedPrefix:sync_" json:"sync"`
}

type PackageLocation struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Name      string    `gorm:"uniqueIndex;not null" json:"name"`
	Path      string    `gorm:"not null" json:"path"`
	Token     string    `gorm:"not null" json:"-"`
}

type PackageSyncStatus struct {
	State      string     `json:"state"`
	Message    string     `gorm:"type:text" json:"message,omitempty"`
	Upstream   string     `json:"upstream,omitempty"`
	MoveTarget string     `json:"move_target,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	SuccessAt  *time.Time `json:"success_at,omitempty"`
	FilesDone  int64      `json:"files_done"`
	FilesTotal int64      `json:"files_total"`
	BytesDone  int64      `json:"bytes_done"`
	BytesTotal int64      `json:"bytes_total"`
}

type PackageSnapshot struct {
	ID           uint      `gorm:"primarykey" json:"id"`
	CreatedAt    time.Time `json:"created_at"`
	MirrorID     uint      `gorm:"index;not null" json:"mirror_id"`
	Digest       string    `gorm:"not null" json:"digest"`
	FileCount    int       `json:"file_count"`
	PackageCount int       `json:"package_count"`
	Bytes        int64     `json:"bytes"`
	NewBytes     int64     `json:"new_bytes"`
	Verified     bool      `json:"verified"`
}

type PackageChannel struct {
	ID         uint       `gorm:"primarykey" json:"id"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	MirrorID   uint       `gorm:"uniqueIndex:idx_package_channel;not null" json:"mirror_id"`
	Name       string     `gorm:"uniqueIndex:idx_package_channel;not null" json:"name"`
	SnapshotID *uint      `json:"snapshot_id"`
	PreviousID *uint      `json:"previous_id"`
	MovedAt    *time.Time `json:"moved_at"`
	Follow     bool       `json:"follow"`
	Blocked    string     `gorm:"type:text" json:"blocked,omitempty"`
	Digest     string     `json:"-"`
}

type PackagePin struct {
	ID         uint        `gorm:"primarykey" json:"id"`
	CreatedAt  time.Time   `json:"created_at"`
	UpdatedAt  time.Time   `json:"updated_at"`
	MirrorID   uint        `gorm:"uniqueIndex:idx_package_pin;not null" json:"mirror_id"`
	Channel    string      `gorm:"uniqueIndex:idx_package_pin;not null" json:"channel"`
	Name       string      `gorm:"uniqueIndex:idx_package_pin;not null" json:"name"`
	Version    string      `gorm:"not null" json:"version"`
	Kind       string      `gorm:"not null" json:"kind"`
	Note       string      `gorm:"type:text" json:"note,omitempty"`
	CreatedBy  string      `json:"created_by,omitempty"`
	Newest     string      `json:"newest,omitempty"`
	Superseded bool        `json:"superseded"`
	Digest     string      `json:"-"`
	Accepted   StringSlice `gorm:"type:text" json:"-"`
}
