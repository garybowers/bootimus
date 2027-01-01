package cmd

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"bootimus/internal/storage"

	"github.com/spf13/viper"
)

// openStore opens the storage backend for one-shot CLI subcommands (migrate,
// profiles, etc.). It mirrors the backend-selection logic used by `serve`:
// PostgreSQL when db.host is configured, otherwise a local SQLite database
// under data_dir. Migrations are applied so the command works against a fresh
// database. The caller is responsible for calling Close on the returned store.
func openStore() storage.Storage {
	dataDir := viper.GetString("data_dir")
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		log.Fatalf("Failed to create data directory %s: %v", dataDir, err)
	}

	store, err := connectStore(dataDir)
	if err != nil {
		log.Fatal(err)
	}

	if err := store.AutoMigrate(); err != nil {
		log.Fatalf("Failed to run database migrations: %v", err)
	}

	return store
}

func connectStore(dataDir string) (storage.Storage, error) {
	if pgHost := viper.GetString("db.host"); pgHost != "" {
		store, err := storage.NewPostgresStore(&storage.Config{
			Host:     pgHost,
			Port:     viper.GetInt("db.port"),
			User:     viper.GetString("db.user"),
			Password: viper.GetString("db.password"),
			DBName:   viper.GetString("db.name"),
			SSLMode:  viper.GetString("db.sslmode"),
		})
		if err != nil {
			return nil, fmt.Errorf("connect to database: %w", err)
		}
		return store, nil
	}
	store, err := storage.NewSQLiteStore(dataDir)
	if err != nil {
		return nil, fmt.Errorf("open SQLite database: %w", err)
	}
	return store, nil
}

func openStoreUnchanged() (storage.Storage, error) {
	dir := dataDir()
	if viper.GetString("db.host") == "" {
		if _, err := os.Stat(filepath.Join(dir, "bootimus.db")); err != nil {
			return nil, fmt.Errorf("there is no Bootimus database in %s; start Bootimus once, or set --data-dir: %w", dir, err)
		}
	}
	store, err := connectStore(dir)
	if err != nil {
		return nil, err
	}
	if err := store.CheckSchema(); err != nil {
		store.Close()
		return nil, err
	}
	return store, nil
}
