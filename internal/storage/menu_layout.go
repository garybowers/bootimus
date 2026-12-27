package storage

import (
	"fmt"
	"path/filepath"
	"strings"

	"bootimus/internal/menulayout"
	"bootimus/internal/models"

	"gorm.io/gorm"
)

func saveMenuLayout(db *gorm.DB, layout *models.MenuLayout) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if layout.Root != nil {
			if err := tx.Model(&models.MenuTheme{}).Where("id = ?", 1).Update("menu_entries", *layout.Root).Error; err != nil {
				return fmt.Errorf("save main menu: %w", err)
			}
		}
		for id, parent := range layout.GroupParents {
			if err := tx.Model(&models.ImageGroup{}).Where("id = ?", id).Update("parent_id", parent).Error; err != nil {
				return fmt.Errorf("move submenu %d: %w", id, err)
			}
		}
		for id, entries := range layout.Entries {
			if err := tx.Model(&models.ImageGroup{}).Where("id = ?", id).Update("menu_entries", entries).Error; err != nil {
				return fmt.Errorf("save submenu %d: %w", id, err)
			}
		}
		for filename, group := range layout.ImageGroups {
			if err := tx.Model(&models.Image{}).Where("filename = ?", filename).Updates(map[string]interface{}{"group_id": group, "menu_placed": true}).Error; err != nil {
				return fmt.Errorf("move image %s: %w", filename, err)
			}
		}
		return nil
	})
}

func deleteImageGroup(db *gorm.DB, id uint) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.ImageGroup{}).Where("parent_id = ?", id).Update("parent_id", nil).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.Image{}).Where("group_id = ?", id).Updates(map[string]interface{}{"group_id": nil, "menu_placed": true}).Error; err != nil {
			return err
		}
		if err := dropMenuEntry(tx, menulayout.GroupKey(id)); err != nil {
			return err
		}
		return tx.Unscoped().Delete(&models.ImageGroup{}, id).Error
	})
}

func dropMenuEntry(tx *gorm.DB, key string) error {
	matches := func(candidate string) bool { return candidate == key }
	var theme models.MenuTheme
	if err := tx.Limit(1).Find(&theme).Error; err != nil {
		return err
	}
	if kept, changed := menulayout.Remove(theme.MenuEntries, matches); changed {
		if err := tx.Model(&theme).Update("menu_entries", models.StringSlice(kept)).Error; err != nil {
			return err
		}
	}
	var groups []models.ImageGroup
	if err := tx.Find(&groups).Error; err != nil {
		return err
	}
	for i := range groups {
		if kept, changed := menulayout.Remove(groups[i].MenuEntries, matches); changed {
			if err := tx.Model(&groups[i]).Update("menu_entries", models.StringSlice(kept)).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func syncImages(db *gorm.DB, isoFiles []models.SyncFile) error {
	groupCache := make(map[string]*uint)
	for _, iso := range isoFiles {
		var image models.Image
		err := db.Where("filename = ?", iso.Filename).First(&image).Error
		if err != nil && err != gorm.ErrRecordNotFound {
			return err
		}
		found := err == nil

		var groupID *uint
		if iso.GroupPath != "" && !(found && image.MenuPlaced) {
			groupID, err = resolveGroupPath(db, iso.GroupPath, groupCache)
			if err != nil {
				return fmt.Errorf("failed to resolve group for %s: %w", iso.GroupPath, err)
			}
		}

		if !found {
			image = models.Image{
				Name:     iso.Name,
				Filename: iso.Filename,
				Size:     iso.Size,
				Enabled:  true,
				Public:   true,
				GroupID:  groupID,
			}
			if iso.BootMethod != "" {
				image.BootMethod = iso.BootMethod
				image.BootParams = iso.BootParams
			}
			if err := db.Create(&image).Error; err != nil {
				return fmt.Errorf("failed to create image %s: %w", iso.Name, err)
			}
			continue
		}
		updates := map[string]interface{}{}
		if image.Size != iso.Size {
			updates["size"] = iso.Size
		}
		if groupID != nil {
			updates["group_id"] = *groupID
		}
		if len(updates) > 0 {
			db.Model(&image).Updates(updates)
		}
	}
	return nil
}

func resolveGroupPath(db *gorm.DB, groupPath string, cache map[string]*uint) (*uint, error) {
	if id, ok := cache[groupPath]; ok {
		return id, nil
	}
	var parentID *uint
	builtPath := ""
	for _, segment := range strings.Split(groupPath, string(filepath.Separator)) {
		builtPath = filepath.Join(builtPath, segment)
		if id, ok := cache[builtPath]; ok {
			parentID = id
			continue
		}
		group, err := folderGroup(db, builtPath, segment, parentID)
		if err != nil {
			return nil, err
		}
		id := group.ID
		cache[builtPath] = &id
		parentID = &id
	}
	return parentID, nil
}

func folderGroup(db *gorm.DB, folder, name string, parentID *uint) (*models.ImageGroup, error) {
	folder = filepath.ToSlash(folder)
	var group models.ImageGroup
	err := db.Where("folder_path = ?", folder).First(&group).Error
	if err != gorm.ErrRecordNotFound {
		return &group, err
	}
	query := db.Where("name = ?", name)
	if parentID != nil {
		query = query.Where("parent_id = ?", *parentID)
	} else {
		query = query.Where("parent_id IS NULL")
	}
	err = query.First(&group).Error
	if err == nil {
		if group.FolderPath != "" {
			return &group, nil
		}
		return &group, db.Model(&group).UpdateColumn("folder_path", folder).Error
	}
	if err != gorm.ErrRecordNotFound {
		return nil, err
	}
	group = models.ImageGroup{Name: name, ParentID: parentID, Enabled: true, FolderPath: folder}
	if err := db.Create(&group).Error; err != nil {
		return nil, fmt.Errorf("failed to create group %s: %w", name, err)
	}
	return &group, nil
}
