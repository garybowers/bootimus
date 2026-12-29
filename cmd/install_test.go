package cmd

import (
	"strings"
	"testing"

	"bootimus/internal/models"
	"bootimus/internal/storage/storagetest"
)

func TestInstallFindsMachinesByNameOrMAC(t *testing.T) {
	store := storagetest.New(t)
	for mac, name := range map[string]string{"aa:bb:cc:dd:ee:01": "web-01", "aa:bb:cc:dd:ee:02": "twin", "aa:bb:cc:dd:ee:03": "twin"} {
		if err := store.CreateClient(&models.Client{MACAddress: mac, Name: name, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	found, err := findClients(store, []string{"WEB-01", "AA-BB-CC-DD-EE-01", "aa:bb:cc:dd:ee:02"})
	if err != nil || len(found) != 2 {
		t.Fatalf("found %d machines, %v", len(found), err)
	}
	for name, want := range map[string]string{"nobody": "no client called", "twin": "use the MAC address"} {
		if _, err := findClients(store, []string{name}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s = %v, want %q", name, err, want)
		}
	}
	if _, err := findProfile(store, "missing"); err == nil {
		t.Error("an unknown profile was accepted")
	}
}

func TestInstallNeedsAnAnswerOrYes(t *testing.T) {
	cmd := newInstallCmd()
	if err := confirmInstall(cmd, []*models.Client{{MACAddress: "aa:bb:cc:dd:ee:01"}}); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("without a terminal = %v", err)
	}
}
