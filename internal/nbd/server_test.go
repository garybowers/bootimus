package nbd

import (
	"bytes"
	"encoding/binary"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func startServer(t *testing.T) (string, []byte) {
	t.Helper()
	parent := t.TempDir()
	dir := filepath.Join(parent, "isos")
	if err := os.MkdirAll(filepath.Join(dir, "group"), 0o755); err != nil {
		t.Fatal(err)
	}
	content := make([]byte, 3<<20)
	for i := range content {
		content[i] = byte(rand.Uint32())
	}
	for _, name := range []string{"test.iso", "group/my image.iso"} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(parent, "secret"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go NewServer(dir, 0, "").serve(listener)
	return listener.Addr().String(), content
}

func greet(t *testing.T, addr string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	greeting := make([]byte, 18)
	if _, err := io.ReadFull(conn, greeting); err != nil {
		t.Fatalf("greeting: %v", err)
	}
	if string(greeting[:16]) != "NBDMAGICIHAVEOPT" {
		t.Fatalf("greeting = %q", greeting)
	}
	if err := send(conn, uint32(3)); err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestExportNameAndRead(t *testing.T) {
	addr, content := startServer(t)
	for _, name := range []string{"test.iso", "group/my image.iso", "group/my%20image.iso"} {
		conn := greet(t, addr)
		if err := send(conn, optionMagic, optionExportName, uint32(len(name)), []byte(name)); err != nil {
			t.Fatal(err)
		}
		var export struct {
			Size  uint64
			Flags uint16
		}
		if err := binary.Read(conn, binary.BigEndian, &export); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if export.Size != uint64(len(content)) || export.Flags != exportReadOnly {
			t.Fatalf("%s: export = %+v", name, export)
		}
		if err := send(conn, requestMagic, uint16(0), commandRead, uint64(7), uint64(1000), uint32(70000)); err != nil {
			t.Fatal(err)
		}
		answer := make([]byte, 16+70000)
		if _, err := io.ReadFull(conn, answer); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(answer[16:], content[1000:71000]) {
			t.Fatalf("%s: wrong data", name)
		}
		if err := send(conn, requestMagic, uint16(0), commandRead, uint64(8), uint64(len(content)), uint32(0xffffffff)); err != nil {
			t.Fatal(err)
		}
		refusal := make([]byte, 16)
		if _, err := io.ReadFull(conn, refusal); err != nil {
			t.Fatal(err)
		}
		if binary.BigEndian.Uint32(refusal[4:]) != errorInvalid {
			t.Fatalf("a read past the end answered %x", refusal)
		}
	}
}

func TestUnknownAndOutsideNamesAreRefused(t *testing.T) {
	addr, _ := startServer(t)
	for _, name := range []string{"../secret", "%2e%2e/secret", "/etc/passwd", "group", "missing.iso", ""} {
		conn := greet(t, addr)
		if err := send(conn, optionMagic, optionExportName, uint32(len(name)), []byte(name)); err != nil {
			t.Fatal(err)
		}
		if got, _ := io.ReadAll(conn); len(got) != 0 {
			t.Errorf("%q was served: %x", name, got)
		}
	}
	conn := greet(t, addr)
	if err := send(conn, optionMagic, optionExportName, uint32(0xffffffff)); err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(conn); len(got) != 0 {
		t.Errorf("a huge name was answered: %x", got)
	}
}

func TestStandardClients(t *testing.T) {
	addr, content := startServer(t)
	address := "nbd://" + addr + "/test.iso"
	if path, err := exec.LookPath("nbdinfo"); err == nil {
		out, err := exec.Command(path, "--size", address).CombinedOutput()
		if err != nil || string(bytes.TrimSpace(out)) != "3145728" {
			t.Errorf("nbdinfo = %q, %v", out, err)
		}
	}
	path, err := exec.LookPath("qemu-img")
	if err != nil {
		t.Skip("qemu-img is not installed")
	}
	copied := filepath.Join(t.TempDir(), "copy")
	if out, err := exec.Command(path, "convert", "-f", "raw", "-O", "raw", address, copied).CombinedOutput(); err != nil {
		t.Fatalf("qemu-img: %v: %s", err, out)
	}
	if got, err := os.ReadFile(copied); err != nil || !bytes.Equal(got, content) {
		t.Fatalf("qemu-img read different data: %v", err)
	}
}
