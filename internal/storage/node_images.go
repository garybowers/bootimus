package storage

import (
	"errors"
	"fmt"
	"time"

	"bootimus/internal/models"

	"gorm.io/gorm"
)

var (
	ErrNodeImageInUse    = errors.New("node image is in use")
	ErrNodeImageNotReady = errors.New("the node image is not downloaded")
)

func listNodeImages(db *gorm.DB) ([]*models.NodeImage, error) {
	var images []*models.NodeImage
	if err := db.Order("name").Find(&images).Error; err != nil {
		return nil, err
	}
	return images, nil
}

func getNodeImage(db *gorm.DB, id uint) (*models.NodeImage, error) {
	var image models.NodeImage
	if err := db.First(&image, id).Error; err != nil {
		return nil, err
	}
	return &image, nil
}

func createNodeImage(db *gorm.DB, image *models.NodeImage) error {
	return db.Create(image).Error
}

func setNodeImageDownloaded(db *gorm.DB, id uint, downloaded bool) error {
	return db.Model(&models.NodeImage{}).Where("id = ?", id).Update("downloaded", downloaded).Error
}

func updateNodeImage(db *gorm.DB, image *models.NodeImage) error {
	result := db.Model(&models.NodeImage{}).Where("id = ?", image.ID).
		Select("Name", "Version", "ImageRef", "Downloaded", "Arch", "Factory", "SelfJoining", "KernelArgs", "Revision", "UpdatedAt").
		Updates(image)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func deleteNodeImage(db *gorm.DB, id uint) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := lockRow(tx, &models.NodeImage{}, id); err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&models.Cluster{}).Where("node_image_id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return fmt.Errorf("%w by %d cluster(s)", ErrNodeImageInUse, count)
		}
		var approved []models.Client
		if err := tx.Where("node_image_id = ? AND enrollment_state = ?", id, models.EnrollmentStateApproved).Find(&approved).Error; err != nil {
			return err
		}
		waiting, now := 0, time.Now()
		var expired []uint
		for _, client := range approved {
			if client.TokenExpiresAt != nil && now.Before(*client.TokenExpiresAt) {
				waiting++
			} else {
				expired = append(expired, client.ID)
			}
		}
		if waiting > 0 {
			return fmt.Errorf("%w: %d machine(s) are waiting to boot it", ErrNodeImageInUse, waiting)
		}
		if len(expired) > 0 {
			if err := tx.Model(&models.Client{}).Where("id IN ?", expired).Updates(detachedNode()).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&models.Client{}).Where("node_image_id = ?", id).Updates(map[string]interface{}{
			"node_image_id":    nil,
			"enrollment_token": "",
			"token_expires_at": nil,
			"first_boot_done":  true,
		}).Error; err != nil {
			return err
		}
		return tx.Unscoped().Delete(&models.NodeImage{}, id).Error
	})
}

func listNodeImageNodes(db *gorm.DB, imageID uint) ([]*models.Client, error) {
	query := db.Where("node_image_id IS NOT NULL")
	if imageID != 0 {
		query = db.Where("node_image_id = ?", imageID)
	}
	clients := []*models.Client{}
	if err := query.Order("name").Order("mac_address").Find(&clients).Error; err != nil {
		return nil, err
	}
	return clients, nil
}

func countNodeImageNodes(db *gorm.DB) (map[uint]int, error) {
	var rows []struct {
		NodeImageID uint
		Nodes       int
	}
	err := db.Model(&models.Client{}).Select("node_image_id, COUNT(*) AS nodes").
		Where("node_image_id IS NOT NULL").Group("node_image_id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	counts := make(map[uint]int, len(rows))
	for _, row := range rows {
		counts[row.NodeImageID] = row.Nodes
	}
	return counts, nil
}

func assignNodeToImage(db *gorm.DB, mac string, imageID uint, token string, expires time.Time) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var image models.NodeImage
		if err := lockRow(tx, &image, imageID); err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if !image.Downloaded {
			return ErrNodeImageNotReady
		}
		return approveNode(tx, tx.Model(&models.Client{}).Where("mac_address = ? AND cluster_id IS NULL AND enabled = ?", mac, true), mac, map[string]interface{}{
			"node_image_id":    imageID,
			"cluster_role":     "",
			"install_disk":     "",
			"config_patch":     "",
			"enrollment_token": token,
			"token_expires_at": expires,
		})
	})
}

func advanceNodeInstall(db *gorm.DB, mac, token, from, to string) (bool, error) {
	result := db.Model(&models.Client{}).
		Where("mac_address = ? AND enrollment_token = ? AND enrollment_state = ? AND node_image_id IS NOT NULL", mac, token, from).
		Update("enrollment_state", to)
	return result.RowsAffected > 0, result.Error
}

func (s *SQLiteStore) ListNodeImages() ([]*models.NodeImage, error) { return listNodeImages(s.db) }
func (s *SQLiteStore) GetNodeImage(id uint) (*models.NodeImage, error) {
	return getNodeImage(s.db, id)
}
func (s *SQLiteStore) CreateNodeImage(image *models.NodeImage) error {
	return createNodeImage(s.db, image)
}
func (s *SQLiteStore) SetNodeImageDownloaded(id uint, downloaded bool) error {
	return setNodeImageDownloaded(s.db, id, downloaded)
}
func (s *SQLiteStore) DeleteNodeImage(id uint) error { return deleteNodeImage(s.db, id) }

func (s *PostgresStore) ListNodeImages() ([]*models.NodeImage, error) { return listNodeImages(s.db) }
func (s *PostgresStore) GetNodeImage(id uint) (*models.NodeImage, error) {
	return getNodeImage(s.db, id)
}
func (s *PostgresStore) CreateNodeImage(image *models.NodeImage) error {
	return createNodeImage(s.db, image)
}
func (s *PostgresStore) SetNodeImageDownloaded(id uint, downloaded bool) error {
	return setNodeImageDownloaded(s.db, id, downloaded)
}
func (s *PostgresStore) DeleteNodeImage(id uint) error { return deleteNodeImage(s.db, id) }

func (s *SQLiteStore) UpdateNodeImage(image *models.NodeImage) error {
	return updateNodeImage(s.db, image)
}
func (s *SQLiteStore) ListNodeImageNodes(imageID uint) ([]*models.Client, error) {
	return listNodeImageNodes(s.db, imageID)
}
func (s *SQLiteStore) CountNodeImageNodes() (map[uint]int, error) { return countNodeImageNodes(s.db) }
func (s *SQLiteStore) AssignNodeToImage(mac string, imageID uint, token string, expires time.Time) error {
	return assignNodeToImage(s.db, mac, imageID, token, expires)
}
func (s *SQLiteStore) AdvanceNodeInstall(mac, token, from, to string) (bool, error) {
	return advanceNodeInstall(s.db, mac, token, from, to)
}

func (s *PostgresStore) UpdateNodeImage(image *models.NodeImage) error {
	return updateNodeImage(s.db, image)
}
func (s *PostgresStore) ListNodeImageNodes(imageID uint) ([]*models.Client, error) {
	return listNodeImageNodes(s.db, imageID)
}
func (s *PostgresStore) CountNodeImageNodes() (map[uint]int, error) { return countNodeImageNodes(s.db) }
func (s *PostgresStore) AssignNodeToImage(mac string, imageID uint, token string, expires time.Time) error {
	return assignNodeToImage(s.db, mac, imageID, token, expires)
}
func (s *PostgresStore) AdvanceNodeInstall(mac, token, from, to string) (bool, error) {
	return advanceNodeInstall(s.db, mac, token, from, to)
}
