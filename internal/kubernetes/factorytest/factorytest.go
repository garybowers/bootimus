package factorytest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"bootimus/internal/kubernetes"
	"bootimus/internal/kubernetes/talos"
	"bootimus/internal/models"
)

const (
	Schematic   = "4a65ab7c0f2d3e58d6f1e6a0c5b9d8e7f60718293a4b5c6d7e8f9012a3b4c5d6"
	JoinToken   = "w7JOINTOKENw7"
	LinkToken   = "zzLINKTOKENzz"
	Password    = "qqPASSWORDqq"
	Signature   = "kkSIGNATUREkk"
	BaseArgs    = "talos.platform=metal console=tty0 init_on_alloc=1 slab_nomerge pti=on printk.devkmsg=on"
	JoinArgs    = "siderolink.api=https://omni.example.test?jointoken=" + JoinToken + "&grpc=1 talos.events.sink=[fdae::1]:8091 talos.logging.kernel=tcp://[fdae::1]:8092"
	Kernel      = "MZ kernel for the test machine"
	storagePath = "/signed/"
)

type Factory struct {
	URL     string
	Storage string

	mu       sync.Mutex
	args     string
	script   string
	login    bool
	initrd   string
	truncate bool
	hold     chan struct{}
	requests []*http.Request
}

func New(t testing.TB) *Factory {
	t.Helper()
	factory := &Factory{args: BaseArgs + " " + JoinArgs, initrd: strings.Repeat("initramfs ", 5000)}
	storage := httptest.NewServer(http.HandlerFunc(factory.serveFiles))
	front := httptest.NewServer(http.HandlerFunc(factory.serveFactory))
	t.Cleanup(func() {
		factory.Release()
		front.Close()
		storage.Close()
	})
	factory.URL, factory.Storage = front.URL, storage.URL
	return factory
}

func (f *Factory) UseAsDefault(t testing.TB) {
	t.Helper()
	previous, err := kubernetes.GetProvider(models.ProviderTalos)
	if err != nil {
		t.Fatal(err)
	}
	kubernetes.RegisterProvider(talos.Provider{Factory: f.URL})
	t.Cleanup(func() { kubernetes.RegisterProvider(previous) })
}

func (f *Factory) Link(version, arch string) string {
	return fmt.Sprintf("%s/pxe/%s/%s/metal-%s", f.URL, Schematic, version, arch)
}

func (f *Factory) change(apply func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	apply()
}

func (f *Factory) SetArgs(args string)     { f.change(func() { f.args = args }) }
func (f *Factory) SetScript(script string) { f.change(func() { f.script = script }) }
func (f *Factory) SetInitrd(body string)   { f.change(func() { f.initrd = body }) }
func (f *Factory) RequireLogin(on bool)    { f.change(func() { f.login = on }) }
func (f *Factory) Truncate(on bool)        { f.change(func() { f.truncate = on }) }

func (f *Factory) Hold() { f.change(func() { f.hold = make(chan struct{}) }) }

func (f *Factory) Release() {
	f.change(func() {
		if f.hold != nil {
			close(f.hold)
			f.hold = nil
		}
	})
}

func (f *Factory) Initrd() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.initrd
}

func (f *Factory) Requests() []*http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*http.Request(nil), f.requests...)
}

func (f *Factory) loggedIn(r *http.Request) bool {
	_, password, _ := r.BasicAuth()
	return password == Password || r.URL.Query().Get("token") == LinkToken
}

func (f *Factory) serveFactory(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Clone(r.Context()))
	args, script, login := f.args, f.script, f.login
	f.mu.Unlock()
	if login && !f.loggedIn(r) {
		http.Error(w, "login required for "+r.URL.String(), http.StatusUnauthorized)
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 4 || parts[1] != Schematic {
		http.Error(w, "unknown schematic in "+r.URL.String(), http.StatusNotFound)
		return
	}
	switch parts[0] {
	case "pxe":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if script != "" {
			fmt.Fprint(w, script)
			return
		}
		arch := strings.TrimPrefix(parts[3], "metal-")
		image := fmt.Sprintf("http://%s/image/%s/%s", r.Host, parts[1], parts[2])
		fmt.Fprintf(w, "#!ipxe\n\nimgfree\nkernel %s/kernel-%s %s\ninitrd %s/initramfs-%s.xz\nboot\n", image, arch, args, image, arch)
	case "image":
		target := f.Storage + storagePath + parts[2] + "/" + parts[3] + "?" + url.Values{"signature": {Signature}}.Encode()
		http.Redirect(w, r, target, http.StatusFound)
	default:
		http.NotFound(w, r)
	}
}

func (f *Factory) serveFiles(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Clone(r.Context()))
	initrd, truncate, hold := f.initrd, f.truncate, f.hold
	f.mu.Unlock()
	if r.URL.Query().Get("signature") != Signature {
		http.Error(w, "bad signature", http.StatusForbidden)
		return
	}
	if strings.Contains(r.URL.Path, "/kernel-") {
		fmt.Fprint(w, Kernel)
		return
	}
	w.Header().Set("Content-Length", fmt.Sprint(len(initrd)))
	if truncate {
		fmt.Fprint(w, initrd[:len(initrd)/2])
		return
	}
	if hold != nil {
		fmt.Fprint(w, initrd[:10])
		w.(http.Flusher).Flush()
		select {
		case <-hold:
		case <-r.Context().Done():
			return
		}
		fmt.Fprint(w, initrd[10:])
		return
	}
	fmt.Fprint(w, initrd)
}
