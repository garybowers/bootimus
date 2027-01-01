package storage

import (
	"errors"
	"testing"

	"bootimus/internal/models"
)

func TestTransactionRollsBackEverything(t *testing.T) {
	store := newTestStore(t)
	stop := errors.New("stop")
	err := store.Transaction(func(tx Storage) error {
		if err := tx.CreateClientGroup(&models.ClientGroup{Name: "Lab", Enabled: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.GetMenuTheme(); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.GetClientGroupByName("Lab"); err != nil {
			t.Errorf("the group is not visible inside the transaction: %v", err)
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatalf("Transaction = %v, want %v", err, stop)
	}
	if _, err := store.GetClientGroupByName("Lab"); err == nil {
		t.Error("the group is still there after the transaction was rolled back")
	}
}

func TestCheckSchema(t *testing.T) {
	store := newTestStore(t)
	if err := store.CheckSchema(); err != nil {
		t.Fatalf("CheckSchema on a migrated database: %v", err)
	}
	if err := store.db.Migrator().DropColumn(&models.BootTool{}, "UpdateURL"); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckSchema(); !errors.Is(err, ErrSchemaOutdated) {
		t.Errorf("CheckSchema with a missing column = %v, want %v", err, ErrSchemaOutdated)
	}

	empty, err := NewSQLiteStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer empty.Close()
	if err := empty.CheckSchema(); !errors.Is(err, ErrSchemaOutdated) {
		t.Errorf("CheckSchema on an empty database = %v, want %v", err, ErrSchemaOutdated)
	}
}
