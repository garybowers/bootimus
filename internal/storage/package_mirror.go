package storage

import (
	"bootimus/internal/models"

	"gorm.io/gorm"
)

var packageMirrorConfigColumns = []string{
	"Preset", "Enabled", "Format", "Upstreams", "Repositories", "Components", "Architectures", "Layout",
	"VerifySignatures", "Keyring", "KeyURLs", "TrustedKeys", "KeyringPackage", "AllowExpired", "ClientKey", "Archive",
	"Schedule", "Parallel", "BandwidthMbps", "KeepSnapshots", "MinFreeGB", "UpdatedAt",
}

func listPackageMirrors(db *gorm.DB) ([]*models.PackageMirror, error) {
	var mirrors []*models.PackageMirror
	if err := db.Order("name ASC").Find(&mirrors).Error; err != nil {
		return nil, err
	}
	return mirrors, nil
}

func getPackageMirror(db *gorm.DB, name string) (*models.PackageMirror, error) {
	var mirror models.PackageMirror
	if err := db.Where("name = ?", name).First(&mirror).Error; err != nil {
		return nil, err
	}
	return &mirror, nil
}

func createPackageMirror(db *gorm.DB, mirror *models.PackageMirror, channels []*models.PackageChannel) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(mirror).Error; err != nil {
			return err
		}
		for _, channel := range channels {
			channel.MirrorID = mirror.ID
			if err := tx.Create(channel).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func updatePackageMirror(db *gorm.DB, mirror *models.PackageMirror) error {
	return db.Model(&models.PackageMirror{}).Where("id = ?", mirror.ID).Select(packageMirrorConfigColumns).Updates(mirror).Error
}

func updatePackageMirrorSync(db *gorm.DB, id uint, status models.PackageSyncStatus) error {
	return db.Model(&models.PackageMirror{}).Where("id = ?", id).UpdateColumns(map[string]interface{}{
		"sync_state":       status.State,
		"sync_message":     status.Message,
		"sync_upstream":    status.Upstream,
		"sync_move_target": status.MoveTarget,
		"sync_started_at":  status.StartedAt,
		"sync_finished_at": status.FinishedAt,
		"sync_success_at":  status.SuccessAt,
		"sync_files_done":  status.FilesDone,
		"sync_files_total": status.FilesTotal,
		"sync_bytes_done":  status.BytesDone,
		"sync_bytes_total": status.BytesTotal,
	}).Error
}

func deletePackageMirror(db *gorm.DB, id uint) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("mirror_id = ?", id).Delete(&models.PackageChannel{}).Error; err != nil {
			return err
		}
		if err := tx.Where("mirror_id = ?", id).Delete(&models.PackagePin{}).Error; err != nil {
			return err
		}
		if err := tx.Where("mirror_id = ?", id).Delete(&models.PackageSnapshot{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.PackageMirror{}, id).Error
	})
}

func listPackageSnapshots(db *gorm.DB, mirrorID uint) ([]*models.PackageSnapshot, error) {
	var snapshots []*models.PackageSnapshot
	if err := db.Where("mirror_id = ?", mirrorID).Order("id DESC").Find(&snapshots).Error; err != nil {
		return nil, err
	}
	return snapshots, nil
}

func createPackageSnapshot(db *gorm.DB, snapshot *models.PackageSnapshot) error {
	return db.Create(snapshot).Error
}

func deletePackageSnapshot(db *gorm.DB, id uint) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.PackageChannel{}).Where("previous_id = ?", id).UpdateColumn("previous_id", nil).Error; err != nil {
			return err
		}
		return tx.Delete(&models.PackageSnapshot{}, id).Error
	})
}

func listPackageChannels(db *gorm.DB, mirrorID uint) ([]*models.PackageChannel, error) {
	var channels []*models.PackageChannel
	if err := db.Where("mirror_id = ?", mirrorID).Order("id ASC").Find(&channels).Error; err != nil {
		return nil, err
	}
	return channels, nil
}

func savePackageChannel(db *gorm.DB, channel *models.PackageChannel) error {
	return db.Save(channel).Error
}

func deletePackageChannel(db *gorm.DB, id uint) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var channel models.PackageChannel
		if err := tx.Where("id = ?", id).Limit(1).Find(&channel).Error; err != nil {
			return err
		}
		if err := tx.Where("mirror_id = ? AND channel = ?", channel.MirrorID, channel.Name).Delete(&models.PackagePin{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.PackageChannel{}, id).Error
	})
}

func listPackagePins(db *gorm.DB, mirrorID uint) ([]*models.PackagePin, error) {
	var pins []*models.PackagePin
	if err := db.Where("mirror_id = ?", mirrorID).Order("name ASC, channel ASC").Find(&pins).Error; err != nil {
		return nil, err
	}
	return pins, nil
}

func savePackagePins(db *gorm.DB, channel *models.PackageChannel, save []*models.PackagePin, remove []uint) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if len(remove) > 0 {
			if err := tx.Delete(&models.PackagePin{}, remove).Error; err != nil {
				return err
			}
		}
		for _, pin := range save {
			if err := tx.Save(pin).Error; err != nil {
				return err
			}
		}
		if channel == nil {
			return nil
		}
		return tx.Save(channel).Error
	})
}

func setPackageMirrorLocation(db *gorm.DB, id uint, location, leftover string) error {
	return db.Model(&models.PackageMirror{}).Where("id = ?", id).UpdateColumns(map[string]interface{}{
		"location": location,
		"leftover": leftover,
	}).Error
}

func listPackageLocations(db *gorm.DB) ([]*models.PackageLocation, error) {
	var locations []*models.PackageLocation
	if err := db.Order("name ASC").Find(&locations).Error; err != nil {
		return nil, err
	}
	return locations, nil
}

func savePackageLocation(db *gorm.DB, location *models.PackageLocation) error {
	return db.Save(location).Error
}

func deletePackageLocation(db *gorm.DB, id uint) error {
	return db.Delete(&models.PackageLocation{}, id).Error
}

func (s *SQLiteStore) ListPackageMirrors() ([]*models.PackageMirror, error) {
	return listPackageMirrors(s.db)
}

func (s *SQLiteStore) GetPackageMirror(name string) (*models.PackageMirror, error) {
	return getPackageMirror(s.db, name)
}

func (s *SQLiteStore) CreatePackageMirror(mirror *models.PackageMirror, channels []*models.PackageChannel) error {
	return createPackageMirror(s.db, mirror, channels)
}

func (s *SQLiteStore) UpdatePackageMirror(mirror *models.PackageMirror) error {
	return updatePackageMirror(s.db, mirror)
}

func (s *SQLiteStore) UpdatePackageMirrorSync(id uint, status models.PackageSyncStatus) error {
	return updatePackageMirrorSync(s.db, id, status)
}

func (s *SQLiteStore) DeletePackageMirror(id uint) error {
	return deletePackageMirror(s.db, id)
}

func (s *SQLiteStore) ListPackageSnapshots(mirrorID uint) ([]*models.PackageSnapshot, error) {
	return listPackageSnapshots(s.db, mirrorID)
}

func (s *SQLiteStore) CreatePackageSnapshot(snapshot *models.PackageSnapshot) error {
	return createPackageSnapshot(s.db, snapshot)
}

func (s *SQLiteStore) DeletePackageSnapshot(id uint) error {
	return deletePackageSnapshot(s.db, id)
}

func (s *SQLiteStore) ListPackageChannels(mirrorID uint) ([]*models.PackageChannel, error) {
	return listPackageChannels(s.db, mirrorID)
}

func (s *SQLiteStore) SavePackageChannel(channel *models.PackageChannel) error {
	return savePackageChannel(s.db, channel)
}

func (s *SQLiteStore) DeletePackageChannel(id uint) error {
	return deletePackageChannel(s.db, id)
}

func (s *PostgresStore) ListPackageMirrors() ([]*models.PackageMirror, error) {
	return listPackageMirrors(s.db)
}

func (s *PostgresStore) GetPackageMirror(name string) (*models.PackageMirror, error) {
	return getPackageMirror(s.db, name)
}

func (s *PostgresStore) CreatePackageMirror(mirror *models.PackageMirror, channels []*models.PackageChannel) error {
	return createPackageMirror(s.db, mirror, channels)
}

func (s *PostgresStore) UpdatePackageMirror(mirror *models.PackageMirror) error {
	return updatePackageMirror(s.db, mirror)
}

func (s *PostgresStore) UpdatePackageMirrorSync(id uint, status models.PackageSyncStatus) error {
	return updatePackageMirrorSync(s.db, id, status)
}

func (s *PostgresStore) DeletePackageMirror(id uint) error {
	return deletePackageMirror(s.db, id)
}

func (s *PostgresStore) ListPackageSnapshots(mirrorID uint) ([]*models.PackageSnapshot, error) {
	return listPackageSnapshots(s.db, mirrorID)
}

func (s *PostgresStore) CreatePackageSnapshot(snapshot *models.PackageSnapshot) error {
	return createPackageSnapshot(s.db, snapshot)
}

func (s *PostgresStore) DeletePackageSnapshot(id uint) error {
	return deletePackageSnapshot(s.db, id)
}

func (s *PostgresStore) ListPackageChannels(mirrorID uint) ([]*models.PackageChannel, error) {
	return listPackageChannels(s.db, mirrorID)
}

func (s *PostgresStore) SavePackageChannel(channel *models.PackageChannel) error {
	return savePackageChannel(s.db, channel)
}

func (s *PostgresStore) DeletePackageChannel(id uint) error {
	return deletePackageChannel(s.db, id)
}

func (s *SQLiteStore) SetPackageMirrorLocation(id uint, location, leftover string) error {
	return setPackageMirrorLocation(s.db, id, location, leftover)
}

func (s *SQLiteStore) ListPackageLocations() ([]*models.PackageLocation, error) {
	return listPackageLocations(s.db)
}

func (s *SQLiteStore) SavePackageLocation(location *models.PackageLocation) error {
	return savePackageLocation(s.db, location)
}

func (s *SQLiteStore) DeletePackageLocation(id uint) error {
	return deletePackageLocation(s.db, id)
}

func (s *PostgresStore) SetPackageMirrorLocation(id uint, location, leftover string) error {
	return setPackageMirrorLocation(s.db, id, location, leftover)
}

func (s *PostgresStore) ListPackageLocations() ([]*models.PackageLocation, error) {
	return listPackageLocations(s.db)
}

func (s *PostgresStore) SavePackageLocation(location *models.PackageLocation) error {
	return savePackageLocation(s.db, location)
}

func (s *PostgresStore) DeletePackageLocation(id uint) error {
	return deletePackageLocation(s.db, id)
}

func (s *SQLiteStore) ListPackagePins(mirrorID uint) ([]*models.PackagePin, error) {
	return listPackagePins(s.db, mirrorID)
}

func (s *SQLiteStore) SavePackagePins(channel *models.PackageChannel, save []*models.PackagePin, remove []uint) error {
	return savePackagePins(s.db, channel, save, remove)
}

func (s *PostgresStore) ListPackagePins(mirrorID uint) ([]*models.PackagePin, error) {
	return listPackagePins(s.db, mirrorID)
}

func (s *PostgresStore) SavePackagePins(channel *models.PackageChannel, save []*models.PackagePin, remove []uint) error {
	return savePackagePins(s.db, channel, save, remove)
}
