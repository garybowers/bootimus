package storage

import (
	"errors"
	"log"
	"time"

	"bootimus/internal/models"

	"gorm.io/gorm"
)

const inventoryHistoryLimit = 50

func saveHardwareInventory(db *gorm.DB, inv *models.HardwareInventory) error {
	var approved uint
	if inv.MACAddress != "" {
		var client models.Client
		if err := db.Where("mac_address = ?", inv.MACAddress).First(&client).Error; err == nil {
			inv.ClientID = &client.ID
			if client.ApprovedAt != nil {
				if kept, err := approvedHardwareInventory(db, inv.MACAddress, *client.ApprovedAt); err == nil {
					approved = kept.ID
				}
			}
		} else {
			client = models.Client{MACAddress: inv.MACAddress, Enabled: true, ShowPublicImages: true}
			if err := db.Create(&client).Error; err == nil {
				inv.ClientID = &client.ID
				log.Printf("Storage: Auto-created dynamic client for MAC %s", inv.MACAddress)
			}
		}
	}
	if err := db.Create(inv).Error; err != nil {
		return err
	}
	return trimHardwareInventory(db, inv.MACAddress, approved)
}

func trimHardwareInventory(db *gorm.DB, mac string, keep uint) error {
	var oldest []uint
	err := db.Model(&models.HardwareInventory{}).Where("mac_address = ?", mac).Order("id DESC").Offset(inventoryHistoryLimit-1).Limit(1).Pluck("id", &oldest).Error
	if err != nil || len(oldest) == 0 {
		return err
	}
	return db.Unscoped().Where("mac_address = ? AND id < ? AND id <> ?", mac, oldest[0], keep).Delete(&models.HardwareInventory{}).Error
}

func approvedHardwareInventory(db *gorm.DB, mac string, approvedAt time.Time) (*models.HardwareInventory, error) {
	var inv models.HardwareInventory
	err := db.Where("mac_address = ? AND created_at <= ?", mac, approvedAt).Order("created_at DESC, id DESC").First(&inv).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = db.Where("mac_address = ?", mac).Order("created_at, id").First(&inv).Error
	}
	if err != nil {
		return nil, err
	}
	return &inv, nil
}

func (s *SQLiteStore) SaveHardwareInventory(inv *models.HardwareInventory) error {
	return saveHardwareInventory(s.db, inv)
}

func (s *PostgresStore) SaveHardwareInventory(inv *models.HardwareInventory) error {
	return saveHardwareInventory(s.db, inv)
}

func (s *SQLiteStore) GetApprovedHardwareInventory(mac string, approvedAt time.Time) (*models.HardwareInventory, error) {
	return approvedHardwareInventory(s.db, mac, approvedAt)
}

func (s *PostgresStore) GetApprovedHardwareInventory(mac string, approvedAt time.Time) (*models.HardwareInventory, error) {
	return approvedHardwareInventory(s.db, mac, approvedAt)
}
