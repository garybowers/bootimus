package talos

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"bootimus/internal/kubernetes"
	"bootimus/internal/models"
)

const testSchematic = "4a65ab7c0f2d3e58d6f1e6a0c5b9d8e7f60718293a4b5c6d7e8f9012a3b4c5d6"

func TestParseLink(t *testing.T) {
	for raw, want := range map[string]error{
		"https://pxe.factory.talos.dev/pxe/" + testSchematic + "/v1.15.0/metal-amd64":                       nil,
		"  https://pxe.factory.talos.dev/pxe/" + testSchematic + "/v1.15.0-alpha.1/metal-arm64 \n":          nil,
		"http://user:pw@factory.lan:8080/images/pxe/" + testSchematic + "/v1.15.0/metal-amd64?token=secret": nil,
		"https://pxe.factory.talos.dev/pxe/" + testSchematic + "/v1.15.0/metal-amd64-secureboot":            errSecureBoot,
		"https://pxe.factory.talos.dev/pxe/" + testSchematic + "/v1.15.0/aws-amd64":                         errPlatform,
		"https://pxe.factory.talos.dev/pxe/" + testSchematic + "/v1.15.0/metal-riscv64":                     errPlatform,
		"https://factory.talos.dev/image/" + testSchematic + "/v1.15.0/metal-amd64.iso":                     errDiskImage,
		"https://pxe.factory.talos.dev/pxe/short/v1.15.0/metal-amd64":                                       errNotALink,
		"https://pxe.factory.talos.dev/pxe/" + testSchematic + "/latest/metal-amd64":                        errNotALink,
		"https://pxe.factory.talos.dev/": errNotALink,
		"file:///etc/passwd":             errNotALink,
		"ftp://factory.lan/pxe/" + testSchematic + "/v1.15.0/metal-amd64": errNotALink,
		"https://bad host/secret\x7f":                                     errNotALink,
		"":                                                                errNotALink,
	} {
		if _, err := parseLink(raw); !errors.Is(err, want) {
			t.Errorf("%q: %v, want %v", raw, err, want)
		}
	}
	link, err := parseLink("http://user:pw@Factory.lan:8080/images/pxe/" + testSchematic + "/1.15.0/metal-amd64?token=secret")
	if err != nil {
		t.Fatal(err)
	}
	if link.factory() != "http://factory.lan:8080/images" || link.version != "v1.15.0" || link.arch != "amd64" || !link.authenticated() {
		t.Errorf("link = %+v, factory %q", link, link.factory())
	}
	if want := "http://user:pw@factory.lan:8080/images/pxe/" + testSchematic + "/v1.15.0/metal-amd64?token=secret"; link.address() != want {
		t.Errorf("address = %q, want %q", link.address(), want)
	}
}

func scriptWith(lines ...string) string {
	return "#!ipxe\n\nimgfree\n" + strings.Join(lines, "\n") + "\nboot\n"
}

func TestHostileScriptsAreRefused(t *testing.T) {
	const kernel, initrd = "kernel /image/k talos.platform=metal", "initrd /image/i"
	for name, script := range map[string]string{
		"web page":             "<html><body>#!ipxe</body></html>",
		"empty":                "",
		"no kernel":            scriptWith(initrd),
		"no initrd":            scriptWith(kernel),
		"two kernels":          scriptWith(kernel, kernel, initrd),
		"two initrds":          scriptWith(kernel, initrd, initrd),
		"unified image":        scriptWith("kernel /image/metal-amd64-secureboot.uki.efi"),
		"expansion":            scriptWith(kernel+" a=${net0/mac}", initrd),
		"or":                   scriptWith(kernel+" || shell", initrd),
		"and":                  scriptWith(kernel+" && shell", initrd),
		"semicolon":            scriptWith(kernel+" ; shell", initrd),
		"comment":              scriptWith(kernel+" #rest", initrd),
		"continued line":       scriptWith(kernel+` \`, initrd),
		"carriage return":      scriptWith(kernel+" a\rshell", initrd),
		"escape character":     scriptWith(kernel+" \x1b[2J", initrd),
		"invalid text":         scriptWith(kernel+" \xff", initrd),
		"very long options":    scriptWith(kernel+" "+strings.Repeat("a", maxArgsLength), initrd),
		"very long script":     scriptWith(kernel, initrd, strings.Repeat("\n", maxScriptLength)),
		"file on another host": scriptWith("kernel http://attacker.example/k", initrd),
		"file on another port": scriptWith(kernel, "initrd http://127.0.0.1:1/i"),
		"local file":           scriptWith("kernel file:///etc/passwd", initrd),
		"expanded address":     scriptWith("kernel http://${next-server}/k", initrd),
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(script)) }))
			defer server.Close()
			linked, err := Provider{}.ReadLink(t.Context(), server.URL+"/pxe/"+testSchematic+"/v1.15.0/metal-amd64")
			if err == nil {
				t.Fatalf("accepted: %+v", linked)
			}
			if strings.Contains(err.Error(), testSchematic) || strings.Contains(err.Error(), "attacker") {
				t.Errorf("the error repeats the script: %v", err)
			}
		})
	}
}

func TestReadLinkKeepsTheOptionsAndPassesTheLoginOn(t *testing.T) {
	const args = "talos.platform=metal  console=tty0 siderolink.api=https://omni.example.test?jointoken=abc&grpc=1 name=a;b"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, _ := r.BasicAuth(); user != "user" || password != "pw" || r.URL.Query().Get("token") != "secret" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		w.Write([]byte("#!ipxe\r\nkernel /image/k " + args + "\r\ninitrd /image/i\r\nboot\r\n"))
	}))
	defer server.Close()
	path := "/pxe/" + testSchematic + "/v1.15.0/metal-arm64"
	if _, err := (Provider{}).ReadLink(t.Context(), server.URL+path); !errors.Is(err, kubernetes.ErrLinkRefused) {
		t.Fatalf("without the login: %v", err)
	}
	linked, err := Provider{}.ReadLink(t.Context(), strings.Replace(server.URL, "http://", "http://user:pw@", 1)+path+"?token=secret")
	if err != nil {
		t.Fatal(err)
	}
	image := linked.Image
	if image.KernelArgs != args || !image.SelfJoining || image.Arch != "arm64" || image.Factory != server.URL || image.ImageRef != testSchematic || !linked.Authenticated {
		t.Errorf("image = %+v", image)
	}
	for i, name := range []string{"vmlinuz", "initramfs.xz"} {
		address, err := url.Parse(linked.Assets[i].URL)
		if err != nil {
			t.Fatal(err)
		}
		if password, _ := address.User.Password(); password != "pw" || address.Query().Get("token") != "secret" || linked.Assets[i].Path != name {
			t.Errorf("asset = %+v", linked.Assets[i])
		}
	}
}

func TestReadLinkFollowsRedirectsOfTheFactory(t *testing.T) {
	final := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Referer() != "" || r.Header.Get("Authorization") != "" {
			t.Errorf("the redirect passed on %q and %q", r.Referer(), r.Header.Get("Authorization"))
		}
		w.Write([]byte(scriptWith("kernel /k a=b", "initrd /i")))
	}))
	defer final.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, final.URL+r.URL.Path, http.StatusFound)
	}))
	defer first.Close()
	linked, err := Provider{}.ReadLink(t.Context(), strings.Replace(first.URL, "http://", "http://user:pw@", 1)+"/pxe/"+testSchematic+"/v1.15.0/metal-amd64?token=secret")
	if err != nil {
		t.Fatal(err)
	}
	if linked.Assets[0].URL != final.URL+"/k" || linked.Image.Factory != first.URL {
		t.Errorf("linked = %+v", linked)
	}

	loop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, r.URL.Path, http.StatusFound) }))
	defer loop.Close()
	if _, err := (Provider{}).ReadLink(t.Context(), loop.URL+"/pxe/"+testSchematic+"/v1.15.0/metal-amd64"); !errors.Is(err, errRedirect) {
		t.Errorf("loop: %v", err)
	}
}

func TestScriptsCheckTheProcessor(t *testing.T) {
	ctx := kubernetes.BootContext{AssetBaseURL: "http://10.0.0.1/node-images", AssetQuery: "?m=a&t=b", RetryURL: "http://10.0.0.1/menu.ipxe?mac=a"}
	for arch, firmware := range map[string][]string{"amd64": {"x86_64", "i386"}, "arm64": {"arm64"}, "": {"x86_64", "i386"}} {
		image := &models.NodeImage{Version: "v1.15.0", Arch: arch, Revision: "rev", SelfJoining: true, KernelArgs: "siderolink.api=x"}
		script, err := Provider{}.JoinScript(image, &models.Client{}, ctx)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(script, "iseq ${buildarch}") != len(firmware) {
			t.Errorf("%q: script\n%s", arch, script)
		}
		for _, name := range firmware {
			if !strings.Contains(script, "iseq ${buildarch} "+name+" && goto node_image ||\n") {
				t.Errorf("%q: %s is not accepted", arch, name)
			}
		}
		if !strings.Contains(script, "kernel http://10.0.0.1/node-images/rev/vmlinuz?m=a&t=b initrd=initramfs.xz siderolink.api=x || goto node_failed\ninitrd http://10.0.0.1/node-images/rev/initramfs.xz?m=a&t=b || goto node_failed\n") {
			t.Errorf("%q: script\n%s", arch, script)
		}
	}
	unsafe := &models.NodeImage{SelfJoining: true, KernelArgs: "a || shell"}
	if _, err := (Provider{}).JoinScript(unsafe, &models.Client{}, ctx); err == nil {
		t.Error("unsafe stored options were used")
	}
}

func TestClusterArgsLeaveTheJoinSettingsOut(t *testing.T) {
	for factory, want := range map[string]string{
		"": fixedArgs,
		"a=b console=tty0 siderolink.api=x siderolink.machine=y talos.events.sink=z talos.logging.kernel=q talos.config=http://other initrd=other": "a=b console=tty0 console=ttyS0",
		"console=ttyS0,115200 a=b":   "console=ttyS0,115200 a=b",
		"console=ttyS0 console=tty0": "console=ttyS0 console=tty0",
	} {
		if got, err := clusterArgs(factory); err != nil || got != want {
			t.Errorf("%q: %q, %v, want %q", factory, got, err, want)
		}
	}
}

func TestTheFactoryHasTimeToBuildANewImage(t *testing.T) {
	if scriptTimeout < 2*time.Minute {
		t.Errorf("a factory that builds a new image is given up on after %s", scriptTimeout)
	}
}
