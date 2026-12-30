package storage

import (
	"errors"
	"testing"
	"time"

	"bootimus/internal/models"

	"gorm.io/gorm"
)

func TestNodeImageAssignments(t *testing.T) {
	store := newTestStore(t)
	image := &models.NodeImage{Name: "one", Provider: models.ProviderTalos}
	if err := store.CreateNodeImage(image); err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(time.Hour)
	const waiting, installed, clustered, disabled = "aa:00:00:00:00:01", "aa:00:00:00:00:02", "aa:00:00:00:00:03", "aa:00:00:00:00:04"
	for _, mac := range []string{waiting, installed, disabled} {
		if err := store.CreateClient(&models.Client{MACAddress: mac, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.UpdateClient(disabled, &models.Client{Enabled: false}); err != nil {
		t.Fatal(err)
	}
	cluster := newTestCluster(t, store, "prod")
	approveTestClient(t, store, clustered, cluster.ID)

	if err := store.AssignNodeToImage(waiting, image.ID, "tok", expires); !errors.Is(err, ErrNodeImageNotReady) {
		t.Fatalf("assigned an image that is not downloaded: %v", err)
	}
	image.Downloaded, image.KernelArgs, image.Revision = true, "a=b", "rev"
	if err := store.UpdateNodeImage(image); err != nil {
		t.Fatal(err)
	}
	for _, mac := range []string{waiting, installed} {
		if err := store.AssignNodeToImage(mac, image.ID, "tok-"+mac, expires); err != nil {
			t.Fatal(err)
		}
	}
	for _, mac := range []string{clustered, disabled, "aa:00:00:00:00:99"} {
		if err := store.AssignNodeToImage(mac, image.ID, "tok", expires); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Errorf("%s was assigned: %v", mac, err)
		}
	}

	step := func(token, from, to string, want bool) {
		t.Helper()
		if changed, err := store.AdvanceNodeInstall(installed, token, from, to); err != nil || changed != want {
			t.Errorf("%s to %s = %v, %v", from, to, changed, err)
		}
	}
	token := "tok-" + installed
	step("other", models.EnrollmentStateApproved, models.EnrollmentStateInstalling, false)
	step(token, models.EnrollmentStateInstalling, models.EnrollmentStateInstalled, false)
	step(token, models.EnrollmentStateApproved, models.EnrollmentStateInstalling, true)
	step(token, models.EnrollmentStateApproved, models.EnrollmentStateInstalling, false)
	step(token, models.EnrollmentStateInstalling, models.EnrollmentStateInstalled, true)
	if client, err := store.GetClient(installed); err != nil || client.EnrollmentToken != token {
		t.Errorf("client = %+v, %v", client, err)
	}

	counts, err := store.CountNodeImageNodes()
	if err != nil || len(counts) != 1 || counts[image.ID] != 2 {
		t.Errorf("counts = %v, %v", counts, err)
	}
	if nodes, err := store.ListNodeImageNodes(0); err != nil || len(nodes) != 2 {
		t.Errorf("nodes = %v, %v", nodes, err)
	}
	if nodes, err := store.ListNodeImageNodes(image.ID + 1); err != nil || nodes == nil || len(nodes) != 0 {
		t.Errorf("nodes of another image = %v, %v", nodes, err)
	}

	if err := store.DeleteNodeImage(image.ID); !errors.Is(err, ErrNodeImageInUse) {
		t.Fatalf("deleted while a machine waits: %v", err)
	}
	if err := store.AssignNodeToCluster(waiting, cluster.ID, models.ClusterRoleWorker, "", "", "tok", expires); err != nil {
		t.Fatal(err)
	}
	if client, _ := store.GetClient(waiting); client.NodeImageID != nil || client.ClusterID == nil {
		t.Errorf("a machine has a cluster and a node image: %+v", client)
	}
	if err := store.DeleteNodeImage(image.ID); err != nil {
		t.Fatal(err)
	}
	client, err := store.GetClient(installed)
	if err != nil || client.NodeImageID != nil || client.EnrollmentState != models.EnrollmentStateInstalled || client.EnrollmentToken != "" {
		t.Errorf("client = %+v, %v", client, err)
	}
	if err := store.UpdateNodeImage(image); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("a deleted image was updated: %v", err)
	}
}
