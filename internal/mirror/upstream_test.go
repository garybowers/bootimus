package mirror

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"bootimus/internal/models"
	"bootimus/internal/storage"
	"bootimus/internal/storage/storagetest"

	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"
)

type upstream struct {
	*httptest.Server
	mu     sync.Mutex
	files  map[string][]byte
	hits   map[string]int
	before func(path string)
}

func newUpstream(t *testing.T) *upstream {
	t.Helper()
	u := &upstream{files: map[string][]byte{}, hits: map[string]int{}}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		u.mu.Lock()
		before := u.before
		u.mu.Unlock()
		if before != nil {
			before(path)
		}
		u.mu.Lock()
		data, ok := u.files[path]
		if r.Method == http.MethodGet {
			u.hits[path]++
		}
		u.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.Write(data)
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *upstream) set(path string, data []byte) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.files[path] = data
}

func (u *upstream) remove(path string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.files, path)
}

func (u *upstream) hook(before func(path string)) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.before = before
}

func (u *upstream) count(path string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.hits[path]
}

func sum256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func sum512(data []byte) string {
	sum := sha512.Sum512(data)
	return hex.EncodeToString(sum[:])
}

func gzipped(data []byte) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	gz.Write(data)
	gz.Close()
	return buf.Bytes()
}

func newKey(t *testing.T, name string) *openpgp.Entity {
	t.Helper()
	e, err := openpgp.NewEntity(name, "", name+"@example.org", &packet.Config{Time: func() time.Time { return time.Now().Add(-time.Hour) }})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func armoured(t *testing.T, keys ...*openpgp.Entity) string {
	t.Helper()
	var buf bytes.Buffer
	w, err := armor.Encode(&buf, openpgp.PublicKeyType, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if err := k.Serialize(w); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()
	return buf.String()
}

func detached(t *testing.T, key *openpgp.Entity, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := openpgp.DetachSign(&buf, []*openpgp.Entity{key}, bytes.NewReader(data), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func clearsigned(t *testing.T, key *openpgp.Entity, text string) []byte {
	t.Helper()
	signer, ok := key.SigningKey(time.Now(), nil)
	if !ok {
		t.Fatal("key cannot sign")
	}
	var buf bytes.Buffer
	w, err := clearsign.Encode(&buf, signer.PrivateKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte(text))
	w.Close()
	return buf.Bytes()
}

type fakePackage struct {
	name, version, arch string
	data                []byte
	signature           []byte
}

func pacmanArchive(files map[string][]byte) []byte {
	var buf bytes.Buffer
	archive := tar.NewWriter(&buf)
	for name, data := range files {
		archive.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(data)), Typeflag: tar.TypeReg})
		archive.Write(data)
	}
	archive.Close()
	return gzipped(buf.Bytes())
}

func (u *upstream) pacmanRepo(repo, arch string, packages ...fakePackage) {
	entries := map[string][]byte{}
	for _, p := range packages {
		file := fmt.Sprintf("%s-%s-%s.pkg.tar.zst", p.name, p.version, p.arch)
		desc := fmt.Sprintf("%%FILENAME%%\n%s\n\n%%NAME%%\n%s\n\n%%VERSION%%\n%s\n\n%%CSIZE%%\n%d\n\n%%SHA256SUM%%\n%s\n\n%%ARCH%%\n%s\n\n", file, p.name, p.version, len(p.data), sum256(p.data), p.arch)
		if p.signature != nil {
			desc += "%PGPSIG%\n" + base64.StdEncoding.EncodeToString(p.signature) + "\n\n"
		}
		entries[p.name+"-"+p.version+"/desc"] = []byte(desc)
		u.set(repo+"/os/"+arch+"/"+file, p.data)
	}
	u.set(repo+"/os/"+arch+"/"+repo+".db", pacmanArchive(entries))
}

type fakeAPT struct {
	suite, extra string
	packages     map[string][]fakePackage
	key          *openpgp.Entity
	byHash       bool
}

func (u *upstream) aptSuite(t *testing.T, a fakeAPT) {
	t.Helper()
	dir := "dists/" + a.suite + "/"
	var sums strings.Builder
	for component, packages := range a.packages {
		var index strings.Builder
		for _, p := range packages {
			file := fmt.Sprintf("pool/%s/%s_%s_%s.deb", component, p.name, p.version, p.arch)
			fmt.Fprintf(&index, "Package: %s\nVersion: %s\nArchitecture: %s\nFilename: %s\nSize: %d\nSHA256: %s\nDescription: test\n more text\n\n", p.name, p.version, p.arch, file, len(p.data), sum256(p.data))
			u.set(file, p.data)
		}
		plain := []byte(index.String())
		name := component + "/binary-amd64/Packages"
		packed := gzipped(plain)
		fmt.Fprintf(&sums, " %s %d %s\n %s %d %s.gz\n", sum256(plain), len(plain), name, sum256(packed), len(packed), name)
		if a.byHash {
			u.set(dir+component+"/binary-amd64/by-hash/SHA256/"+sum256(packed), packed)
		} else {
			u.set(dir+name+".gz", packed)
		}
	}
	release := "Origin: Test\nComponents: main extra\nArchitectures: amd64 arm64\n" + a.extra
	if a.byHash {
		release += "Acquire-By-Hash: yes\n"
	}
	release += "SHA256:\n" + sums.String()
	u.set(dir+"InRelease", clearsigned(t, a.key, release))
}

func (u *upstream) rpmRepo(dir string, packages ...fakePackage) {
	var list strings.Builder
	list.WriteString(`<?xml version="1.0" encoding="UTF-8"?><metadata xmlns="http://linux.duke.edu/metadata/common">`)
	for _, p := range packages {
		file := fmt.Sprintf("Packages/%s-%s-1.%s.rpm", p.name, p.version, p.arch)
		fmt.Fprintf(&list, `<package type="rpm"><name>%s</name><arch>%s</arch><version epoch="0" ver="%s" rel="1"/><checksum type="sha512" pkgid="YES">%s</checksum><size package="%d"/><location href="%s"/></package>`, p.name, p.arch, p.version, sum512(p.data), len(p.data), file)
		u.set(dir+"/"+file, p.data)
	}
	list.WriteString(`</metadata>`)
	primary := gzipped([]byte(list.String()))
	other := []byte("filelists")
	u.set(dir+"/repodata/primary.xml.gz", primary)
	u.set(dir+"/repodata/filelists.xml.gz", other)
	u.set(dir+"/repodata/repomd.xml", []byte(fmt.Sprintf(`<repomd xmlns="http://linux.duke.edu/metadata/repo"><data type="primary"><checksum type="sha256">%s</checksum><location href="repodata/primary.xml.gz"/><size>%d</size></data><data type="filelists"><checksum type="sha256">%s</checksum><location href="repodata/filelists.xml.gz"/></data></repomd>`, sum256(primary), len(primary), sum256(other))))
}

type env struct {
	t     *testing.T
	m     *Manager
	store storage.Storage
}

func newEnv(t *testing.T) *env {
	t.Helper()
	store := storagetest.New(t)
	m := NewManager(store, t.TempDir())
	m.retryWait = time.Millisecond
	m.moveGrace = 0
	t.Cleanup(m.Stop)
	return &env{t: t, m: m, store: store}
}

func (e *env) add(mirror *models.PackageMirror) *models.PackageMirror {
	e.t.Helper()
	mirror.Enabled = true
	if err := e.m.Create(mirror, true); err != nil {
		e.t.Fatalf("create mirror: %v", err)
	}
	return mirror
}

func (e *env) pacman(u *upstream) *models.PackageMirror {
	e.t.Helper()
	return e.add(&models.PackageMirror{Name: "arch", KeepSnapshots: 2, PackageMirrorConfig: models.PackageMirrorConfig{
		Format: FormatPacman, Upstreams: models.StringSlice{u.URL}, Repositories: models.StringSlice{"core"}, Architectures: models.StringSlice{"x86_64"},
	}})
}

func (e *env) sync(name string) *SyncResult {
	e.t.Helper()
	result, err := e.m.Sync(e.t.Context(), name, nil)
	if err != nil {
		e.t.Fatalf("sync %s: %v", name, err)
	}
	return result
}

func (e *env) get(path string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, URLPrefix+path, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	e.m.ServeHTTP(rec, req)
	return rec
}

func (e *env) want(path string, status int, body string) {
	e.t.Helper()
	rec := e.get(path)
	if rec.Code != status || (body != "" && rec.Body.String() != body) {
		e.t.Errorf("GET %s = %d %q, want %d %q", path, rec.Code, rec.Body.String(), status, body)
	}
}
