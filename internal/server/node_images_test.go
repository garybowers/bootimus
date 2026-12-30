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
	env.server.webhookNotifier = webhook.New(env.store)
	env.server.audit.notifier = env.server.webhookNotifier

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
