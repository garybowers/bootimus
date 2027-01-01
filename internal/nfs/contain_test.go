package nfs

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	gonfs "github.com/willscott/go-nfs"
	nfsc "github.com/willscott/go-nfs-client/nfs"
	"github.com/willscott/go-nfs-client/nfs/rpc"
	nfshelper "github.com/willscott/go-nfs/helpers"
)

func mountOverTCP(t *testing.T, h *bootHandler, export string) *nfsc.Target {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go gonfs.Serve(listener, nfshelper.NewCachingHandler(h, 1024))
	client, err := rpc.DialTCP("tcp", listener.Addr().String(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	mounter := nfsc.Mount{Client: client}
	target, err := mounter.Mount(export, rpc.AuthNull)
	if err != nil {
		t.Fatalf("mount %s: %v", export, err)
	}
	return target
}

func TestCaptureOverTheNetworkStaysInItsFolder(t *testing.T) {
	h, images := newTestHandler(t)
	staging := filepath.Join(images, DiskImageStaging, "abc123")
	outside := filepath.Join(images, "gold", "secret")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := mountOverTCP(t, h, "/disk-images/.staging/abc123")

	if _, err := target.Mkdir("win11", 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	file, err := target.OpenFile("win11/sda1.img", 0o644)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := file.Write([]byte("partition")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := target.Rename("win11/sda1.img", "win11/sda2.img"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(staging, "win11", "sda2.img")); err != nil || string(data) != "partition" {
		t.Fatalf("captured file = %q, %v", data, err)
	}

	if err := target.Symlink("../../gold", "escape"); err == nil {
		t.Error("a capture must not be able to create links")
	}
	if err := os.Symlink(filepath.Join(images, "gold"), filepath.Join(staging, "planted")); err != nil {
		t.Fatal(err)
	}
	if reader, err := target.Open("planted/secret"); err == nil {
		if data, _ := io.ReadAll(reader); len(data) > 0 {
			t.Errorf("read %q through a link that leaves the folder", data)
		}
	}
	if err := target.Rename("win11/sda2.img", "planted/stolen"); err == nil {
		t.Error("rename must not leave the folder through a link")
	}
	if err := target.Remove("planted/secret"); err == nil {
		t.Error("remove must not leave the folder through a link")
	}
}

func TestStagingOperationsRefusePathsOutside(t *testing.T) {
	h, images := newTestHandler(t)
	_, fs := mount(t, h, "/disk-images/.staging/abc123")
	staging := filepath.Join(images, DiskImageStaging, "abc123")
	outside := filepath.Join(images, "gold", "secret")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(staging, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(images, "gold"), filepath.Join(staging, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staging, "mine"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	change := h.Change(fs)
	attempts := map[string]func() error{
		"open":               func() error { _, err := fs.Open("link"); return err },
		"open through dir":   func() error { _, err := fs.Open("dir/secret"); return err },
		"create through dir": func() error { _, err := fs.Create("dir/new"); return err },
		"stat":               func() error { _, err := fs.Stat("link"); return err },
		"list":               func() error { _, err := fs.ReadDir("dir"); return err },
		"rename out":         func() error { return fs.Rename("mine", "dir/mine") },
		"rename in":          func() error { return fs.Rename("dir/secret", "stolen") },
		"mkdir":              func() error { return fs.MkdirAll("dir/new", 0o755) },
		"remove":             func() error { return fs.Remove("dir/secret") },
		"symlink":            func() error { return fs.Symlink("/etc", "etc") },
		"chmod":              func() error { return change.Chmod("link", 0o777) },
		"chown":              func() error { return change.Chown("link", os.Getuid(), os.Getgid()) },
		"chtimes":            func() error { return change.Chtimes("link", time.Now(), time.Now()) },
		"rename dot dot":     func() error { return fs.Rename("../../gold/secret", "stolen") },
	}
	for name, attempt := range attempts {
		if err := attempt(); err == nil {
			t.Errorf("%s was allowed", name)
		}
	}
	info, err := os.Stat(outside)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the file outside changed: %v, %v", info, err)
	}
	if data, _ := os.ReadFile(outside); string(data) != "secret" {
		t.Fatalf("the file outside now holds %q", data)
	}
}

func TestStagingFolderIsHiddenFromDeployExport(t *testing.T) {
	h, _ := newTestHandler(t)
	_, fs := mount(t, h, "/disk-images")
	infos, err := fs.ReadDir("/")
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 || infos[0].Name() != "gold" {
		t.Fatalf("listing = %v, want only gold", infos)
	}
	for _, name := range []string{".staging", "/.staging", ".staging/abc123", "gold/../.staging", "./.staging"} {
		if _, err := fs.Stat(name); !os.IsNotExist(err) {
			t.Errorf("stat %s = %v, want not found", name, err)
		}
		if _, err := fs.Lstat(name); !os.IsNotExist(err) {
			t.Errorf("lstat %s = %v, want not found", name, err)
		}
		if _, err := fs.ReadDir(name); !os.IsNotExist(err) {
			t.Errorf("list %s = %v, want not found", name, err)
		}
	}
}

func TestBootExportDoesNotFollowLinksOutside(t *testing.T) {
	isos := t.TempDir()
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(isos, "evil", "iso"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(isos, "evil", "iso", "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(secret), filepath.Join(isos, "evil", "iso", "dir")); err != nil {
		t.Fatal(err)
	}
	h := newHandler(isos, "")
	_, fs := mount(t, h, "/")
	for _, name := range []string{"evil/iso/link", "evil/iso/dir/secret"} {
		if file, err := fs.Open(name); err == nil {
			data, _ := io.ReadAll(file)
			t.Errorf("read %q from %s", data, name)
		}
	}
	if status, fs := mount(t, h, "/evil/iso/dir"); status == gonfs.MountStatusOk {
		if _, err := fs.Open("secret"); err == nil {
			t.Error("a mount through a link leaves the boot folder")
		}
	}
}
