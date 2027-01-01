package storage

import (
	"errors"
	"fmt"
	"sync"

	"bootimus/internal/models"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

var ErrSchemaOutdated = errors.New("the database was last used by an older version of Bootimus; start this version once to update it, then try again")

func schemaModels() []interface{} {
	return []interface{}{
		&models.User{},
		&models.ClientGroup{},
		&models.NodeImage{},
		&models.Cluster{},
		&models.Client{},
		&models.ImageGroup{},
		&models.Image{},
		&models.BootLog{},
		&models.CustomFile{},
		&models.DriverPack{},
		&models.MenuTheme{},
		&models.BootTool{},
		&models.HardwareInventory{},
		&models.DistroProfile{},
		&models.WebhookConfig{},
		&models.HousekeepingSettings{},
		&models.ScheduledTask{},
		&models.AuditLog{},
		&models.DiskImage{},
		&models.DiskJob{},
		&models.APIToken{},
		&models.InstallRecord{},
		&models.ReplicaState{},
		&models.SANTarget{},
		&models.DeploymentProfile{},
		&models.EnrolmentRule{},
		&models.PackageMirror{},
		&models.PackageLocation{},
		&models.PackageSnapshot{},
		&models.PackageChannel{},
		&models.PackagePin{},
		&models.Job{},
		&models.JobDismissal{},
	}
}

func checkSchema(db *gorm.DB) error {
	if err := db.Exec("SELECT 1").Error; err != nil {
		return fmt.Errorf("read the database: %w", err)
	}
	cache := &sync.Map{}
	for _, model := range schemaModels() {
		parsed, err := schema.Parse(model, cache, db.NamingStrategy)
		if err != nil {
			return fmt.Errorf("read the database model: %w", err)
		}
		if !db.Migrator().HasTable(parsed.Table) {
			return ErrSchemaOutdated
		}
		columns, err := db.Migrator().ColumnTypes(parsed.Table)
		if err != nil {
			return fmt.Errorf("read the columns of %s: %w", parsed.Table, err)
		}
		present := map[string]bool{}
		for _, column := range columns {
			present[column.Name()] = true
		}
		for _, name := range parsed.DBNames {
			if !present[name] {
				return ErrSchemaOutdated
			}
		}
	}
	return nil
}

func (s *SQLiteStore) CheckSchema() error {
	return checkSchema(s.db)
}

func (s *PostgresStore) CheckSchema() error {
	return checkSchema(s.db)
}

func (s *SQLiteStore) Transaction(run func(tx Storage) error) error {
	return s.db.Transaction(func(tx *gorm.DB) error { return run(&SQLiteStore{db: tx}) })
}

func (s *PostgresStore) Transaction(run func(tx Storage) error) error {
	return s.db.Transaction(func(tx *gorm.DB) error { return run(&PostgresStore{db: tx, cfg: s.cfg}) })
}
