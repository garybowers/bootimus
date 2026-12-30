package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"bootimus/internal/jobs"
	"bootimus/internal/kubernetes/factorytest"
	"bootimus/internal/models"
	"bootimus/internal/storage"
	"bootimus/internal/webhook"
)

const nodeMAC = "aa:bb:cc:dd:ee:11"

type syncBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *syncBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(data)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

type nodeEnv struct {
	*accessEnv
	t       *testing.T
	factory *factorytest.Factory
	boot    *httptest.Server
	logs    *syncBuffer
	answers *syncBuffer
	hooks   *syncBuffer
}

func newNodeEnv(t *testing.T) *nodeEnv {
	t.Helper()
	env := &nodeEnv{accessEnv: newAccessEnv(t), t: t, factory: factorytest.New(t), logs: &syncBuffer{}, answers: &syncBuffer{}, hooks: &syncBuffer{}}
	log.SetOutput(env.logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(env.hooks, r.Body)
		env.hooks.Write([]byte("\n"))
	}))
	t.Cleanup(receiver.Close)
	if err := env.store.UpdateWebhookConfig(&models.WebhookConfig{URL: receiver.URL, Enabled: true, OnEnrollment: true, OnAdminAction: true, OnBootStarted: true}); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/node-images/", env.server.handleNodeImageFile)
	mux.HandleFunc("/node-boot", env.server.handleNodeBoot)
	mux.HandleFunc("/menu.ipxe", env.server.handleIPXEMenu)
	mux.HandleFunc("/machineconfig", env.server.handleMachineConfig)
	env.boot = httptest.NewServer(mux)
	t.Cleanup(env.boot.Close)
	host, port, err := net.SplitHostPort(strings.TrimPrefix(env.boot.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	env.server.config.ServerAddr = host
	fmt.Sscan(port, &env.server.config.HTTPPort)
	return env
}

func (e *nodeEnv) call(method, path string, body interface{}, target interface{}) (int, string) {
	e.t.Helper()
	return e.callAs(e.admin, method, path, body, target)
}

func (e *nodeEnv) callAs(token, method, path string, body interface{}, target interface{}) (int, string) {
	e.t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		e.t.Fatal(err)
	}
	request := httptest.NewRequest(method, path, bytes.NewReader(payload))
	request.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()
	e.handler.ServeHTTP(recorder, request)
	fmt.Fprintf(e.answers, "%s %s %s\n", method, path, recorder.Body.String())
	if target != nil {
		answer := struct {
			Data interface{} `json:"data"`
		}{target}
		if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
			e.t.Fatalf("%s %s: %v in %s", method, path, err, recorder.Body)
		}
	}
	return recorder.Code, recorder.Body.String()
}

type importAnswer struct {
	Image struct {
		ID       uint   `json:"id"`
		Name     string `json:"name"`
		ImageRef string `json:"image_ref"`
	} `json:"image"`
	JobID string `json:"job_id"`
}

func (e *nodeEnv) importLink(body map[string]interface{}) importAnswer {
	e.t.Helper()
	var answer importAnswer
	if code, text := e.call(http.MethodPost, "/api/node-images/import", body, &answer); code != http.StatusAccepted {
		e.t.Fatalf("import answered %d %s", code, text)
	}
	return answer
}

func (e *nodeEnv) finish(jobID string) jobs.Job {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		job, err := e.server.jobs.Get(jobID)
		if err != nil {
			e.t.Fatal(err)
		}
		if !job.Active() {
			return job
		}
		time.Sleep(5 * time.Millisecond)
	}
	e.t.Fatalf("job %s did not finish", jobID)
	return jobs.Job{}
}

func (e *nodeEnv) readyImage() *models.NodeImage {
	e.t.Helper()
	answer := e.importLink(map[string]interface{}{"url": e.factory.Link("v1.15.0", "amd64")})
	if job := e.finish(answer.JobID); job.State != jobs.StateSucceeded {
		e.t.Fatalf("download ended %+v", job)
	}
	return e.image(answer.Image.ID)
}

func (e *nodeEnv) image(id uint) *models.NodeImage {
	e.t.Helper()
	image, err := e.store.GetNodeImage(id)
	if err != nil {
		e.t.Fatal(err)
	}
	return image
}

func (e *nodeEnv) assign(id uint, macs ...string) []struct {
	MAC   string
	OK    bool
	Error string
} {
	e.t.Helper()
	var answer struct {
		Results []struct {
			MAC   string
			OK    bool
			Error string
		}
	}
	if code, body := e.call(http.MethodPost, "/api/node-images/nodes/assign", map[string]interface{}{"node_image_id": id, "macs": macs}, &answer); code != http.StatusOK {
		e.t.Fatalf("assign answered %d %s", code, body)
	}
	return answer.Results
}

func (e *nodeEnv) client(mac string) *models.Client {
	e.t.Helper()
	client, err := e.store.GetClient(mac)
	if err != nil {
		e.t.Fatal(err)
	}
	return client
}

func (e *nodeEnv) fetch(address string) (int, string) {
	e.t.Helper()
	response, err := http.Get(address)
	if err != nil {
		e.t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return response.StatusCode, string(body)
}

func (e *nodeEnv) menu(mac string) string {
	e.t.Helper()
	code, body := e.fetch(e.boot.URL + "/menu.ipxe?mac=" + mac)
	if code != http.StatusOK {
		e.t.Fatalf("menu answered %d", code)
	}
	return body
}

func scriptURL(t *testing.T, script, command string) string {
	t.Helper()
	match := regexp.MustCompile(`(?m)^` + command + ` (\S+)`).FindStringSubmatch(script)
	if match == nil {
		t.Fatalf("no %s line in\n%s", command, script)
	}
	return match[1]
}

func (e *nodeEnv) revisions() []string {
	e.t.Helper()
	entries, err := os.ReadDir(filepath.Join(e.server.config.DataDir, "node-images"))
	if err != nil && !os.IsNotExist(err) {
		e.t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestLinkedNodeImageBootsAndInstalls(t *testing.T) {
	env := newNodeEnv(t)
	image := env.readyImage()
	if image.Name != "Talos v1.15.0 (amd64)" || !image.SelfJoining || !image.Downloaded || image.Arch != "amd64" || image.Factory != env.factory.URL {
		t.Fatalf("image = %+v", image)
	}
	if results := env.assign(image.ID, "AA-BB-CC-DD-EE-11"); len(results) != 1 || !results[0].OK || results[0].MAC != nodeMAC {
		t.Fatalf("results = %+v", results)
	}

	script := env.menu(nodeMAC)
	if want := "initrd=initramfs.xz " + factorytest.BaseArgs + " " + factorytest.JoinArgs + " || goto node_failed\n"; !strings.Contains(script, want) {
		t.Fatalf("script misses %q:\n%s", want, script)
	}
	if strings.Contains(script, "talos.config=") || strings.Contains(script, factorytest.Schematic) || strings.Contains(script, env.factory.URL) {
		t.Fatalf("unexpected script:\n%s", script)
	}
	if code, body := env.fetch(scriptURL(t, script, "kernel")); code != http.StatusOK || body != factorytest.Kernel {
		t.Fatalf("kernel = %d %q", code, body)
	}
	if state := env.client(nodeMAC).EnrollmentState; state != models.EnrollmentStateApproved {
		t.Fatalf("state after the kernel = %q", state)
	}
	if code, body := env.fetch(scriptURL(t, script, "initrd")); code != http.StatusOK || body != env.factory.Initrd() {
		t.Fatalf("initramfs = %d, %d bytes", code, len(body))
	}
	env.waitForState(nodeMAC, models.EnrollmentStateInstalling)

	menu := env.menu(nodeMAC)
	if state := env.client(nodeMAC).EnrollmentState; state != models.EnrollmentStateInstalled {
		t.Fatalf("state after the next boot = %q", state)
	}
	if strings.Contains(menu, factorytest.JoinToken) || !strings.Contains(menu, "--default local") {
		t.Fatalf("the installed machine should start from its disk:\n%s", menu)
	}
}

func (e *nodeEnv) waitForState(mac, want string) {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for e.client(mac).EnrollmentState != want {
		if time.Now().After(deadline) {
			e.t.Fatalf("state = %q, want %q", e.client(mac).EnrollmentState, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (e *nodeEnv) requireNoSecrets(where, text string, secrets ...string) {
	e.t.Helper()
	if len(secrets) == 0 {
		secrets = []string{factorytest.Schematic, factorytest.JoinToken, "jointoken", "omni.example.test", factorytest.LinkToken, factorytest.Password, factorytest.Signature}
	}
	for _, secret := range secrets {
		if at := strings.Index(text, secret); at >= 0 {
			e.t.Errorf("%s holds %q: ...%s...", where, secret, text[max(0, at-150):min(len(text), at+150)])
		}
	}
}

func TestNodeImageSecretsStayHidden(t *testing.T) {
	env := newNodeEnv(t)
	env.factory.RequireLogin(true)
	withToken := env.factory.Link("v1.15.0", "amd64") + "?token=" + factorytest.LinkToken
	withPassword := strings.Replace(withToken[:strings.Index(withToken, "?")], "http://", "http://user:"+factorytest.Password+"@", 1)

	if code, _ := env.call(http.MethodPost, "/api/node-images/import", map[string]string{"url": env.factory.Link("v1.15.0", "amd64")}, nil); code != http.StatusBadRequest {
		t.Fatalf("import without the login answered %d", code)
	}
	if code, _ := env.call(http.MethodPost, "/api/node-images/import", map[string]string{"url": "http://127.0.0.1:1/pxe/" + factorytest.Schematic + "/v1.15.0/metal-amd64?token=" + factorytest.LinkToken}, nil); code != http.StatusBadRequest {
		t.Fatalf("import from an unreachable factory answered %d", code)
	}

	env.factory.Truncate(true)
	first := env.importLink(map[string]interface{}{"url": withToken})
	if job := env.finish(first.JobID); job.State != jobs.StateFailed || job.Error == "" {
		t.Fatalf("job = %+v", job)
	}
	rows, err := env.store.ListJobs()
	if err != nil || len(rows) != 1 {
		t.Fatalf("jobs = %+v, %v", rows, err)
	}
	env.requireNoSecrets("the failed job row", fmt.Sprintf("%+v", rows[0]))

	env.factory.Truncate(false)
	if code, body := env.call(http.MethodPost, "/api/jobs/retry?id="+first.JobID, nil, nil); code != http.StatusOK {
		t.Fatalf("retry answered %d %s", code, body)
	}
	if job := env.finish(first.JobID); job.State != jobs.StateSucceeded {
		t.Fatalf("retried job = %+v", job)
	}
	image := env.image(first.Image.ID)
	if strings.Contains(fmt.Sprintf("%+v", *image), factorytest.LinkToken) {
		t.Fatalf("the link token was saved: %+v", *image)
	}

	second := env.importLink(map[string]interface{}{"url": withPassword, "id": image.ID})
	if job := env.finish(second.JobID); job.State != jobs.StateSucceeded {
		t.Fatalf("update = %+v", job)
	}
	if text := fmt.Sprintf("%+v", *env.image(image.ID)); strings.Contains(text, factorytest.Password) || strings.Contains(text, "user") {
		t.Fatalf("the link password was saved: %s", text)
	}

	env.assign(image.ID, nodeMAC)
	cluster := &models.Cluster{Name: "prod", NodeImageID: &image.ID, WorkerConfig: testWorkerConfig}
	if err := env.store.CreateCluster(cluster); err != nil {
		t.Fatal(err)
	}
	clusterMAC := "aa:bb:cc:dd:ee:22"
	if code, body := env.call(http.MethodPost, "/api/clusters/nodes/assign", map[string]interface{}{"mac": clusterMAC, "cluster_id": cluster.ID, "role": "worker"}, nil); code != http.StatusOK {
		t.Fatalf("cluster assign answered %d %s", code, body)
	}

	look := func(stage string) {
		t.Helper()
		revision, tokens := env.image(image.ID).Revision, []string{env.client(clusterMAC).EnrollmentToken}
		if token := env.client(nodeMAC).EnrollmentToken; token != "" {
			tokens = append(tokens, token)
		}
		for _, account := range []string{env.admin, env.viewer} {
			for _, path := range []string{
				"/api/node-images", "/api/node-images/nodes", fmt.Sprintf("/api/node-images/nodes?id=%d", image.ID), "/api/clients", "/api/clients?mac=" + nodeMAC,
				"/api/clusters", fmt.Sprintf("/api/clusters/nodes?id=%d", cluster.ID), "/api/jobs", "/api/logs", "/api/clients/timeline?mac=" + nodeMAC, "/api/clients/effective?mac=" + nodeMAC,
				"/api/clients/menu-preview?mac=" + nodeMAC, "/api/clients/menu-preview?mac=" + clusterMAC, "/api/server-info", "/api/sync/manifest", "/api/audit", "/api/stats", "/api/webhook",
			} {
				code, body := env.callAs(account, http.MethodGet, path, nil, nil)
				if code != http.StatusOK && !(account == env.viewer && code == http.StatusForbidden) && !strings.Contains(path, "sync") && !strings.Contains(path, "audit") {
					t.Errorf("%s: GET %s answered %d %s", stage, path, code, body)
				}
				env.requireNoSecrets(stage+": GET "+path, body, append(tokens, revision)...)
			}
			for _, address := range []string{env.boot.URL + "/menu.ipxe?mac=" + nodeMAC, env.boot.URL + "/node-boot?m=" + nodeMAC + "&t=" + env.client(nodeMAC).EnrollmentToken} {
				reply := env.server.emulateBootRequest(emulatedRequest{URL: address}, "viewer", false)
				env.requireNoSecrets(stage+": emulated "+address, reply.Script+reply.Message, append(tokens, revision, factorytest.Schematic, factorytest.JoinToken)...)
			}
		}
	}
	look("approved")
	script := env.menu(nodeMAC)
	env.fetch(scriptURL(t, script, "initrd"))
	env.waitForState(nodeMAC, models.EnrollmentStateInstalling)
	look("installing")
	env.menu(nodeMAC)
	env.menu(clusterMAC)
	look("installed")
	env.fetch(env.boot.URL + "/node-images/" + factorytest.Schematic + "?m=" + nodeMAC + "&t=" + env.client(nodeMAC).EnrollmentToken)

	env.server.audit.wait()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(env.hooks.String(), webhook.EventInstallCompleted) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	for _, event := range []string{webhook.EventNodeApproved, webhook.EventInstallStarted, webhook.EventInstallCompleted, webhook.EventAdminAction} {
		if !strings.Contains(env.hooks.String(), event) {
			t.Errorf("no %s webhook in\n%s", event, env.hooks.String())
		}
	}
	env.requireNoSecrets("the API answers", env.answers.String())
	env.requireNoSecrets("the log", env.logs.String())
	env.requireNoSecrets("the webhooks", env.hooks.String())
	entries, _, err := env.store.ListAuditLogs(storage.AuditLogFilter{})
	if err != nil || len(entries) == 0 {
		t.Fatalf("audit = %v, %v", entries, err)
	}
	env.requireNoSecrets("the audit log", fmt.Sprintf("%+v", entries))
	rows, err = env.store.ListJobs()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		env.requireNoSecrets("a job row", fmt.Sprintf("%+v", *row))
	}
	filepath.Walk(filepath.Join(env.server.config.DataDir, "node-images"), func(path string, _ os.FileInfo, _ error) error {
		env.requireNoSecrets("a file path", path)
		return nil
	})
	for _, request := range env.factory.Requests() {
		env.requireNoSecrets("a Referer header", request.Referer())
	}
	for _, request := range env.factory.Requests() {
		if strings.HasPrefix(request.URL.Path, "/signed/") && (request.Header.Get("Authorization") != "" || request.URL.Query().Has("token")) {
			t.Error("the link login was sent to the storage server")
		}
	}
}

func TestNodeImageFilesNeedAValidToken(t *testing.T) {
	env := newNodeEnv(t)
	image := env.readyImage()
	other := env.importLink(map[string]interface{}{"url": env.factory.Link("v1.15.0", "arm64")})
	if job := env.finish(other.JobID); job.State != jobs.StateSucceeded || other.Image.Name != "Talos v1.15.0 (arm64)" {
		t.Fatalf("second image: %+v, %+v", other, job)
	}
	env.assign(image.ID, nodeMAC)
	token := env.client(nodeMAC).EnrollmentToken
	mine, foreign := image.Revision, env.image(other.Image.ID).Revision
	query := "?m=" + nodeMAC + "&t=" + token
	for name, test := range map[string]struct {
		path string
		want int
	}{
		"valid":             {mine + "/vmlinuz" + query, http.StatusOK},
		"no token":          {mine + "/vmlinuz", http.StatusForbidden},
		"wrong token":       {mine + "/vmlinuz?m=" + nodeMAC + "&t=" + token + "x", http.StatusForbidden},
		"other machine":     {mine + "/vmlinuz?m=aa:bb:cc:dd:ee:99&t=" + token, http.StatusForbidden},
		"other image":       {foreign + "/vmlinuz" + query, http.StatusNotFound},
		"root listing":      {query, http.StatusNotFound},
		"root, no token":    {"", http.StatusForbidden},
		"directory listing": {mine + "/" + query, http.StatusNotFound},
		"unknown file":      {mine + "/secrets" + query, http.StatusNotFound},
		"traversal":         {mine + "/..%2f..%2fbootimus.db" + query, http.StatusNotFound},
	} {
		if code, body := env.fetch(env.boot.URL + "/node-images/" + test.path); code != test.want {
			t.Errorf("%s: %d, want %d", name, code, test.want)
		} else if code != http.StatusOK && (strings.Contains(body, mine) || strings.Contains(body, foreign)) {
			t.Errorf("%s: the answer names a revision: %s", name, body)
		}
	}
	if err := env.store.UpdateClient(nodeMAC, &models.Client{Enabled: false, Static: true}); err != nil {
		t.Fatal(err)
	}
	if code, _ := env.fetch(env.boot.URL + "/node-images/" + mine + "/vmlinuz" + query); code != http.StatusForbidden {
		t.Errorf("a disabled client got %d", code)
	}
	if menu := env.menu(nodeMAC); strings.Contains(menu, factorytest.JoinToken) {
		t.Error("a disabled client got the join settings")
	}
}

func TestOnlyACompleteInitramfsStartsTheInstall(t *testing.T) {
	env := newNodeEnv(t)
	env.factory.SetInitrd(strings.Repeat("0123456789abcdef", 2<<20))
	image := env.readyImage()
	env.assign(image.ID, nodeMAC)
	address := scriptURL(t, env.menu(nodeMAC), "initrd")
	size := len(env.factory.Initrd())

	get := func(ranges string, read int64) int {
		request, err := http.NewRequest(http.MethodGet, address, nil)
		if err != nil {
			t.Fatal(err)
		}
		if ranges != "" {
			request.Header.Set("Range", ranges)
		}
		response, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if read < 0 {
			io.Copy(io.Discard, response.Body)
		} else {
			io.CopyN(io.Discard, response.Body, read)
		}
		return response.StatusCode
	}
	get("", 1000)
	if code := get("bytes=0-99", -1); code != http.StatusPartialContent {
		t.Fatalf("range answered %d", code)
	}
	if response, err := http.Head(address); err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("HEAD = %v, %v", response, err)
	}
	time.Sleep(200 * time.Millisecond)
	if state := env.client(nodeMAC).EnrollmentState; state != models.EnrollmentStateApproved {
		t.Fatalf("state after partial transfers = %q", state)
	}
	get(fmt.Sprintf("bytes=%d-", size/2), -1)
	env.waitForState(nodeMAC, models.EnrollmentStateInstalling)
}

func TestAnOldTransferDoesNotUseUpANewAssignment(t *testing.T) {
	env := newNodeEnv(t)
	image := env.readyImage()
	env.assign(image.ID, nodeMAC)
	earlier := env.client(nodeMAC)
	if code, body := env.call(http.MethodPost, "/api/clusters/nodes/reinstall", map[string]string{"mac": nodeMAC}, nil); code != http.StatusOK {
		t.Fatalf("reinstall answered %d %s", code, body)
	}
	env.server.nodeImageSent(earlier, image, "")
	if state := env.client(nodeMAC).EnrollmentState; state != models.EnrollmentStateApproved {
		t.Fatalf("state = %q", state)
	}
}

func TestBIOSMachineFallsBackWhenItsDiskDoesNotBoot(t *testing.T) {
	env := newNodeEnv(t)
	image := env.readyImage()
	env.assign(image.ID, nodeMAC)
	env.fetch(scriptURL(t, env.menu(nodeMAC), "initrd"))
	env.waitForState(nodeMAC, models.EnrollmentStateInstalling)

	menu := env.menu(nodeMAC)
	match := regexp.MustCompile(`(?m)^:local\n(?:.*\n)*?iseq \$\{platform\} pcbios && sanboot --no-describe --drive 0x80 \|\|\niseq \$\{platform\} pcbios && chain --replace (\S+) \|\|\nexit$`).FindStringSubmatch(menu)
	if match == nil {
		t.Fatalf("no fallback after the local disk in\n%s", menu)
	}
	code, script := env.fetch(match[1])
	if code != http.StatusOK || !strings.Contains(script, factorytest.JoinArgs) {
		t.Fatalf("fallback answered %d\n%s", code, script)
	}
	env.fetch(scriptURL(t, script, "initrd"))
	env.waitForState(nodeMAC, models.EnrollmentStateInstalling)
	env.menu(nodeMAC)
	env.waitForState(nodeMAC, models.EnrollmentStateInstalled)

	if code, _ := env.call(http.MethodPost, "/api/clusters/nodes/mark-installed", map[string]string{"mac": nodeMAC}, nil); code != http.StatusOK {
		t.Fatalf("mark-installed answered %d", code)
	}
	if menu := env.menu(nodeMAC); strings.Contains(menu, "/node-boot") {
		t.Error("a machine marked as installed still falls back")
	}
	if code, _ := env.fetch(match[1]); code != http.StatusForbidden {
		t.Errorf("the used token still works: %d", code)
	}
}

func TestExpiredNodeTokenEndsTheFallback(t *testing.T) {
	env := newNodeEnv(t)
	image := env.readyImage()
	env.assign(image.ID, nodeMAC)
	token := "expired-token"
	if err := env.store.AssignNodeToImage(nodeMAC, image.ID, token, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if menu := env.menu(nodeMAC); strings.Contains(menu, factorytest.JoinToken) {
		t.Error("an expired assignment still serves the join settings")
	}
	for _, step := range []string{models.EnrollmentStateInstalling, models.EnrollmentStateInstalled} {
		if err := env.store.SetClientEnrollmentState(nodeMAC, step); err != nil {
			t.Fatal(err)
		}
		if menu := env.menu(nodeMAC); strings.Contains(menu, "/node-boot") {
			t.Errorf("%s: an expired token still offers the fallback", step)
		}
	}
	if code, _ := env.fetch(env.boot.URL + "/node-images/" + image.Revision + "/vmlinuz?m=" + nodeMAC + "&t=" + token); code != http.StatusForbidden {
		t.Errorf("an expired token fetched a file: %d", code)
	}
}

func TestUpdatingKeepsTheOldImageUntilTheNewOneIsComplete(t *testing.T) {
	env := newNodeEnv(t)
	image := env.readyImage()
	env.assign(image.ID, nodeMAC)
	before := env.menu(nodeMAC)

	for name, broken := range map[string]func(){
		"truncated": func() { env.factory.Truncate(true) },
		"web page":  func() { env.factory.SetInitrd("<!DOCTYPE html><html>please log in</html>") },
		"empty":     func() { env.factory.SetInitrd("") },
	} {
		initrd := env.factory.Initrd()
		broken()
		answer := env.importLink(map[string]interface{}{"url": env.factory.Link("v1.16.0", "amd64"), "id": image.ID})
		if job := env.finish(answer.JobID); job.State != jobs.StateFailed {
			t.Fatalf("%s: job = %+v", name, job)
		}
		env.factory.Truncate(false)
		env.factory.SetInitrd(initrd)
		if now := env.image(image.ID); now.Revision != image.Revision || now.Version != "v1.15.0" || !now.Downloaded || now.KernelArgs != image.KernelArgs {
			t.Fatalf("%s: the image changed: %+v", name, now)
		}
		if left := env.revisions(); len(left) != 1 || left[0] != image.Revision {
			t.Fatalf("%s: files = %v", name, left)
		}
	}

	env.factory.Hold()
	env.factory.SetArgs(factorytest.BaseArgs + " siderolink.api=https://omni.example.test?jointoken=NEWTOKEN")
	answer := env.importLink(map[string]interface{}{"url": env.factory.Link("v1.16.0", "amd64"), "id": image.ID})
	if code, body := env.call(http.MethodPost, "/api/node-images/import", map[string]interface{}{"url": env.factory.Link("v1.17.0", "amd64"), "id": image.ID}, nil); code != http.StatusConflict {
		t.Fatalf("a second update answered %d %s", code, body)
	}
	if code, _ := env.call(http.MethodPost, fmt.Sprintf("/api/node-images/download?id=%d", image.ID), nil, nil); code != http.StatusConflict {
		t.Fatalf("a second download answered %d", code)
	}
	if during := env.menu(nodeMAC); during != before {
		t.Fatalf("the script changed during the update:\n%s", during)
	}
	if code, _ := env.fetch(scriptURL(t, before, "kernel")); code != http.StatusOK {
		t.Fatalf("the old kernel answered %d during the update", code)
	}
	env.factory.Release()
	if job := env.finish(answer.JobID); job.State != jobs.StateSucceeded || job.Percent != 100 {
		t.Fatalf("job = %+v", job)
	}
	updated := env.image(image.ID)
	if updated.Version != "v1.16.0" || updated.Revision == image.Revision || updated.Name != "Talos v1.16.0 (amd64)" {
		t.Fatalf("image = %+v", updated)
	}
	if left := env.revisions(); len(left) != 1 || left[0] != updated.Revision {
		t.Fatalf("files = %v", left)
	}
	if code, _ := env.fetch(scriptURL(t, before, "initrd")); code != http.StatusNotFound {
		t.Fatalf("the replaced initramfs answered %d", code)
	}
	after := env.menu(nodeMAC)
	if !strings.Contains(after, "NEWTOKEN") {
		t.Fatalf("script after the update:\n%s", after)
	}
	if code, _ := env.fetch(scriptURL(t, after, "initrd")); code != http.StatusOK {
		t.Fatalf("the new initramfs answered %d", code)
	}
}

func TestUpdatesThatWouldBreakMachinesAreRefused(t *testing.T) {
	env := newNodeEnv(t)
	image := env.readyImage()
	refuse := func(name string, body map[string]interface{}, want string) {
		t.Helper()
		code, answer := env.call(http.MethodPost, "/api/node-images/import", body, nil)
		if code != http.StatusBadRequest || !strings.Contains(answer, want) {
			t.Errorf("%s: %d %s", name, code, answer)
		}
	}
	refuse("other processor", map[string]interface{}{"url": env.factory.Link("v1.16.0", "arm64"), "id": image.ID}, "processor")
	refuse("Secure Boot", map[string]interface{}{"url": env.factory.Link("v1.16.0", "amd64-secureboot")}, "Secure Boot")
	refuse("same name", map[string]interface{}{"url": env.factory.Link("v1.16.0", "amd64"), "name": image.Name}, "name")
	env.factory.SetArgs(factorytest.BaseArgs)
	refuse("no join settings", map[string]interface{}{"url": env.factory.Link("v1.16.0", "amd64"), "id": image.ID}, "join settings")
	env.factory.SetScript("<html>log in</html>")
	refuse("not a script", map[string]interface{}{"url": env.factory.Link("v1.16.0", "amd64")}, "boot script")
	if images, err := env.store.ListNodeImages(); err != nil || len(images) != 1 {
		t.Fatalf("images = %v, %v", images, err)
	}
	env.factory.SetScript("")
	env.factory.SetArgs(factorytest.BaseArgs + " " + factorytest.JoinArgs)
	if second := env.importLink(map[string]interface{}{"url": env.factory.Link("v1.15.0", "amd64")}); second.Image.Name != "Talos v1.15.0 (amd64) 2" || second.Image.ImageRef != "" {
		t.Errorf("second image = %+v", second)
	} else {
		env.finish(second.JobID)
	}
}

func TestAssigningNodesRefusesPerMachine(t *testing.T) {
	env := newNodeEnv(t)
	image := env.readyImage()
	cluster := &models.Cluster{Name: "prod", NodeImageID: &image.ID, WorkerConfig: testWorkerConfig}
	if err := env.store.CreateCluster(cluster); err != nil {
		t.Fatal(err)
	}
	clustered, disabled, ordered, fresh := "aa:bb:cc:00:00:01", "aa:bb:cc:00:00:02", "aa:bb:cc:00:00:03", "aa:bb:cc:00:00:04"
	for _, mac := range []string{clustered, disabled, ordered} {
		if err := env.store.CreateClient(&models.Client{MACAddress: mac, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := env.store.AssignNodeToCluster(clustered, cluster.ID, models.ClusterRoleWorker, "", "", "tok", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := env.store.UpdateClient(disabled, &models.Client{Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if err := env.store.PlaceInstallOrder(&models.InstallRecord{MACAddress: ordered, Ordered: true, State: models.InstallStateInstalling, ImageName: "Debian", Token: "order", BootedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	results := env.assign(image.ID, clustered, disabled, ordered, fresh, "nonsense", strings.ToUpper(fresh))
	if len(results) != 5 {
		t.Fatalf("results = %+v", results)
	}
	for i, want := range []string{"cluster", "disabled", "unattended install", "", "MAC address"} {
		if results[i].OK != (want == "") || !strings.Contains(results[i].Error, want) {
			t.Errorf("result %d = %+v, want %q", i, results[i], want)
		}
	}
	if node := env.client(clustered); node.NodeImageID != nil || node.EnrollmentToken != "tok" {
		t.Errorf("the cluster node changed: %+v", node)
	}
	if node := env.client(fresh); node.NodeImageID == nil || *node.NodeImageID != image.ID || node.ClusterID != nil || !node.Static {
		t.Errorf("new node = %+v", node)
	}

	if code, body := env.call(http.MethodPost, "/api/clusters/nodes/assign", map[string]interface{}{"mac": fresh, "cluster_id": cluster.ID, "role": "worker"}, nil); code != http.StatusBadRequest {
		t.Errorf("a machine with a node image joined a cluster: %d %s", code, body)
	}
	if code, body := env.call(http.MethodPost, "/api/installs/order", map[string]interface{}{"clients": []string{fresh}, "image_filename": "debian.iso"}, nil); code == http.StatusOK || !strings.Contains(body, "boots a node image") {
		t.Errorf("an unattended install of a machine with a node image answered %d %s", code, body)
	}

	env.factory.Hold()
	waiting := env.importLink(map[string]interface{}{"url": env.factory.Link("v1.16.0", "amd64")})
	if code, body := env.call(http.MethodPost, "/api/node-images/nodes/assign", map[string]interface{}{"node_image_id": waiting.Image.ID, "macs": []string{fresh}}, nil); code != http.StatusBadRequest {
		t.Errorf("an image that is not downloaded was assigned: %d %s", code, body)
	}
	env.factory.Release()
	env.finish(waiting.JobID)
	env.factory.SetArgs(factorytest.BaseArgs)
	plain := env.importLink(map[string]interface{}{"url": env.factory.Link("v1.17.0", "amd64")})
	env.finish(plain.JobID)
	if plain.Image.ImageRef != factorytest.Schematic {
		t.Errorf("an image without join settings should show its reference: %+v", plain.Image)
	}
	if code, body := env.call(http.MethodPost, "/api/node-images/nodes/assign", map[string]interface{}{"node_image_id": plain.Image.ID, "macs": []string{fresh}}, nil); code != http.StatusBadRequest {
		t.Errorf("an image without join settings was assigned: %d %s", code, body)
	}
}

func TestDeletingANodeImage(t *testing.T) {
	env := newNodeEnv(t)
	image := env.readyImage()
	env.assign(image.ID, nodeMAC)
	path := fmt.Sprintf("/api/node-images/delete?id=%d", image.ID)
	if code, body := env.call(http.MethodDelete, path, nil, nil); code != http.StatusBadRequest || !strings.Contains(body, "waiting") {
		t.Fatalf("delete with a waiting machine answered %d %s", code, body)
	}
	env.fetch(scriptURL(t, env.menu(nodeMAC), "initrd"))
	env.waitForState(nodeMAC, models.EnrollmentStateInstalling)
	env.menu(nodeMAC)

	env.factory.Hold()
	update := env.importLink(map[string]interface{}{"url": env.factory.Link("v1.16.0", "amd64"), "id": image.ID})
	if code, body := env.call(http.MethodDelete, path, nil, nil); code != http.StatusOK {
		t.Fatalf("delete answered %d %s", code, body)
	}
	env.finish(update.JobID)
	if left := env.revisions(); len(left) != 0 {
		t.Errorf("files = %v", left)
	}
	node := env.client(nodeMAC)
	if node.NodeImageID != nil || node.EnrollmentState != models.EnrollmentStateInstalled || node.EnrollmentToken != "" {
		t.Errorf("node = %+v", node)
	}
	if menu := env.menu(nodeMAC); !strings.Contains(menu, "--default local") || strings.Contains(menu, "/node-boot") {
		t.Errorf("menu after the delete:\n%s", menu)
	}
}

func TestRemovingANodeFromItsImage(t *testing.T) {
	env := newNodeEnv(t)
	image := env.readyImage()
	env.assign(image.ID, nodeMAC)
	if code, body := env.call(http.MethodPost, "/api/clusters/nodes/unassign", map[string]string{"mac": nodeMAC}, nil); code != http.StatusOK {
		t.Fatalf("unassign answered %d %s", code, body)
	}
	if node := env.client(nodeMAC); node.NodeImageID != nil || node.EnrollmentState != "" || node.EnrollmentToken != "" {
		t.Fatalf("node = %+v", node)
	}
	if code, body := env.call(http.MethodPost, "/api/clusters/nodes/reinstall", map[string]string{"mac": nodeMAC}, nil); code == http.StatusOK {
		t.Fatalf("reinstall of a removed node answered %s", body)
	}
}

func TestExistingClusterImageKeepsWorkingAndThenUsesTheFactoryOptions(t *testing.T) {
	env := newNodeEnv(t)
	env.factory.UseAsDefault(t)
	image := &models.NodeImage{Name: "talos", Provider: models.ProviderTalos, Version: "v1.10.5", ImageRef: factorytest.Schematic, Downloaded: true}
	twin := &models.NodeImage{Name: "twin", Provider: models.ProviderTalos, Version: "v1.10.5", ImageRef: factorytest.Schematic, Downloaded: true}
	for _, row := range []*models.NodeImage{image, twin} {
		if err := env.store.CreateNodeImage(row); err != nil {
			t.Fatal(err)
		}
	}
	directory := filepath.Join(env.server.config.DataDir, "node-images", "talos", "v1.10.5", factorytest.Schematic)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"vmlinuz": "old kernel", "initramfs.xz": "old initramfs"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cluster := &models.Cluster{Name: "prod", NodeImageID: &image.ID, WorkerConfig: testWorkerConfig, KernelParams: "extra=1"}
	if err := env.store.CreateCluster(cluster); err != nil {
		t.Fatal(err)
	}
	if code, body := env.call(http.MethodPost, "/api/clusters/nodes/assign", map[string]interface{}{"mac": nodeMAC, "cluster_id": cluster.ID, "role": "worker"}, nil); code != http.StatusOK {
		t.Fatalf("assign answered %d %s", code, body)
	}

	script := env.menu(nodeMAC)
	if !strings.Contains(script, "initrd=initramfs.xz init_on_alloc=1 slab_nomerge pti=on console=tty0 console=ttyS0 printk.devkmsg=on talos.platform=metal talos.config=") {
		t.Fatalf("script of the existing image:\n%s", script)
	}
	if code, body := env.fetch(scriptURL(t, script, "initrd")); code != http.StatusOK || body != "old initramfs" {
		t.Fatalf("existing initramfs = %d %q", code, body)
	}
	if state := env.client(nodeMAC).EnrollmentState; state != models.EnrollmentStateApproved {
		t.Fatalf("a cluster node should wait for its machine config, got %q", state)
	}
	if code, _ := env.fetch(strings.SplitN(scriptURL(t, script, "initrd"), "?", 2)[0]); code != http.StatusForbidden {
		t.Fatalf("the existing file was served without a token: %d", code)
	}

	download := func(id uint) {
		t.Helper()
		var answer struct {
			JobID string `json:"job_id"`
		}
		if code, body := env.call(http.MethodPost, fmt.Sprintf("/api/node-images/download?id=%d", id), nil, &answer); code != http.StatusAccepted {
			t.Fatalf("download answered %d %s", code, body)
		}
		if job := env.finish(answer.JobID); job.State != jobs.StateSucceeded {
			t.Fatalf("job = %+v", job)
		}
	}
	download(image.ID)
	if _, err := os.Stat(directory); err != nil {
		t.Fatal("files used by the other image were removed")
	}
	updated := env.image(image.ID)
	if !updated.SelfJoining || updated.Name != "talos" || updated.Revision == "" {
		t.Fatalf("image = %+v", updated)
	}
	script = env.menu(nodeMAC)
	want := "initrd=initramfs.xz " + factorytest.BaseArgs + " console=ttyS0 talos.config=" + env.boot.URL + "/machineconfig?m=${net0/mac}&u=${uuid}&t=" + env.client(nodeMAC).EnrollmentToken + " extra=1 || goto node_failed"
	if !strings.Contains(script, want) {
		t.Fatalf("script misses %q:\n%s", want, script)
	}
	env.requireNoSecrets("the cluster script", script, factorytest.Schematic, factorytest.JoinToken, "siderolink", "talos.events.sink", "talos.logging.kernel")
	if code, _ := env.fetch(scriptURL(t, script, "initrd")); code != http.StatusOK {
		t.Fatal("the new files are not served")
	}

	download(twin.ID)
	if _, err := os.Stat(filepath.Join(env.server.config.DataDir, "node-images", "talos")); !os.IsNotExist(err) {
		t.Errorf("the earlier layout is still there: %v", err)
	}
}
