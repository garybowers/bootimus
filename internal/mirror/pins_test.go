package mirror

import (
	"archive/tar"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"bootimus/internal/models"
)

type builtPackage struct {
	name, version, arch         string
	depends, provides, conflict []string
	files                       []string
}

func (p builtPackage) file() string {
	return p.name + "-" + p.version + "-" + p.arch + ".pkg.tar.zst"
}

var builtPackages sync.Map

func (p builtPackage) pacman() []byte {
	data, _ := builtPackages.LoadOrStore(fmt.Sprintf("%+v", p), p.archive())
	return data.([]byte)
}

func (p builtPackage) archive() []byte {
	var info strings.Builder
	fmt.Fprintf(&info, "pkgname = %s\npkgver = %s\narch = %s\nsize = 1\n", p.name, p.version, p.arch)
	for key, values := range map[string][]string{"depend": p.depends, "provides": p.provides, "conflict": p.conflict} {
		for _, value := range values {
			fmt.Fprintf(&info, "%s = %s\n", key, value)
		}
	}
	files := map[string][]byte{".PKGINFO": []byte(info.String()), "usr/share/" + p.name: []byte(p.version)}
	for _, name := range p.files {
		files[name] = []byte(p.version)
	}
	return pacmanArchive(files)
}

func (u *upstream) pacmanBuilt(repo string, packages ...builtPackage) {
	db, lists := map[string][]byte{}, map[string][]byte{}
	for _, p := range packages {
		data := p.pacman()
		info, files, err := readPacmanPackage(bytes.NewReader(data))
		if err != nil {
			panic(err)
		}
		id := p.name + "-" + p.version
		db[id+"/desc"] = pacmanDesc(p.file(), info, sum256(data), int64(len(data)), nil)
		lists[id+"/desc"] = db[id+"/desc"]
		lists[id+"/files"] = []byte("%FILES%\n" + strings.Join(files, "\n") + "\n")
		u.set(repo+"/os/x86_64/"+p.file(), data)
	}
	u.set(repo+"/os/x86_64/"+repo+".db", pacmanArchive(db))
	u.set(repo+"/os/x86_64/"+repo+".files", pacmanArchive(lists))
}

func (u *upstream) pacmanArchived(packages ...builtPackage) {
	pages := map[string]string{}
	for _, p := range packages {
		dir := "archive/" + p.name[:1] + "/" + p.name + "/"
		pages[dir] += fmt.Sprintf(`<a href="%s">x</a> <a href="%s.sig">x</a>`, strings.ReplaceAll(p.file(), ":", "%3A"), p.file())
		u.set(dir+p.file(), p.pacman())
	}
	for dir, page := range pages {
		u.set(dir, []byte(page))
	}
}

func (e *env) listed(path string) map[string]string {
	e.t.Helper()
	rec := e.get(path)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("GET %s = %d", path, rec.Code)
	}
	stream, err := decompress(rec.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	found := map[string]string{}
	archive := tar.NewReader(stream)
	for {
		header, err := archive.Next()
		if err == io.EOF {
			return found
		}
		if err != nil {
			e.t.Fatal(err)
		}
		if header.Typeflag == tar.TypeReg {
			data, _ := io.ReadAll(archive)
			found[header.Name] = string(data)
		}
	}
}

func (e *env) pin(req PinRequest) *PinReport {
	e.t.Helper()
	report, err := e.m.Pin(e.t.Context(), "arch", req)
	if err != nil {
		e.t.Fatalf("pin %+v: %v", req.Packages, err)
	}
	return report
}

func (e *env) offers(channel string, want ...string) {
	e.t.Helper()
	var got []string
	for path := range e.listed("arch/" + channel + "/" + coreDir + "core.db") {
		got = append(got, strings.TrimSuffix(path, "/desc"))
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		e.t.Errorf("%s offers %v, want %v", channel, got, want)
	}
}

func archEnv(t *testing.T, packages ...builtPackage) (*env, *upstream) {
	e, u := newEnv(t), newUpstream(t)
	e.pacman(u)
	mirror, _ := e.m.Get("arch")
	mirror.Archive = u.URL + "/archive/{initial}/{name}"
	if err := e.m.Update(mirror); err != nil {
		t.Fatal(err)
	}
	u.pacmanBuilt("core", packages...)
	e.sync("arch")
	if _, err := e.m.Promote("arch", "stable", "latest"); err != nil {
		t.Fatal(err)
	}
	return e, u
}

func TestHoldKeepsAnArchivedVersionThroughLaterSnapshots(t *testing.T) {
	bad := builtPackage{name: "wifi", version: "2-1", arch: "any"}
	good := builtPackage{name: "wifi", version: "1-1", arch: "any", files: []string{"usr/lib/wifi.bin"}}
	e, u := archEnv(t, bad, builtPackage{name: "bash", version: "5-1", arch: "x86_64"})
	u.pacmanArchived(good, bad)

	versions, err := e.m.PackageVersions(t.Context(), "arch", "wifi")
	if err != nil || len(versions.Versions) != 2 || versions.Versions[0].Version != "2-1" || versions.Versions[1].Version != "1-1" || !versions.Versions[1].Archive || versions.Channels["stable"] != "2-1" {
		t.Fatalf("versions = %+v, %v", versions, err)
	}
	hold := PinRequest{Channels: []string{"stable", "testing"}, Packages: []PackageRef{{"wifi", "1-1"}}, Note: "breaks wifi", By: "gary"}
	check := hold
	check.Check = true
	if report := e.pin(check); len(report.Changes) != 2 || report.Changes[0].From != "2-1" || report.Changes[0].To != "1-1" {
		t.Errorf("check = %+v", report)
	}
	e.offers("stable", "bash-5-1", "wifi-2-1")
	e.pin(hold)
	e.offers("stable", "bash-5-1", "wifi-1-1")
	e.want("arch/stable/"+coreDir+good.file(), http.StatusOK, string(good.pacman()))
	e.want("arch/stable/"+coreDir+bad.file(), http.StatusNotFound, "")
	if files := e.listed("arch/stable/" + coreDir + "core.files"); !strings.Contains(files["wifi-1-1/files"], "usr/lib/wifi.bin") || files["wifi-2-1/files"] != "" {
		t.Errorf("file lists = %v", files)
	}

	u.pacmanBuilt("core", builtPackage{name: "wifi", version: "3-1", arch: "any"}, builtPackage{name: "bash", version: "6-1", arch: "x86_64"})
	e.sync("arch")
	if _, err := e.m.Prune("arch"); err != nil {
		t.Fatal(err)
	}
	e.offers("testing", "bash-6-1", "wifi-1-1")
	e.offers("stable", "bash-5-1", "wifi-1-1")
	if _, err := e.m.Promote("arch", "stable", "latest"); err != nil {
		t.Fatal(err)
	}
	e.offers("stable", "bash-6-1", "wifi-1-1")
	e.want("arch/stable/"+coreDir+good.file(), http.StatusOK, string(good.pacman()))
	pins, _ := e.m.Pins("arch")
	if len(pins) != 2 || pins[0].Newest != "3-1" || pins[0].Note != "breaks wifi" || pins[0].CreatedBy != "gary" {
		t.Errorf("pins = %+v", pins[0])
	}
	changes, err := e.m.Compare("arch", "stable", "latest")
	if err != nil || len(changes.Changed) != 1 || changes.Changed[0].Name != "wifi" {
		t.Errorf("compare = %+v, %v", changes, err)
	}

	if err := e.m.Unpin(t.Context(), "arch", "stable", []string{"wifi"}, false); err != nil {
		t.Fatal(err)
	}
	e.offers("stable", "bash-6-1", "wifi-3-1")
	e.offers("testing", "bash-6-1", "wifi-1-1")
	if err := e.m.DeleteChannel("arch", "testing"); err != nil {
		t.Fatal(err)
	}
	if pins, _ := e.m.Pins("arch"); len(pins) != 0 {
		t.Errorf("a deleted channel left %d held packages", len(pins))
	}
}

func TestHoldKeepsTheCurrentVersionByDefault(t *testing.T) {
	e, u := archEnv(t, builtPackage{name: "bash", version: "5-1", arch: "x86_64"})
	e.pin(PinRequest{Channels: []string{"testing"}, Packages: []PackageRef{{Name: "bash"}}})
	u.pacmanBuilt("core", builtPackage{name: "bash", version: "6-1", arch: "x86_64"})
	e.sync("arch")
	e.offers("testing", "bash-5-1")
	u.pacmanBuilt("core", builtPackage{name: "zsh", version: "1-1", arch: "x86_64"})
	e.sync("arch")
	e.offers("testing", "zsh-1-1")
}

func TestApproveReleasesSinglePackagesWithWhatTheyNeed(t *testing.T) {
	old := []builtPackage{
		{name: "bash", version: "5-1", arch: "x86_64"},
		{name: "curl", version: "1-1", arch: "x86_64", depends: []string{"libssl.so=3-64"}},
		{name: "openssl", version: "3-1", arch: "x86_64", provides: []string{"libssl.so=3-64"}},
		{name: "wget", version: "1-1", arch: "x86_64", depends: []string{"libssl.so=3-64"}},
	}
	e, u := archEnv(t, old...)
	u.pacmanBuilt("core",
		builtPackage{name: "bash", version: "6-1", arch: "x86_64"},
		builtPackage{name: "curl", version: "2-1", arch: "x86_64", depends: []string{"libssl.so=4-64"}},
		builtPackage{name: "openssl", version: "4-1", arch: "x86_64", provides: []string{"libssl.so=4-64"}},
		builtPackage{name: "wget", version: "1-2", arch: "x86_64", depends: []string{"libssl.so=4-64"}},
	)
	e.sync("arch")

	approve := PinRequest{Kind: PinApprove, Channels: []string{"stable"}, Packages: []PackageRef{{Name: "curl"}}}
	report, err := e.m.Pin(t.Context(), "arch", approve)
	var blocked *BlockedError
	if !errors.As(err, &blocked) || len(report.Problems) != 1 || report.Problems[0].Kind != ProblemMissing || report.Problems[0].Suggest == nil || *report.Problems[0].Suggest != (PackageRef{"openssl", "4-1"}) {
		t.Fatalf("approve curl alone = %+v, %v", report, err)
	}
	e.offers("stable", "bash-5-1", "curl-1-1", "openssl-3-1", "wget-1-1")
	approve.Complete = true
	if report := e.pin(approve); len(report.Packages) != 3 || len(report.Problems) != 0 {
		t.Fatalf("complete approval = %+v", report)
	}
	e.offers("stable", "bash-5-1", "curl-2-1", "openssl-4-1", "wget-1-2")

	if _, err := e.m.Promote("arch", "stable", "latest"); err != nil {
		t.Fatal(err)
	}
	e.offers("stable", "bash-6-1", "curl-2-1", "openssl-4-1", "wget-1-2")
	pins, _ := e.m.Pins("arch")
	if len(pins) != 3 || !pins[0].Superseded {
		t.Errorf("after the promotion: %+v", pins)
	}
	if _, err := e.m.Rollback("arch", "stable"); err != nil {
		t.Fatal(err)
	}
	e.offers("stable", "bash-5-1", "curl-2-1", "openssl-4-1", "wget-1-2")
	for range 2 {
		if _, err := e.m.Promote("arch", "stable", "latest"); err != nil {
			t.Fatal(err)
		}
		u.pacmanBuilt("core", builtPackage{name: "curl", version: "9-1", arch: "x86_64"})
		e.sync("arch")
	}
	if pins, _ := e.m.Pins("arch"); len(pins) != 0 {
		t.Errorf("approvals that are no longer needed were kept: %+v", pins)
	}
}

func TestAHoldThatWouldBreakPackagesStopsTheChannel(t *testing.T) {
	icu := func(n string) builtPackage {
		return builtPackage{name: "icu", version: n + "-1", arch: "x86_64", provides: []string{"libicu.so=" + n + "-64"}}
	}
	user := func(n string) builtPackage {
		return builtPackage{name: "libxml2", version: "1-" + n, arch: "x86_64", depends: []string{"libicu.so=" + n + "-64"}}
	}
	e, u := archEnv(t, icu("77"), user("77"))
	e.pin(PinRequest{Channels: []string{"testing"}, Packages: []PackageRef{{Name: "icu"}}})
	u.pacmanBuilt("core", icu("78"), user("78"))
	result := e.sync("arch")
	if len(result.Notices) != 1 || !strings.Contains(result.Notices[0], "libxml2") {
		t.Errorf("notices = %q", result.Notices)
	}
	e.offers("testing", "icu-77-1", "libxml2-1-77")
	channel, _ := e.m.channel("arch", "testing")
	if channel.Blocked == "" {
		t.Error("the channel does not say why it stayed")
	}
	if _, err := e.m.Promote("arch", "testing", "latest"); err == nil {
		t.Fatal("a promotion that breaks libxml2 went through")
	}
	if _, err := e.m.PromoteWith(t.Context(), "arch", "testing", "latest", true); err != nil {
		t.Fatal(err)
	}
	e.offers("testing", "icu-77-1", "libxml2-1-78")
	if channel, _ := e.m.channel("arch", "testing"); channel.Blocked != "" {
		t.Error("the channel still says it is blocked")
	}
	u.pacmanBuilt("core", icu("78"), user("78"), builtPackage{name: "bash", version: "5-1", arch: "x86_64"})
	if result := e.sync("arch"); len(result.Notices) != 0 {
		t.Errorf("a problem that was accepted came back: %q", result.Notices)
	}
	e.offers("testing", "bash-5-1", "icu-77-1", "libxml2-1-78")
}

func TestArchivedPackagesMustBeSigned(t *testing.T) {
	key, stranger := newKey(t, "trusted"), newKey(t, "stranger")
	e, u := newEnv(t), newUpstream(t)
	e.add(&models.PackageMirror{Name: "arch", PackageMirrorConfig: models.PackageMirrorConfig{
		Format: FormatPacman, Upstreams: models.StringSlice{u.URL}, Repositories: models.StringSlice{"core"}, Architectures: models.StringSlice{"x86_64"},
		VerifySignatures: true, Keyring: armoured(t, key), Archive: u.URL + "/archive/{initial}/{name}",
	}})
	current := builtPackage{name: "wifi", version: "2-1", arch: "any"}
	u.pacmanBuilt("core", current)
	u.set(coreDir+current.file()+".sig", detached(t, key, current.pacman()))
	e.sync("arch")
	old := builtPackage{name: "wifi", version: "1-1", arch: "any"}
	u.pacmanArchived(old)
	hold := PinRequest{Channels: []string{"testing"}, Packages: []PackageRef{{"wifi", "1-1"}}}
	for name, signature := range map[string][]byte{"missing": nil, "from a stranger": detached(t, stranger, old.pacman())} {
		if signature != nil {
			u.set("archive/w/wifi/"+old.file()+".sig", signature)
		}
		var bad *SignatureError
		if _, err := e.m.Pin(t.Context(), "arch", hold); !errors.As(err, &bad) {
			t.Errorf("signature %s: %v", name, err)
		}
	}
	good := detached(t, key, old.pacman())
	u.set("archive/w/wifi/"+old.file()+".sig", good)
	e.pin(hold)
	e.want("arch/testing/"+coreDir+old.file()+".sig", http.StatusOK, string(good))
	if desc := e.listed("arch/testing/" + coreDir + "core.db")["wifi-1-1/desc"]; !strings.Contains(desc, base64.StdEncoding.EncodeToString(good)) {
		t.Errorf("entry = %q", desc)
	}
}

func TestPinRequestsAreChecked(t *testing.T) {
	e, _ := archEnv(t, builtPackage{name: "bash", version: "5-1", arch: "x86_64"})
	bash := []PackageRef{{Name: "bash"}}
	for name, req := range map[string]PinRequest{
		"no channel":      {Packages: bash},
		"no package":      {Channels: []string{"stable"}},
		"unknown kind":    {Channels: []string{"stable"}, Packages: bash, Kind: "x"},
		"unknown channel": {Channels: []string{"nope"}, Packages: bash},
		"unknown package": {Channels: []string{"stable"}, Packages: []PackageRef{{Name: "../../etc"}}},
		"unknown version": {Channels: []string{"stable"}, Packages: []PackageRef{{"bash", "1-1"}}},
		"long note":       {Channels: []string{"stable"}, Packages: bash, Note: strings.Repeat("x", maxNote+1)},
	} {
		if _, err := e.m.Pin(t.Context(), "arch", req); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	unlock, err := e.m.lock("arch")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := e.m.Pin(t.Context(), "arch", PinRequest{Channels: []string{"stable"}, Packages: bash}); !errors.Is(err, ErrBusy) {
		t.Errorf("while syncing: %v", err)
	}
}

func TestNewMirrorsReleaseUpdatesAutomatically(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	u.pacmanRepo("core", "x86_64", bashPackage("1"))
	for name, manual := range map[string]bool{"automatic": false, "manual": true} {
		mirror := &models.PackageMirror{Name: name, Enabled: true, PackageMirrorConfig: models.PackageMirrorConfig{
			Format: FormatPacman, Upstreams: models.StringSlice{u.URL}, Repositories: models.StringSlice{"core"}, Architectures: models.StringSlice{"x86_64"},
		}}
		if err := e.m.Create(mirror, manual); err != nil {
			t.Fatal(err)
		}
		e.sync(name)
		status := http.StatusOK
		if manual {
			status = http.StatusNotFound
		}
		e.want(name+"/stable/"+coreDir+"core.db", status, "")
	}
}

func TestAPTHoldsGoIntoTheMachineSetup(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	key := newKey(t, "debian")
	e.add(&models.PackageMirror{Name: "debian", PackageMirrorConfig: models.PackageMirrorConfig{
		Format: FormatAPT, Upstreams: models.StringSlice{u.URL}, Repositories: models.StringSlice{"trixie"}, Components: models.StringSlice{"main"}, Architectures: models.StringSlice{"amd64"},
	}})
	u.aptSuite(t, fakeAPT{suite: "trixie", key: key, packages: map[string][]fakePackage{"main": {{name: "curl", version: "8.1-2", arch: "amd64", data: []byte("curl")}}}})
	e.sync("debian")
	if _, err := e.m.Pin(t.Context(), "debian", PinRequest{Channels: []string{"testing"}, Packages: []PackageRef{{Name: "curl"}}, Note: "wait for\nQA"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.Pin(t.Context(), "debian", PinRequest{Kind: PinApprove, Channels: []string{"testing"}, Packages: []PackageRef{{Name: "curl"}}}); err == nil {
		t.Error("a single apt package was approved")
	}
	mirror, _ := e.m.Get("debian")
	pins, _ := e.m.Pins("debian")
	files := ClientConfig(mirror, "testing", "http://b", pins...)
	want := "Explanation: wait for QA\nPackage: curl\nPin: version 8.1-2\nPin-Priority: 1001\n\nPackage: curl\nPin: release *\nPin-Priority: -1\n"
	if len(files) != 2 || files[1].Content != want {
		t.Errorf("machine setup = %+v", files)
	}
	if files := ClientConfig(mirror, "stable", "http://b", pins...); len(files) != 1 {
		t.Error("the hold reached another channel")
	}
	e.want("debian/testing/dists/trixie/InRelease", http.StatusOK, "")
	if err := e.m.Unpin(t.Context(), "debian", "testing", []string{"curl"}, false); err != nil {
		t.Fatal(err)
	}
}

func rpmData(files ...string) []byte {
	header := func(tags [][2]uint32, body []byte, extra []uint32) []byte {
		out := []byte{0x8e, 0xad, 0xe8, 1, 0, 0, 0, 0}
		out = binary.BigEndian.AppendUint32(out, uint32(len(tags)))
		out = binary.BigEndian.AppendUint32(out, uint32(len(body)))
		for i, tag := range tags {
			out = binary.BigEndian.AppendUint32(out, tag[0])
			out = binary.BigEndian.AppendUint32(out, tag[1])
			out = binary.BigEndian.AppendUint32(out, extra[i*2])
			out = binary.BigEndian.AppendUint32(out, extra[i*2+1])
		}
		return append(out, body...)
	}
	n := uint32(len(files))
	var body []byte
	for range files {
		body = binary.BigEndian.AppendUint32(body, 0)
	}
	names := uint32(len(body))
	body = append(body, strings.Join(files, "\x00")+"\x00"...)
	dirs := uint32(len(body))
	body = append(body, "/usr/bin/\x00"...)
	out := append(make([]byte, 96), header(nil, nil, nil)...)
	return append(out, header([][2]uint32{{rpmTagDirIndexes, 4}, {rpmTagBaseNames, 8}, {rpmTagDirNames, 8}}, body, []uint32{0, n, names, n, dirs, 1})...)
}

type rpmBuilt struct {
	name, version, arch string
	requires, provides  string
}

func (u *upstream) rpmBuilt(dir string, packages ...rpmBuilt) {
	section := func(name, items string) string {
		var out strings.Builder
		for _, item := range strings.Fields(items) {
			r := parseRelation(item)
			if r.Op == "" {
				fmt.Fprintf(&out, `<rpm:entry name="%s"/>`, r.Name)
				continue
			}
			_, version, release := splitVersion(r.Version)
			fmt.Fprintf(&out, `<rpm:entry name="%s" flags="EQ" epoch="0" ver="%s" rel="%s"/>`, r.Name, version, release)
		}
		return "<rpm:" + name + ">" + out.String() + "</rpm:" + name + ">"
	}
	lists := map[string]string{}
	for _, p := range packages {
		data := append(rpmData(p.name), p.version+p.arch...)
		file := fmt.Sprintf("Packages/%s-%s-1.%s.rpm", p.name, p.version, p.arch)
		u.set(dir+"/"+file, data)
		lists["primary"] += fmt.Sprintf("<package type=\"rpm\"><name>%s</name><arch>%s</arch><version epoch=\"0\" ver=\"%s\" rel=\"1\"/><checksum type=\"sha256\" pkgid=\"YES\">%s</checksum><size package=\"%d\" installed=\"1\"/><location href=\"%s\"/><format>%s%s</format></package>\n",
			p.name, p.arch, p.version, sum256(data), len(data), file, section("provides", p.name+"="+p.version+"-1 "+p.provides), section("requires", p.requires))
		stub := fmt.Sprintf("<package pkgid=\"%s\" name=\"%s\" arch=\"%s\"><version epoch=\"0\" ver=\"%s\" rel=\"1\"/>", sum256(data), p.name, p.arch, p.version)
		lists["filelists"] += stub + "<file>/usr/bin/" + p.name + "</file></package>\n"
		lists["other"] += stub + "</package>\n"
	}
	index := `<?xml version="1.0" encoding="UTF-8"?><repomd xmlns="http://linux.duke.edu/metadata/repo"><revision>1</revision>`
	for _, kind := range []string{"primary", "filelists", "other", "primary_db"} {
		packed := gzipped([]byte(fmt.Sprintf(`<?xml version="1.0"?><metadata xmlns:rpm="http://linux.duke.edu/metadata/rpm" packages="%d">`, len(packages)) + "\n" + lists[kind] + "</metadata>"))
		u.set(dir+"/repodata/"+kind+".gz", packed)
		index += fmt.Sprintf(`<data type="%s"><checksum type="sha256">%s</checksum><location href="repodata/%s.gz"/><size>%d</size></data>`, kind, sum256(packed), kind, len(packed))
	}
	u.set(dir+"/repodata/repomd.xml", []byte(index+"</repomd>"))
}

func TestRPMHold(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	e.add(&models.PackageMirror{Name: "fedora", PackageMirrorConfig: models.PackageMirrorConfig{
		Format: FormatRPM, Upstreams: models.StringSlice{u.URL}, Repositories: models.StringSlice{"releases/{arch}", "updates/{arch}"}, Architectures: models.StringSlice{"x86_64"}, Archive: u.URL + "/archive/{arch}",
	}})
	u.rpmBuilt("releases/x86_64", rpmBuilt{"curl", "1", "x86_64", "libcurl=1-1", ""}, rpmBuilt{"libcurl", "1", "x86_64", "", ""}, rpmBuilt{"libcurl", "1", "i686", "", "libcurl-32"}, rpmBuilt{"app", "1", "i686", "libcurl-32", ""})
	u.rpmBuilt("updates/x86_64", rpmBuilt{"curl", "3", "x86_64", "libcurl=3-1", ""}, rpmBuilt{"libcurl", "3", "x86_64", "", ""}, rpmBuilt{"libcurl", "3", "i686", "", "libcurl-32"}, rpmBuilt{"vim", "9", "x86_64", "", ""}, rpmBuilt{"vim", "9", "i686", "", ""})
	u.rpmBuilt("archive/x86_64", rpmBuilt{"curl", "2", "x86_64", "libcurl=2-1", ""}, rpmBuilt{"libcurl", "2", "x86_64", "", ""}, rpmBuilt{"vim", "8", "x86_64", "", ""})
	e.sync("fedora")

	report, err := e.m.Pin(t.Context(), "fedora", PinRequest{Channels: []string{"testing"}, Packages: []PackageRef{{"curl", "2-1"}}})
	if err == nil || len(report.Problems) != 1 || report.Problems[0].Suggest == nil || *report.Problems[0].Suggest != (PackageRef{"libcurl", "2-1"}) {
		t.Fatalf("hold curl alone = %+v, %v", report, err)
	}
	report, err = e.m.Pin(t.Context(), "fedora", PinRequest{Complete: true, Channels: []string{"testing"}, Packages: []PackageRef{{"curl", "2-1"}, {"vim", "8-1"}}})
	if err != nil || len(report.Notes) != 1 || !strings.Contains(report.Notes[0], "i686 build of vim") {
		t.Fatalf("complete hold = %+v, %v", report, err)
	}
	if !slices.Contains(report.Changes, PinnedPackage{Name: "libcurl", Arch: "i686", From: "3-1", To: "1-1", Channel: "testing"}) {
		t.Errorf("the 32-bit build that falls back is not listed: %+v", report.Changes)
	}
	store, _ := e.m.open("fedora")
	manifest, err := e.m.manifestOf("fedora", "testing")
	if err != nil {
		t.Fatal(err)
	}
	mirror, _ := e.m.Get("fedora")
	var got []string
	if err := store.eachEntry(mirror, manifest, func(e *entry) error {
		got = append(got, e.dir+" "+e.name+" "+e.version+" "+e.arch)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	want := []string{"releases/x86_64 app 1-1 i686", "releases/x86_64 curl 1-1 x86_64", "releases/x86_64 libcurl 1-1 i686", "releases/x86_64 libcurl 1-1 x86_64", "updates/x86_64 curl 2-1 x86_64", "updates/x86_64 libcurl 2-1 x86_64", "updates/x86_64 vim 8-1 x86_64", "updates/x86_64 vim 9-1 i686"}
	if !slices.Equal(got, want) {
		t.Errorf("packages = %q", got)
	}
	index := e.get("fedora/testing/updates/x86_64/repodata/repomd.xml").Body.String()
	if strings.Contains(index, "primary_db") || !strings.Contains(index, "<revision>1</revision>") {
		t.Errorf("index = %s", index)
	}
	for _, kind := range []string{"primary", "filelists", "other"} {
		at := strings.Index(index, `type="`+kind+`"`)
		href := attribute(rpmLocationRE.Find([]byte(index[at:])), "href")
		rec := e.get("fedora/testing/updates/x86_64/" + href)
		if !strings.Contains(index, sum256(rec.Body.Bytes())) {
			t.Errorf("the checksum of %s is wrong", kind)
		}
		stream, err := decompress(rec.Body)
		if err != nil {
			t.Fatal(err)
		}
		text, _ := io.ReadAll(stream)
		if strings.Count(string(text), "<package ") != 4 || !strings.Contains(string(text), `packages="4"`) || !strings.HasSuffix(string(text), "</metadata>") {
			t.Errorf("%s = %s", kind, text)
		}
		if kind == "filelists" && !strings.Contains(string(text), "<file>/usr/bin/curl</file>") {
			t.Errorf("file list = %s", text)
		}
	}
}

func TestVersionsCompareAsThePackageManagersDo(t *testing.T) {
	for _, tt := range []struct {
		format, a, b string
		want         int
	}{
		{FormatPacman, "1.0-1", "1.0-2", -1}, {FormatPacman, "1.0", "1.0-2", 0}, {FormatPacman, "1:1.0-1", "2.0-1", 1}, {FormatPacman, "1.0rc1-1", "1.0-1", -1},
		{FormatPacman, "20261224-1", "20261124-1", 1}, {FormatPacman, "1.0.a", "1.0", 1}, {FormatPacman, "2.0", "1.9.9", 1}, {FormatPacman, "1.010", "1.10", 0},
		{FormatRPM, "1.0~rc1-1", "1.0-1", -1}, {FormatRPM, "1.0^git1-1", "1.0-1", 1}, {FormatRPM, "1.0^git1", "1.0.1", -1}, {FormatRPM, "1.0~rc1^git1", "1.0~rc1", 1},
		{FormatRPM, "10xyz", "10.1xyz", -1}, {FormatRPM, "xyz10", "xyz10.1", -1}, {FormatRPM, "1b.fc17", "1.fc17", -1}, {FormatRPM, "8.18.0-17.fc44", "8.18.0-4.fc44", 1}, {FormatRPM, "2.0.1a", "2.0.1", 1},
	} {
		if got := compareVersions(tt.format, tt.a, tt.b); got != tt.want {
			t.Errorf("%s: %s against %s = %d, want %d", tt.format, tt.a, tt.b, got, tt.want)
		}
		if got := compareVersions(tt.format, tt.b, tt.a); got != -tt.want {
			t.Errorf("%s: %s against %s = %d, want %d", tt.format, tt.b, tt.a, got, -tt.want)
		}
	}
}

func TestHeldPackagesMoveWithTheMirror(t *testing.T) {
	copyInsteadOfLinking(t)
	good := builtPackage{name: "wifi", version: "1-1", arch: "any"}
	e, u := archEnv(t, builtPackage{name: "wifi", version: "2-1", arch: "any"})
	u.pacmanArchived(good)
	e.pin(PinRequest{Channels: []string{"stable"}, Packages: []PackageRef{{"wifi", "1-1"}}})
	e.location("disk")
	if err := e.m.Move(t.Context(), "arch", "disk", nil); err != nil {
		t.Fatal(err)
	}
	e.offers("stable", "wifi-1-1")
	e.want("arch/stable/"+coreDir+good.file(), http.StatusOK, string(good.pacman()))
	u.pacmanBuilt("core", builtPackage{name: "wifi", version: "3-1", arch: "any"})
	e.sync("arch")
	if _, err := e.m.Promote("arch", "stable", "latest"); err != nil {
		t.Fatal(err)
	}
	e.offers("stable", "wifi-1-1")
}
