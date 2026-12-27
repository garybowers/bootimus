package server

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"bootimus/internal/auth"
	"bootimus/internal/models"
	"bootimus/internal/storage"
	"bootimus/internal/storage/storagetest"
)

const isoBody = "first half of the image, second half of the image"

type downloadEnv struct {
	store   storage.Storage
	auth    *auth.Manager
	dataDir string
	isoDir  string
	origin  *httptest.Server
	release chan struct{}
	arrived chan string
	server  *Server
	handler http.Handler
}

func newDownloadEnv(t *testing.T) *downloadEnv {
	t.Helper()
	e := &downloadEnv{store: storagetest.New(t), dataDir: t.TempDir(), isoDir: t.TempDir(), release: make(chan struct{}), arrived: make(chan string, 20)}
	mgr, err := auth.NewManager(e.store, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.auth = mgr
	for name, admin := range map[string]bool{"operator": true, "viewer": false} {
		user := &models.User{Username: name, Enabled: true, IsAdmin: admin, Source: models.UserSourceLocal}
		if err := user.SetPassword(name + "-password"); err != nil {
			t.Fatal(err)
		}
		if err := e.store.CreateUser(user); err != nil {
			t.Fatal(err)
		}
	}
	e.origin = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, ".iso") {
			http.NotFound(w, r)
			return
		}
		half := len(isoBody) / 2
		w.Header().Set("Content-Length", strconv.Itoa(len(isoBody)))
		io.WriteString(w, isoBody[:half])
		w.(http.Flusher).Flush()
		if strings.Contains(r.URL.Path, "short") {
			return
		}
		e.arrived <- r.URL.Path
		select {
		case <-e.release:
			io.WriteString(w, isoBody[half:])
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(e.origin.Close)
	t.Cleanup(e.origin.CloseClientConnections)
	e.start(t)
	return e
}

func (e *downloadEnv) start(t *testing.T) {
	t.Helper()
	srv := &Server{config: &Config{Storage: e.store, Auth: e.auth, ServerAddr: "10.0.0.1", HTTPPort: 8080, DataDir: e.dataDir, ISODir: e.isoDir}}
	mux := http.NewServeMux()
	srv.setupAdminInterface(mux)
	t.Cleanup(srv.audit.wait)
	t.Cleanup(func() { srv.Shutdown() })
	e.server, e.handler = srv, mux
}

func (e *downloadEnv) restart(t *testing.T) {
	t.Helper()
	if err := e.server.Shutdown(); err != nil {
		t.Fatal(err)
	}
	e.start(t)
}

func (e *downloadEnv) call(t *testing.T, user, method, path string, body, data interface{}) int {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(encoded))
	req.Header.Set("Content-Type", "application/json")
	token, err := e.auth.GenerateToken(user, user == "operator")
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	if data != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), &struct {
			Data interface{} `json:"data"`
		}{data}); err != nil {
			t.Fatalf("%s %s answered %d %s: %v", method, path, rec.Code, rec.Body, err)
		}
	}
	return rec.Code
}

func (e *downloadEnv) download(t *testing.T, name string) {
	t.Helper()
	if code := e.call(t, "operator", http.MethodPost, "/api/images/download", map[string]string{"url": e.origin.URL + "/" + name}, nil); code != http.StatusAccepted {
		t.Fatalf("download of %s answered %d", name, code)
	}
}

func (e *downloadEnv) waitArrived(t *testing.T) {
	t.Helper()
	select {
	case <-e.arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("the download did not reach the origin")
	}
}

type progressView struct {
	Status          string `json:"status"`
	State           string `json:"state"`
	Error           string `json:"error"`
	DownloadedBytes int64  `json:"downloaded_bytes"`
}

func (e *downloadEnv) progress(t *testing.T, name string) progressView {
	t.Helper()
	var view progressView
	e.call(t, "operator", http.MethodGet, "/api/downloads/progress?filename="+name, nil, &view)
	return view
}

func (e *downloadEnv) waitProgress(t *testing.T, name string, reached func(progressView) bool) progressView {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		view := e.progress(t, name)
		if reached(view) {
			return view
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s is still %+v", name, view)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func finished(view progressView) bool { return view.Status != "downloading" }

func (e *downloadEnv) images(t *testing.T) []models.Image {
	t.Helper()
	if code := e.call(t, "operator", http.MethodPost, "/api/scan", nil, nil); code != http.StatusOK {
		t.Fatalf("scan answered %d", code)
	}
	var images []models.Image
	e.call(t, "operator", http.MethodGet, "/api/images", nil, &images)
	return images
}

func (e *downloadEnv) requireOffered(t *testing.T, when string, names ...string) {
	t.Helper()
	images := e.images(t)
	offered, err := e.store.GetImagesForClient("")
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range [][]models.Image{images, offered} {
		got := map[string]int64{}
		for _, image := range list {
			got[image.Filename] = image.Size
		}
		if len(got) != len(names) {
			t.Errorf("%s: images are %v, want %v", when, got, names)
		}
		for _, name := range names {
			if got[name] != int64(len(isoBody)) {
				t.Errorf("%s: %s is recorded with %d bytes, want %d", when, name, got[name], len(isoBody))
			}
		}
	}
}

func (e *downloadEnv) requireFiles(t *testing.T, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(e.isoDir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, entry := range entries {
		if !entry.IsDir() {
			got = append(got, entry.Name())
		}
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("files are %q, want %q", got, want)
	}
}

func TestScanIgnoresAnUnfinishedDownload(t *testing.T) {
	e := newDownloadEnv(t)
	e.download(t, "demo.iso")
	e.waitArrived(t)
	e.waitProgress(t, "demo.iso", func(view progressView) bool { return view.DownloadedBytes > 0 })
	e.requireOffered(t, "during the download")
	close(e.release)
	if view := e.waitProgress(t, "demo.iso", finished); view.Status != "completed" {
		t.Fatalf("progress = %+v", view)
	}
	e.requireFiles(t, "demo.iso")
	e.requireOffered(t, "after the download", "demo.iso")
}

func TestRestartDuringADownload(t *testing.T) {
	e := newDownloadEnv(t)
	e.download(t, "demo.iso")
	e.waitArrived(t)
	e.waitProgress(t, "demo.iso", func(view progressView) bool { return view.DownloadedBytes > 0 })
	e.restart(t)
	e.requireOffered(t, "after the restart")
	e.requireFiles(t)
	if view := e.progress(t, "demo.iso"); view.State != "interrupted" || view.Status != "error" {
		t.Fatalf("progress after the restart = %+v", view)
	}
	close(e.release)
	if code := e.call(t, "operator", http.MethodPost, "/api/jobs/retry?id="+e.jobs(t)[0].ID, nil, nil); code != http.StatusOK {
		t.Fatalf("retry answered %d", code)
	}
	if view := e.waitProgress(t, "demo.iso", finished); view.Status != "completed" {
		t.Fatalf("progress = %+v", view)
	}
	e.requireOffered(t, "after the retry", "demo.iso")
}

func TestCrashDuringADownloadLeavesNoFiles(t *testing.T) {
	e := newDownloadEnv(t)
	work := filepath.Join(e.isoDir, ".bootimus-0011223344556677.partial")
	for path, body := range map[string]string{work: "half", filepath.Join(e.isoDir, "mine.iso"): isoBody} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	if err := e.store.CreateJob(&models.Job{Kind: "image_download", Target: "demo.iso", Title: "demo.iso", State: "running", StartedAt: &now, WorkPath: work}); err != nil {
		t.Fatal(err)
	}
	e.restart(t)
	e.requireFiles(t, "mine.iso")
	if list := e.jobs(t); len(list) != 1 || list[0].State != "interrupted" || !list[0].CanRetry {
		t.Fatalf("jobs = %+v", list)
	}
}

func TestPartialSizeFromAnOlderVersionIsCorrected(t *testing.T) {
	t.Run("on the next scan", func(t *testing.T) {
		e := newDownloadEnv(t)
		if err := e.store.SyncImages([]models.SyncFile{{Name: "demo", Filename: "demo.iso", Size: 5}}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(e.isoDir, "demo.iso"), []byte(isoBody), 0o644); err != nil {
			t.Fatal(err)
		}
		e.requireOffered(t, "after a scan", "demo.iso")
	})
	t.Run("when a download completes", func(t *testing.T) {
		e := newDownloadEnv(t)
		if err := e.store.SyncImages([]models.SyncFile{{Name: "demo", Filename: "demo.iso", Size: 5}}); err != nil {
			t.Fatal(err)
		}
		close(e.release)
		e.download(t, "demo.iso")
		e.waitProgress(t, "demo.iso", finished)
		image, err := e.store.GetImage("demo.iso")
		if err != nil || image.Size != int64(len(isoBody)) {
			t.Fatalf("image = %+v, %v", image, err)
		}
	})
}

func TestShortDownloadFails(t *testing.T) {
	e := newDownloadEnv(t)
	e.download(t, "short.iso")
	if view := e.waitProgress(t, "short.iso", finished); view.Status != "error" || !strings.Contains(view.Error, "incomplete") {
		t.Fatalf("progress = %+v", view)
	}
	e.requireFiles(t)
	e.requireOffered(t, "after a short download")
}

func TestDownloadingTheSameImageTwice(t *testing.T) {
	e := newDownloadEnv(t)
	request := map[string]string{"url": e.origin.URL + "/demo.iso"}
	e.download(t, "demo.iso")
	e.waitArrived(t)
	var answer map[string]string
	if code := e.call(t, "operator", http.MethodPost, "/api/images/download", request, &answer); code != http.StatusConflict || answer["reason"] != "in_progress" || answer["job_id"] == "" {
		t.Fatalf("second request answered %d %v", code, answer)
	}
	close(e.release)
	e.waitProgress(t, "demo.iso", finished)
	answer = nil
	if code := e.call(t, "operator", http.MethodPost, "/api/images/download", request, &answer); code != http.StatusConflict || answer["reason"] != "exists" {
		t.Fatalf("request for a finished image answered %d %v", code, answer)
	}
	if list := e.jobs(t); len(list) != 1 {
		t.Fatalf("jobs = %+v", list)
	}
}

type jobView struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	State     string `json:"state"`
	CanCancel bool   `json:"can_cancel"`
	CanRetry  bool   `json:"can_retry"`
}

func (e *downloadEnv) jobs(t *testing.T) []jobView {
	t.Helper()
	var list []jobView
	if code := e.call(t, "viewer", http.MethodGet, "/api/jobs", nil, &list); code != http.StatusOK {
		t.Fatalf("job list answered %d", code)
	}
	return list
}

func TestDownloadsWaitTheirTurnAndCanBeCancelled(t *testing.T) {
	e := newDownloadEnv(t)
	for _, name := range []string{"a.iso", "b.iso", "c.iso"} {
		e.download(t, name)
	}
	e.waitArrived(t)
	e.waitArrived(t)
	states := map[string]jobView{}
	for _, job := range e.jobs(t) {
		states[job.Title] = job
	}
	if states["a.iso"].State != "running" || states["b.iso"].State != "running" || states["c.iso"].State != "queued" {
		t.Fatalf("jobs = %+v", states)
	}
	if view := e.progress(t, "c.iso"); view.Status != "downloading" || view.State != "queued" {
		t.Errorf("queued download = %+v", view)
	}
	if code := e.call(t, "operator", http.MethodPost, "/api/jobs/cancel?id="+states["a.iso"].ID, nil, nil); code != http.StatusOK {
		t.Fatalf("cancel answered %d", code)
	}
	if view := e.waitProgress(t, "a.iso", finished); view.State != "cancelled" {
		t.Fatalf("progress = %+v", view)
	}
	e.waitArrived(t)
	close(e.release)
	for _, name := range []string{"b.iso", "c.iso"} {
		if view := e.waitProgress(t, name, finished); view.Status != "completed" {
			t.Errorf("%s = %+v", name, view)
		}
	}
	e.requireFiles(t, "b.iso", "c.iso")
	e.requireOffered(t, "after the queue", "b.iso", "c.iso")

	e.server.audit.wait()
	entries, _, err := e.store.ListAuditLogs(storage.AuditLogFilter{})
	if err != nil {
		t.Fatal(err)
	}
	audited := false
	for _, entry := range entries {
		audited = audited || (entry.Path == "/api/jobs/cancel" && entry.Username == "operator")
	}
	if !audited {
		t.Error("cancelling a job is not in the audit log")
	}
	if code := e.call(t, "operator", http.MethodPost, "/api/jobs/clear", nil, nil); code != http.StatusOK || len(e.jobs(t)) != 0 {
		t.Errorf("clear answered %d", code)
	}
	e.requireFiles(t, "b.iso", "c.iso")
}

func TestViewersSeeJobsWithoutSecretsAndCannotChangeThem(t *testing.T) {
	e := newDownloadEnv(t)
	secret := strings.Replace(e.origin.URL, "http://", "http://user:hunter2@", 1)
	for _, name := range []string{"demo.iso", "short.iso"} {
		if code := e.call(t, "operator", http.MethodPost, "/api/images/download", map[string]string{"url": secret + "/" + name + "?token=hunter2", "filename": name}, nil); code != http.StatusAccepted {
			t.Fatalf("download answered %d", code)
		}
	}
	e.waitArrived(t)
	e.waitProgress(t, "short.iso", finished)
	for _, path := range []string{"/api/jobs", "/api/downloads", "/api/downloads/progress?filename=demo.iso", "/api/downloads/progress?filename=short.iso"} {
		var raw json.RawMessage
		if code := e.call(t, "viewer", http.MethodGet, path, nil, &raw); code != http.StatusOK {
			t.Errorf("%s answered %d", path, code)
		}
		if strings.Contains(string(raw), "hunter2") {
			t.Errorf("%s shows a secret: %s", path, raw)
		}
	}
	id := url.QueryEscape(e.jobs(t)[0].ID)
	for _, action := range []string{"cancel?id=" + id, "retry?id=" + id, "dismiss?id=" + id, "clear"} {
		if code := e.call(t, "viewer", http.MethodPost, "/api/jobs/"+action, nil, nil); code != http.StatusForbidden {
			t.Errorf("viewer %s answered %d", action, code)
		}
	}
	if view := e.progress(t, "demo.iso"); view.State != "running" {
		t.Errorf("download is %+v after the viewer's requests", view)
	}
}

func TestScanIgnoresAnUnfinishedUpload(t *testing.T) {
	e := newDownloadEnv(t)
	reader, writer := io.Pipe()
	form := multipart.NewWriter(writer)
	token, err := e.auth.GenerateToken("operator", true)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/images/upload", reader)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.handler.ServeHTTP(rec, req)
	}()
	part, err := form.CreateFormFile("file", "upload.iso")
	if err != nil {
		t.Fatal(err)
	}
	chunk := strings.Repeat("x", 1<<20)
	for range 2 {
		if _, err := io.WriteString(part, chunk); err != nil {
			t.Fatal(err)
		}
	}
	if images := e.images(t); len(images) != 0 {
		t.Errorf("an unfinished upload is listed: %+v", images)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	<-done
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload answered %d %s", rec.Code, rec.Body)
	}
	e.requireFiles(t, "upload.iso")
	if images := e.images(t); len(images) != 1 || images[0].Size != 2<<20 {
		t.Errorf("images = %+v", images)
	}
}
