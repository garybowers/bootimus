package storage_test

import (
	"fmt"
	"sync"
	"testing"

	"bootimus/internal/models"
	"bootimus/internal/storage/storagetest"
)

func TestSimultaneousWritesWaitForEachOther(t *testing.T) {
	store := storagetest.New(t)
	const writers = 16
	for i := range writers {
		if err := store.CreateClient(&models.Client{MACAddress: fmt.Sprintf("aa:bb:cc:dd:ee:%02x", i), Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	var wait sync.WaitGroup
	errs := make(chan error, 2*writers)
	for i := range writers {
		mac := fmt.Sprintf("aa:bb:cc:dd:ee:%02x", i)
		wait.Go(func() {
			errs <- store.PlaceInstallOrder(&models.InstallRecord{MACAddress: mac, Ordered: true, State: models.InstallStateWaiting, ImageName: "debian", Token: mac})
		})
		wait.Go(func() { errs <- store.LogBootAttempt(mac, "debian", "10.0.0.1", true, "") })
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
}
