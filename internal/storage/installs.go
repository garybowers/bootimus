package storage

import (
	"errors"
	"time"

	"bootimus/internal/models"

	"gorm.io/gorm"
)

var ErrInstallRunning = errors.New("an install is already running on this machine; cancel it first")

var openInstallStates = []string{models.InstallStateWaiting, models.InstallStateBooted, models.InstallStateInstalling}

func placeInstallOrder(db *gorm.DB, rec *models.InstallRecord) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var running int64
		if err := tx.Model(&models.InstallRecord{}).
			Where("mac_address = ? AND ordered = ? AND state = ?", rec.MACAddress, true, models.InstallStateInstalling).
			Count(&running).Error; err != nil {
			return err
		}
		if running > 0 {
			return ErrInstallRunning
		}
		if err := cancelInstallOrders(tx.Where("mac_address = ?", rec.MACAddress), "replaced by a newer install"); err != nil {
			return err
		}
		if err := tx.Create(rec).Error; err != nil {
			return err
		}
		return setClientInstallStatus(tx, rec.MACAddress, rec.State, rec.ImageName, rec.BootedAt)
	})
}

func cancelInstallOrders(scope *gorm.DB, reason string) error {
	return scope.Model(&models.InstallRecord{}).
		Where("ordered = ? AND state IN ?", true, []string{models.InstallStateWaiting, models.InstallStateBooted}).
		Updates(map[string]interface{}{"state": models.InstallStateCancelled, "message": reason, "finished_at": time.Now()}).Error
}

func latestInstallOrder(db *gorm.DB, mac string) (*models.InstallRecord, error) {
	var recs []models.InstallRecord
	if err := db.Where("mac_address = ? AND ordered = ?", mac, true).Order("id DESC").Limit(1).Find(&recs).Error; err != nil || len(recs) == 0 {
		return nil, err
	}
	return &recs[0], nil
}

func getInstallRecord(db *gorm.DB, id uint) (*models.InstallRecord, error) {
	var rec models.InstallRecord
	if err := db.First(&rec, id).Error; err != nil {
		return nil, err
	}
	return &rec, nil
}

func countInstallOrders(db *gorm.DB, mac string, profileID uint) (int64, error) {
	var count int64
	err := db.Model(&models.InstallRecord{}).Where("mac_address = ? AND ordered = ? AND profile_id = ?", mac, true, profileID).Count(&count).Error
	return count, err
}

func changeInstallState(db *gorm.DB, rec *models.InstallRecord, from ...string) (bool, error) {
	result := db.Model(&models.InstallRecord{}).Where("id = ? AND state IN ?", rec.ID, from).
		Select("State", "BootedAt", "InstallingAt", "FinishedAt", "Message", "ReporterIP").Updates(rec)
	return result.RowsAffected == 1, result.Error
}

func listExpiredInstallOrders(db *gorm.DB, cutoff time.Time) ([]models.InstallRecord, error) {
	var recs []models.InstallRecord
	err := db.Where("ordered = ? AND state = ? AND created_at < ?", true, models.InstallStateWaiting, cutoff).Order("id ASC").Find(&recs).Error
	return recs, err
}

func createInstallRecord(db *gorm.DB, rec *models.InstallRecord) error {
	return db.Create(rec).Error
}

func updateInstallRecord(db *gorm.DB, rec *models.InstallRecord) error {
	return db.Save(rec).Error
}

func getInstallRecordByToken(db *gorm.DB, token string) (*models.InstallRecord, error) {
	var rec models.InstallRecord
	if err := db.Where("token = ?", token).First(&rec).Error; err != nil {
		return nil, err
	}
	return &rec, nil
}

func latestOpenInstallRecord(db *gorm.DB, mac, imageFilename string) (*models.InstallRecord, error) {
	var rec models.InstallRecord
	q := db.Where("mac_address = ? AND state IN ?", mac, openInstallStates)
	if imageFilename != "" {
		q = q.Where("image_filename = ?", imageFilename)
	}
	if err := q.Order("id DESC").First(&rec).Error; err != nil {
		return nil, err
	}
	return &rec, nil
}

func listInstallRecords(db *gorm.DB, mac string, limit int) ([]models.InstallRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	q := db.Model(&models.InstallRecord{})
	if mac != "" {
		q = q.Where("mac_address = ?", mac)
	}
	var recs []models.InstallRecord
	if err := q.Order("id DESC").Limit(limit).Find(&recs).Error; err != nil {
		return nil, err
	}
	return recs, nil
}

func listOpenInstallRecordsBefore(db *gorm.DB, cutoff time.Time) ([]models.InstallRecord, error) {
	var recs []models.InstallRecord
	err := db.Where("state IN ? AND booted_at < ?", []string{models.InstallStateBooted, models.InstallStateInstalling}, cutoff).
		Order("id ASC").Find(&recs).Error
	if err != nil {
		return nil, err
	}
	return recs, nil
}

func setClientInstallStatus(db *gorm.DB, mac, state, image string, at time.Time) error {
	return db.Model(&models.Client{}).Where("mac_address = ?", mac).Updates(map[string]interface{}{
		"install_state":      state,
		"install_image":      image,
		"install_updated_at": at,
	}).Error
}

func (s *SQLiteStore) CreateInstallRecord(rec *models.InstallRecord) error {
	return createInstallRecord(s.db, rec)
}

func (s *SQLiteStore) UpdateInstallRecord(rec *models.InstallRecord) error {
	return updateInstallRecord(s.db, rec)
}

func (s *SQLiteStore) GetInstallRecordByToken(token string) (*models.InstallRecord, error) {
	return getInstallRecordByToken(s.db, token)
}

func (s *SQLiteStore) LatestOpenInstallRecord(mac, imageFilename string) (*models.InstallRecord, error) {
	return latestOpenInstallRecord(s.db, mac, imageFilename)
}

func (s *SQLiteStore) ListInstallRecords(mac string, limit int) ([]models.InstallRecord, error) {
	return listInstallRecords(s.db, mac, limit)
}

func (s *SQLiteStore) ListOpenInstallRecordsBefore(cutoff time.Time) ([]models.InstallRecord, error) {
	return listOpenInstallRecordsBefore(s.db, cutoff)
}

func (s *SQLiteStore) SetClientInstallStatus(mac, state, image string, at time.Time) error {
	return setClientInstallStatus(s.db, mac, state, image, at)
}

func (s *PostgresStore) CreateInstallRecord(rec *models.InstallRecord) error {
	return createInstallRecord(s.db, rec)
}

func (s *PostgresStore) UpdateInstallRecord(rec *models.InstallRecord) error {
	return updateInstallRecord(s.db, rec)
}

func (s *PostgresStore) GetInstallRecordByToken(token string) (*models.InstallRecord, error) {
	return getInstallRecordByToken(s.db, token)
}

func (s *PostgresStore) LatestOpenInstallRecord(mac, imageFilename string) (*models.InstallRecord, error) {
	return latestOpenInstallRecord(s.db, mac, imageFilename)
}

func (s *PostgresStore) ListInstallRecords(mac string, limit int) ([]models.InstallRecord, error) {
	return listInstallRecords(s.db, mac, limit)
}

func (s *PostgresStore) ListOpenInstallRecordsBefore(cutoff time.Time) ([]models.InstallRecord, error) {
	return listOpenInstallRecordsBefore(s.db, cutoff)
}

func (s *PostgresStore) SetClientInstallStatus(mac, state, image string, at time.Time) error {
	return setClientInstallStatus(s.db, mac, state, image, at)
}

func (s *SQLiteStore) PlaceInstallOrder(rec *models.InstallRecord) error {
	return placeInstallOrder(s.db, rec)
}

func (s *SQLiteStore) LatestInstallOrder(mac string) (*models.InstallRecord, error) {
	return latestInstallOrder(s.db, mac)
}

func (s *SQLiteStore) GetInstallRecord(id uint) (*models.InstallRecord, error) {
	return getInstallRecord(s.db, id)
}

func (s *SQLiteStore) CountInstallOrders(mac string, profileID uint) (int64, error) {
	return countInstallOrders(s.db, mac, profileID)
}

func (s *SQLiteStore) ChangeInstallState(rec *models.InstallRecord, from ...string) (bool, error) {
	return changeInstallState(s.db, rec, from...)
}

func (s *SQLiteStore) ListExpiredInstallOrders(cutoff time.Time) ([]models.InstallRecord, error) {
	return listExpiredInstallOrders(s.db, cutoff)
}

func (s *PostgresStore) PlaceInstallOrder(rec *models.InstallRecord) error {
	return placeInstallOrder(s.db, rec)
}

func (s *PostgresStore) LatestInstallOrder(mac string) (*models.InstallRecord, error) {
	return latestInstallOrder(s.db, mac)
}

func (s *PostgresStore) GetInstallRecord(id uint) (*models.InstallRecord, error) {
	return getInstallRecord(s.db, id)
}

func (s *PostgresStore) CountInstallOrders(mac string, profileID uint) (int64, error) {
	return countInstallOrders(s.db, mac, profileID)
}

func (s *PostgresStore) ChangeInstallState(rec *models.InstallRecord, from ...string) (bool, error) {
	return changeInstallState(s.db, rec, from...)
}

func (s *PostgresStore) ListExpiredInstallOrders(cutoff time.Time) ([]models.InstallRecord, error) {
	return listExpiredInstallOrders(s.db, cutoff)
}
