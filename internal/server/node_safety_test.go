package server

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"bootimus/internal/diskimage"
	"bootimus/internal/jobs"
	"bootimus/internal/kubernetes/factorytest"
	"bootimus/internal/models"
	"bootimus/internal/tools"
)

func (e *nodeEnv) ok(method, path string, body interface{}) {
	e.t.Helper()
	if code, answer := e.call(method, path, body, nil); code < 200 || code > 299 {
		e.t.Fatalf("%s %s answered %d %s", method, path, code, answer)
	}
}

func (e *nodeEnv) cluster(imageID uint) *models.Cluster {
	e.t.Helper()
	cluster := &models.Cluster{Name: "prod", NodeImageID: &imageID, WorkerConfig: testWorkerConfig}
	if err := e.store.CreateCluster(cluster); err != nil {
		e.t.Fatal(err)
	}
	return cluster
}

func (e *nodeEnv) join(mac string, cluster *models.Cluster) (int, string) {
	e.t.Helper()
	return e.call(http.MethodPost, "/api/clusters/nodes/assign", map[string]interface{}{"mac": mac, "cluster_id": cluster.ID, "role": "worker"}, nil)
}

func (e *nodeEnv) installAsNode(mac string, image *models.NodeImage) {
	e.t.Helper()
	if results := e.assign(image.ID, mac); len(results) != 1 || !results[0].OK {
		e.t.Fatalf("results = %+v", results)
	}
	e.fetch(scriptURL(e.t, e.menu(mac), "initrd"))
	e.waitForState(mac, models.EnrollmentStateInstalling)
	e.menu(mac)
	e.waitForState(mac, models.EnrollmentStateInstalled)
}

func (e *nodeEnv) installAsClusterNode(mac string, cluster *models.Cluster) {
	e.t.Helper()
	if code, answer := e.join(mac, cluster); code != http.StatusOK {
		e.t.Fatalf("assign answered %d %s", code, answer)
	}
	if err := e.store.SetClientEnrollmentState(mac, models.EnrollmentStateInstalling); err != nil {
		e.t.Fatal(err)
	}
	e.menu(mac)
	e.waitForState(mac, models.EnrollmentStateInstalled)
}

type firstBootProfiles struct {
	menu, setup, disk uint
	installer         uint
}

func (e *nodeEnv) firstBootProfiles() firstBootProfiles {
	e.t.Helper()
	directory := e.t.TempDir()
	manager := tools.NewManager(e.store, directory)
	if err := e.store.SaveBootTool(&models.BootTool{Name: "clonezilla", DisplayName: "Clonezilla Live", Enabled: true, Downloaded: true}); err != nil {
		e.t.Fatal(err)
	}
	e.server.diskImages = diskimage.New(e.store, diskimage.Config{DataDir: directory, ServerAddr: "10.0.0.1", HTTPPort: 8080, NFSPort: 2049, NFSEnabled: true}, manager)
	installer := &models.Image{Name: "Debian", Filename: orderImage, Enabled: true, Public: true, BootMethod: "kernel", Distro: "debian"}
	if err := e.store.CreateImage(installer); err != nil {
		e.t.Fatal(err)
	}
	gold := &models.DiskImage{Name: "gold", Disk: "sda", State: models.DiskImageStateReady}
	if err := e.store.CreateDiskImage(gold); err != nil {
		e.t.Fatal(err)
	}
	create := func(body map[string]interface{}) uint {
		e.t.Helper()
		var created models.DeploymentProfile
		if code, answer := e.call(http.MethodPost, "/api/deployment-profiles", body, &created); code != http.StatusCreated {
			e.t.Fatalf("profile answered %d %s", code, answer)
		}
		return created.ID
	}
	return firstBootProfiles{
		installer: installer.ID,
		menu:      create(map[string]interface{}{"name": "menu", "image_filename": orderImage, "first_boot_action": models.FirstBootActionInstall}),
		setup:     create(map[string]interface{}{"name": "setup", "image_filename": orderImage, "first_boot_action": models.FirstBootActionInstall, "setup": setupBody()}),
		disk:      create(map[string]interface{}{"name": "disk", "disk_image_id": gold.ID, "first_boot_action": models.FirstBootActionDeploy}),
	}
}

func (e *nodeEnv) firstBootWith(mac string, profile uint) string {
	e.t.Helper()
	client := e.client(mac)
	client.ProfileID = &profile
	if err := e.store.UpdateClient(mac, client); err != nil {
		e.t.Fatal(err)
	}
	return e.menu(mac)
}

func (e *nodeEnv) firstBootActions(mac string, profiles firstBootProfiles) []string {
	e.t.Helper()
	var started []string
	if strings.Contains(e.firstBootWith(mac, profiles.menu), fmt.Sprintf("--default iso%d ", profiles.installer)) {
		started = append(started, "installer in the menu")
	}
	e.firstBootWith(mac, profiles.disk)
	if job, err := e.store.ActiveDiskJobForClient(mac); err == nil {
		started = append(started, "disk image")
		job.State = models.DiskJobStateCancelled
		if err := e.store.UpdateDiskJob(job); err != nil {
			e.t.Fatal(err)
		}
	}
	e.firstBootWith(mac, profiles.setup)
	if placed, err := e.store.CountInstallOrders(mac, profiles.setup); err != nil || placed > 0 {
		started = append(started, "unattended install")
	}
	return started
}

func (e *nodeEnv) requireNoFirstBoot(stage, mac string, profiles firstBootProfiles) {
	e.t.Helper()
	if started := e.firstBootActions(mac, profiles); len(started) != 0 {
		e.t.Errorf("%s: a first-boot profile starts %v", stage, started)
	}
}

func TestFirstBootProfilesNeverRunOnMachinesThatWereNodes(t *testing.T) {
	env := newNodeEnv(t)
	image := env.readyImage()
	profiles := env.firstBootProfiles()

	const fresh = "aa:bb:cc:00:01:00"
	createClient(t, env.accessEnv, &models.Client{MACAddress: fresh, Enabled: true, ShowPublicImages: true, Static: true})
	if started := env.firstBootActions(fresh, profiles); len(started) != 3 {
		t.Fatalf("a machine that was never a node should run all three actions, got %v", started)
	}

	const removed, orphaned, rejected, waiting = "aa:bb:cc:00:01:01", "aa:bb:cc:00:01:02", "aa:bb:cc:00:01:03", "aa:bb:cc:00:01:04"
	for _, mac := range []string{removed, orphaned, rejected} {
		env.installAsNode(mac, image)
		env.requireNoFirstBoot("installed as a node", mac, profiles)
	}
	env.ok(http.MethodPost, "/api/clusters/nodes/unassign", map[string]string{"mac": removed})
	env.requireNoFirstBoot("removed from its node image", removed, profiles)
	if err := env.store.SetClientEnrollmentState(rejected, models.EnrollmentStateRejected); err != nil {
		t.Fatal(err)
	}
	env.requireNoFirstBoot("rejected", rejected, profiles)

	env.assign(image.ID, waiting)
	env.ok(http.MethodPost, "/api/clusters/nodes/unassign", map[string]string{"mac": waiting})
	env.requireNoFirstBoot("removed before it booted", waiting, profiles)

	env.ok(http.MethodDelete, fmt.Sprintf("/api/node-images/delete?id=%d", image.ID), nil)
	env.requireNoFirstBoot("its node image was deleted", orphaned, profiles)
	env.ok(http.MethodPost, "/api/clusters/nodes/unassign", map[string]string{"mac": orphaned})
	env.requireNoFirstBoot("removed after its node image was deleted", orphaned, profiles)
}

func TestFirstBootProfilesNeverRunOnMachinesThatWereClusterNodes(t *testing.T) {
	env := newNodeEnv(t)
	cluster := env.cluster(env.readyImage().ID)
	profiles := env.firstBootProfiles()

	const removed, detached = "aa:bb:cc:00:02:01", "aa:bb:cc:00:02:02"
	for _, mac := range []string{removed, detached} {
		env.installAsClusterNode(mac, cluster)
		env.requireNoFirstBoot("installed in a cluster", mac, profiles)
	}
	env.ok(http.MethodPost, "/api/clusters/nodes/unassign", map[string]string{"mac": removed})
	env.requireNoFirstBoot("removed from its cluster", removed, profiles)
	env.ok(http.MethodDelete, fmt.Sprintf("/api/clusters/delete?id=%d", cluster.ID), nil)
	env.requireNoFirstBoot("its cluster was deleted", detached, profiles)
}

func TestAnAdministratorCanStillInstallAFormerNode(t *testing.T) {
	env := newNodeEnv(t)
	image := env.readyImage()
	profiles := env.firstBootProfiles()
	env.installAsNode(nodeMAC, image)
	order := map[string]interface{}{"clients": []string{nodeMAC}, "profile_id": profiles.setup}
	if code, answer := env.call(http.MethodPost, "/api/installs/order", order, nil); code == http.StatusOK {
		t.Fatalf("an install was ordered on a node: %s", answer)
	}
	env.ok(http.MethodDelete, fmt.Sprintf("/api/node-images/delete?id=%d", image.ID), nil)
	env.ok(http.MethodPost, "/api/installs/order", order)
	if menu := env.menu(nodeMAC); !strings.Contains(menu, "bootimus_install") {
		t.Errorf("the ordered install does not start:\n%s", menu)
	}
}

func TestAssigningWaitsForDiskImaging(t *testing.T) {
	env := newNodeEnv(t)
	image := env.readyImage()
	cluster := env.cluster(image.ID)
	const free, node, member = "aa:bb:cc:00:03:01", "aa:bb:cc:00:03:02", "aa:bb:cc:00:03:03"
	createClient(t, env.accessEnv, &models.Client{MACAddress: free, Enabled: true})
	env.installAsNode(node, image)
	env.installAsClusterNode(member, cluster)

	var active []*models.DiskJob
	for i, mac := range []string{free, node, member} {
		state := models.DiskJobStatePending
		if i == 1 {
			state = models.DiskJobStateRunning
		}
		job := &models.DiskJob{ClientMAC: mac, Kind: models.DiskJobKindDeploy, State: state, Token: "job-" + mac}
		if err := env.store.CreateDiskJob(job); err != nil {
			t.Fatal(err)
		}
		active = append(active, job)
	}
	const want = "disk imaging job"
	before := map[string]string{}
	for _, mac := range []string{free, node, member} {
		before[mac] = env.client(mac).EnrollmentState
	}
	if results := env.assign(image.ID, free); results[0].OK || !strings.Contains(results[0].Error, want) {
		t.Errorf("assign to a node image = %+v", results)
	}
	if code, answer := env.join(free, cluster); code != http.StatusBadRequest || !strings.Contains(answer, want) {
		t.Errorf("assign to a cluster = %d %s", code, answer)
	}
	for _, mac := range []string{node, member} {
		if code, answer := env.call(http.MethodPost, "/api/clusters/nodes/reinstall", map[string]string{"mac": mac}, nil); code != http.StatusBadRequest || !strings.Contains(answer, want) {
			t.Errorf("reinstall of %s = %d %s", mac, code, answer)
		}
	}
	for mac, state := range before {
		if now := env.client(mac).EnrollmentState; now != state {
			t.Errorf("%s changed from %q to %q", mac, state, now)
		}
	}

	for _, job := range active {
		job.State = models.DiskJobStateCompleted
		if err := env.store.UpdateDiskJob(job); err != nil {
			t.Fatal(err)
		}
	}
	const other = "aa:bb:cc:00:03:04"
	createClient(t, env.accessEnv, &models.Client{MACAddress: other, Enabled: true})
	for _, mac := range []string{free, node, member, other} {
		if err := env.store.SetNextBootImage(mac, "installer.iso"); err != nil {
			t.Fatal(err)
		}
	}
	if results := env.assign(image.ID, free); !results[0].OK {
		t.Errorf("results = %+v", results)
	}
	if code, answer := env.join(other, cluster); code != http.StatusOK {
		t.Errorf("assign to a cluster = %d %s", code, answer)
	}
	for _, mac := range []string{node, member} {
		env.ok(http.MethodPost, "/api/clusters/nodes/reinstall", map[string]string{"mac": mac})
	}
	for _, mac := range []string{free, node, member, other} {
		if pending := env.client(mac).NextBootImage; pending != "" {
			t.Errorf("%s still boots %s next", mac, pending)
		}
	}
}

func TestRetryingANodeImageDoesNotCountAsTheNextBoot(t *testing.T) {
	env := newNodeEnv(t)
	image := env.readyImage()
	env.assign(image.ID, nodeMAC)
	script := env.menu(nodeMAC)
	retry := scriptURL(t, script, "chain --replace")
	env.fetch(scriptURL(t, script, "initrd"))
	env.waitForState(nodeMAC, models.EnrollmentStateInstalling)

	code, again := env.fetch(retry)
	if code != http.StatusOK || !strings.Contains(again, factorytest.JoinArgs) {
		t.Fatalf("the retry answered %d\n%s", code, again)
	}
	if state := env.client(nodeMAC).EnrollmentState; state != models.EnrollmentStateInstalling {
		t.Errorf("state after the retry = %q", state)
	}
	if menu := env.menu(nodeMAC); env.client(nodeMAC).EnrollmentState != models.EnrollmentStateInstalled || strings.Contains(strings.SplitN(menu, ":local\n", 2)[0], factorytest.JoinArgs) {
		t.Errorf("the next real boot should start the disk:\n%s", menu)
	}
	if strings.Contains(env.logs.String(), "did not boot") {
		t.Error("the log blames the local disk for a retry")
	}
	shown := previewResponse(t, env.accessEnv, "/api/clients/menu-preview?mac="+nodeMAC).Script
	env.requireNoSecrets("the preview", shown, env.client(nodeMAC).EnrollmentToken)
}

func (e *nodeEnv) lockMenu() {
	e.t.Helper()
	e.server.config.AdminPort, e.server.config.AdminTLS = 8443, AdminTLSConfig{Enabled: true}
	if err := e.server.prepareAdminTLS(); err != nil {
		e.t.Fatal(err)
	}
	theme, err := e.store.GetMenuTheme()
	if err != nil {
		e.t.Fatal(err)
	}
	theme.BootPasswordRequired, theme.BootPasswordHash = true, bootTestHash(e.t, "menu&=%")
	if err := e.store.UpdateMenuTheme(theme); err != nil {
		e.t.Fatal(err)
	}
}

func TestNodesInstallBehindALockedMenu(t *testing.T) {
	env := newNodeEnv(t)
	image := env.readyImage()
	cluster := env.cluster(image.ID)
	env.lockMenu()
	const member, stranger = "aa:bb:cc:00:04:01", "aa:bb:cc:00:04:02"
	createClient(t, env.accessEnv, &models.Client{MACAddress: stranger, Enabled: true, ShowPublicImages: true})
	env.assign(image.ID, nodeMAC)
	if code, answer := env.join(member, cluster); code != http.StatusOK {
		t.Fatalf("assign answered %d %s", code, answer)
	}

	if preview := env.server.renderBootMenu(nodeMAC, "", false); preview.Kind != "install" || preview.ClientName != env.client(nodeMAC).Name || !preview.KnownClient || strings.Contains(preview.Script, env.client(nodeMAC).EnrollmentToken) {
		t.Errorf("preview = %+v", preview)
	}
	script := env.menu(nodeMAC)
	if !strings.Contains(script, factorytest.JoinArgs) {
		t.Fatalf("the node stops at the locked menu:\n%s", script)
	}
	if script := env.menu(member); !strings.Contains(script, "/machineconfig?") {
		t.Errorf("the cluster node stops at the locked menu:\n%s", script)
	}
	for _, mac := range []string{stranger, "unknown"} {
		if script := env.menu(mac); !strings.Contains(script, "Password required") || strings.Contains(script, "kernel ") || strings.Contains(script, "/node-boot") {
			t.Errorf("the lock of %s is open:\n%s", mac, script)
		}
	}

	env.fetch(scriptURL(t, script, "initrd"))
	env.waitForState(nodeMAC, models.EnrollmentStateInstalling)
	if err := env.store.SetClientEnrollmentState(member, models.EnrollmentStateInstalling); err != nil {
		t.Fatal(err)
	}
	if preview := env.server.renderBootMenu(nodeMAC, "", false); preview.Kind != "locked" || strings.Contains(preview.Script, env.client(nodeMAC).EnrollmentToken) || env.client(nodeMAC).EnrollmentState != models.EnrollmentStateInstalling {
		t.Errorf("preview = %+v", preview)
	}
	locked := env.menu(nodeMAC)
	if !strings.Contains(locked, "Password required") || strings.Contains(locked, "kernel ") {
		t.Errorf("an installed node should see the locked menu:\n%s", locked)
	}
	env.waitForState(nodeMAC, models.EnrollmentStateInstalled)
	env.menu(member)
	env.waitForState(member, models.EnrollmentStateInstalled)

	match := regexp.MustCompile(`(?m)^:local\n(?:.*\n)*?iseq \$\{platform\} pcbios && sanboot --no-describe --drive 0x80 \|\|\niseq \$\{platform\} pcbios && chain --replace (\S+) \|\|\nexit$`).FindStringSubmatch(locked)
	if match == nil {
		t.Fatalf("no fallback after the local disk in\n%s", locked)
	}
	if code, again := env.fetch(match[1]); code != http.StatusOK || !strings.Contains(again, factorytest.JoinArgs) {
		t.Errorf("the fallback answered %d\n%s", code, again)
	}
	response := bootAuthRequest(env.server, url.Values{"action": {"menu"}, "mac": {nodeMAC}, "password": {"wrong"}})
	if response.Code == http.StatusOK {
		t.Error("the menu opened with a wrong password")
	}
}

func TestATypedReferenceIsHiddenFromReadersUntilTheFactoryConfirmsIt(t *testing.T) {
	env := newNodeEnv(t)
	env.factory.UseAsDefault(t)
	reference := func(token string, id uint) string {
		t.Helper()
		var images []struct {
			ID       uint   `json:"id"`
			ImageRef string `json:"image_ref"`
		}
		env.callAs(token, http.MethodGet, "/api/node-images", nil, &images)
		for _, image := range images {
			if image.ID == id {
				return image.ImageRef
			}
		}
		t.Fatalf("image %d is not listed", id)
		return ""
	}
	add := func(body map[string]string) uint {
		t.Helper()
		var created models.NodeImage
		if code, answer := env.call(http.MethodPost, "/api/node-images", body, &created); code != http.StatusOK {
			t.Fatalf("create answered %d %s", code, answer)
		}
		return created.ID
	}
	typed := add(map[string]string{"provider": models.ProviderTalos, "version": "v1.15.0", "image_ref": factorytest.Schematic, "name": "typed"})
	channel := add(map[string]string{"provider": models.ProviderFlatcar, "image_ref": "beta", "name": "channel"})
	if seen := reference(env.admin, typed); seen != factorytest.Schematic {
		t.Errorf("an administrator sees %q", seen)
	}
	if seen := reference(env.viewer, typed); seen != "" {
		t.Errorf("a reader sees %q", seen)
	}
	if seen := reference(env.viewer, channel); seen != "beta" {
		t.Errorf("a reader sees channel %q", seen)
	}

	if err := env.store.SetNodeImageDownloaded(typed, true); err != nil {
		t.Fatal(err)
	}
	if code, answer := env.join(nodeMAC, env.cluster(typed)); code != http.StatusOK {
		t.Fatalf("assign answered %d %s", code, answer)
	}
	if code, answer := env.callAs(env.viewer, http.MethodGet, "/api/clients/menu-preview?mac="+nodeMAC, nil, nil); code != http.StatusOK || !strings.Contains(answer, "/machineconfig") || strings.Contains(answer, factorytest.Schematic) {
		t.Errorf("preview for a reader: %d %s", code, answer)
	}

	env.factory.SetArgs(factorytest.BaseArgs)
	var download struct {
		JobID string `json:"job_id"`
	}
	env.call(http.MethodPost, fmt.Sprintf("/api/node-images/download?id=%d", typed), nil, &download)
	if job := env.finish(download.JobID); job.State != jobs.StateSucceeded {
		t.Fatalf("job = %+v", job)
	}
	if seen := reference(env.viewer, typed); seen != factorytest.Schematic {
		t.Errorf("a confirmed reference is hidden: %q", seen)
	}
}

func TestDownloadAgainKeepsTheInstalledVersion(t *testing.T) {
	env := newNodeEnv(t)
	image := env.readyImage()
	again := func(id uint) jobs.Job {
		t.Helper()
		var answer struct {
			JobID string `json:"job_id"`
		}
		if code, text := env.call(http.MethodPost, fmt.Sprintf("/api/node-images/download?id=%d", id), nil, &answer); code != http.StatusAccepted {
			t.Fatalf("download answered %d %s", code, text)
		}
		return env.finish(answer.JobID)
	}
	env.factory.Truncate(true)
	if job := env.finish(env.importLink(map[string]interface{}{"url": env.factory.Link("v1.16.0", "amd64"), "id": image.ID}).JobID); job.State != jobs.StateFailed {
		t.Fatalf("update = %+v", job)
	}
	env.factory.Truncate(false)
	if job := again(image.ID); job.State != jobs.StateSucceeded {
		t.Fatalf("job = %+v", job)
	}
	if now := env.image(image.ID); now.Version != "v1.15.0" || now.Revision == image.Revision {
		t.Errorf("image = %+v", now)
	}

	env.factory.RequireLogin(true)
	env.factory.Truncate(true)
	first := env.importLink(map[string]interface{}{"url": env.factory.Link("v1.17.0", "amd64") + "?token=" + factorytest.LinkToken})
	env.finish(first.JobID)
	env.factory.Truncate(false)
	if job := again(first.Image.ID); job.State != jobs.StateSucceeded {
		t.Errorf("an image that never arrived needs its link: %+v", job)
	}
}

func TestExpiredMachinesDoNotKeepAnImage(t *testing.T) {
	env := newNodeEnv(t)
	image := env.readyImage()
	profiles := env.firstBootProfiles()
	env.assign(image.ID, nodeMAC)
	if err := env.store.AssignNodeToImage(nodeMAC, image.ID, "late", time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if menu := env.menu(nodeMAC); !strings.Contains(menu, "choose ") {
		t.Errorf("an expired machine should get the ordinary menu:\n%s", menu)
	}
	env.ok(http.MethodDelete, fmt.Sprintf("/api/node-images/delete?id=%d", image.ID), nil)
	if node := env.client(nodeMAC); node.EnrollmentState != models.EnrollmentStateUnmanaged || node.NodeImageID != nil || node.TokenExpiresAt != nil || node.EnrollmentToken != "" || node.ApprovedAt != nil {
		t.Errorf("node = %+v", node)
	}
	if menu := env.menu(nodeMAC); !strings.Contains(menu, "choose ") {
		t.Errorf("menu after the delete:\n%s", menu)
	}
	env.requireNoFirstBoot("expired", nodeMAC, profiles)
}
