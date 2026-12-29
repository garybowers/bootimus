package mirror

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"bootimus/internal/models"

	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"
)

const coreDir = "core/os/x86_64/"

func bashPackage(version string) fakePackage {
	return fakePackage{name: "bash", version: version, arch: "x86_64", data: []byte("bash " + version)}
}

func TestChannelsHoldUpdatesBack(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	e.pacman(u)
	kept := fakePackage{name: "zlib", version: "1", arch: "x86_64", data: []byte("zlib")}
	u.pacmanRepo("core", "x86_64", bashPackage("1"), kept)
	first := e.sync("arch")
	if !first.Changed || first.Snapshot.PackageCount != 2 {
		t.Fatalf("first sync = %+v", first.Snapshot)
	}
	e.want("arch/stable/"+coreDir+"core.db", http.StatusNotFound, "")
	e.want("arch/testing/"+coreDir+"bash-1-x86_64.pkg.tar.zst", http.StatusOK, "bash 1")
	if _, err := e.m.Promote("arch", "stable", "latest"); err != nil {
		t.Fatal(err)
	}
	e.want("arch/stable/"+coreDir+"bash-1-x86_64.pkg.tar.zst", http.StatusOK, "bash 1")

	u.remove(coreDir + "bash-1-x86_64.pkg.tar.zst")
	u.pacmanRepo("core", "x86_64", bashPackage("2"), kept)
	second := e.sync("arch")
	if !second.Changed {
		t.Fatal("the second sync found no change")
	}
	if got := u.count(coreDir + "zlib-1-x86_64.pkg.tar.zst"); got != 1 {
		t.Errorf("an unchanged package was downloaded %d times", got)
	}
	e.want("arch/testing/"+coreDir+"bash-2-x86_64.pkg.tar.zst", http.StatusOK, "bash 2")
	e.want("arch/stable/"+coreDir+"bash-2-x86_64.pkg.tar.zst", http.StatusNotFound, "")
	e.want("arch/stable/"+coreDir+"bash-1-x86_64.pkg.tar.zst", http.StatusOK, "bash 1")

	changes, err := e.m.Compare("arch", "stable", "testing")
	if err != nil {
		t.Fatal(err)
	}
	if len(changes.Changed) != 1 || changes.Changed[0].From != "1" || changes.Changed[0].To != "2" || len(changes.Added)+len(changes.Removed) != 0 {
		t.Errorf("changes = %+v", changes)
	}

	if _, err := e.m.Promote("arch", "stable", "testing"); err != nil {
		t.Fatal(err)
	}
	e.want("arch/stable/"+coreDir+"bash-2-x86_64.pkg.tar.zst", http.StatusOK, "bash 2")
	if _, err := e.m.Rollback("arch", "stable"); err != nil {
		t.Fatal(err)
	}
	e.want("arch/stable/"+coreDir+"bash-1-x86_64.pkg.tar.zst", http.StatusOK, "bash 1")
	e.want("arch/snapshot-"+strconv.Itoa(int(second.Snapshot.ID))+"/"+coreDir+"bash-2-x86_64.pkg.tar.zst", http.StatusOK, "bash 2")
}

func TestUnchangedUpstreamCreatesNoSnapshot(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	e.pacman(u)
	u.pacmanRepo("core", "x86_64", bashPackage("1"))
	first := e.sync("arch")
	second := e.sync("arch")
	if second.Changed || second.Snapshot.ID != first.Snapshot.ID {
		t.Errorf("second sync = changed %v, snapshot %d", second.Changed, second.Snapshot.ID)
	}
	mirror, err := e.m.Get("arch")
	if err != nil {
		t.Fatal(err)
	}
	if mirror.Sync.State != StateOK || mirror.Sync.SuccessAt == nil {
		t.Errorf("sync state = %+v", mirror.Sync)
	}
}

func TestRollbackLooksNewerToClients(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	e.pacman(u)
	clock := time.Now().Add(-time.Hour)
	e.m.now = func() time.Time { return clock }
	u.pacmanRepo("core", "x86_64", bashPackage("1"))
	e.sync("arch")
	if _, err := e.m.Promote("arch", "stable", ""); err != nil {
		t.Fatal(err)
	}
	u.pacmanRepo("core", "x86_64", bashPackage("2"))
	e.sync("arch")
	clock = clock.Add(time.Minute)
	if _, err := e.m.Promote("arch", "stable", ""); err != nil {
		t.Fatal(err)
	}
	modified := e.get("arch/stable/" + coreDir + "core.db").Header().Get("Last-Modified")
	if code := e.get("arch/stable/"+coreDir+"core.db", "If-Modified-Since", modified).Code; code != http.StatusNotModified {
		t.Errorf("unchanged index = %d, want 304", code)
	}
	clock = clock.Add(time.Minute)
	if _, err := e.m.Rollback("arch", "stable"); err != nil {
		t.Fatal(err)
	}
	if code := e.get("arch/stable/"+coreDir+"core.db", "If-Modified-Since", modified).Code; code != http.StatusOK {
		t.Errorf("index after a roll back = %d, want 200 so clients fetch it", code)
	}
}

func TestFailedSyncKeepsTheOldSnapshot(t *testing.T) {
	cases := map[string]func(u *upstream){
		"tampered package": func(u *upstream) {
			u.set(coreDir+"bash-2-x86_64.pkg.tar.zst", []byte("evil 2"))
		},
		"package with the wrong size": func(u *upstream) {
			u.set(coreDir+"bash-2-x86_64.pkg.tar.zst", []byte("much longer than expected"))
		},
		"missing package":  func(u *upstream) { u.remove(coreDir + "bash-2-x86_64.pkg.tar.zst") },
		"missing database": func(u *upstream) { u.remove(coreDir + "core.db") },
		"damaged database": func(u *upstream) { u.set(coreDir+"core.db", gzipped([]byte("not a tar file"))) },
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			e, u := newEnv(t), newUpstream(t)
			e.pacman(u)
			u.pacmanRepo("core", "x86_64", bashPackage("1"))
			e.sync("arch")
			u.pacmanRepo("core", "x86_64", bashPackage("2"))
			damage(u)
			if _, err := e.m.Sync(t.Context(), "arch", nil); err == nil {
				t.Fatal("the sync succeeded")
			}
			snapshots, _ := e.m.Snapshots("arch")
			if len(snapshots) != 1 {
				t.Errorf("%d snapshots, want 1", len(snapshots))
			}
			e.want("arch/testing/"+coreDir+"bash-1-x86_64.pkg.tar.zst", http.StatusOK, "bash 1")
			mirror, _ := e.m.Get("arch")
			if mirror.Sync.State != StateFailed || mirror.Sync.Message == "" {
				t.Errorf("sync state = %+v", mirror.Sync)
			}
		})
	}
}

func TestSyncRereadsListsWhenTheUpstreamChangesMidway(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	e.pacman(u)
	u.pacmanRepo("core", "x86_64", bashPackage("1"))
	moved := false
	u.hook(func(path string) {
		if strings.HasSuffix(path, "bash-1-x86_64.pkg.tar.zst") && !moved {
			moved = true
			u.remove(path)
			u.pacmanRepo("core", "x86_64", bashPackage("2"))
		}
	})
	e.sync("arch")
	e.want("arch/testing/"+coreDir+"bash-2-x86_64.pkg.tar.zst", http.StatusOK, "bash 2")
}

func TestFallbackUpstream(t *testing.T) {
	e, broken, working := newEnv(t), newUpstream(t), newUpstream(t)
	mirror := e.pacman(broken)
	mirror.Upstreams = models.StringSlice{broken.URL, working.URL}
	if err := e.m.Update(mirror); err != nil {
		t.Fatal(err)
	}
	working.pacmanRepo("core", "x86_64", bashPackage("1"))
	result := e.sync("arch")
	if len(result.Notices) != 1 || !strings.Contains(result.Notices[0], working.URL) {
		t.Errorf("notices = %q", result.Notices)
	}

	broken.pacmanRepo("core", "x86_64", bashPackage("2"))
	broken.remove(coreDir + "bash-2-x86_64.pkg.tar.zst")
	working.set(coreDir+"bash-2-x86_64.pkg.tar.zst", []byte("bash 2"))
	e.sync("arch")
	e.want("arch/testing/"+coreDir+"bash-2-x86_64.pkg.tar.zst", http.StatusOK, "bash 2")
}

func TestStoppedSyncResumes(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	mirror := e.pacman(u)
	mirror.Parallel = 1
	if err := e.m.Update(mirror); err != nil {
		t.Fatal(err)
	}
	u.pacmanRepo("core", "x86_64", bashPackage("1"), fakePackage{name: "zlib", version: "1", arch: "x86_64", data: []byte("zlib")})
	ctx, cancel := context.WithCancel(t.Context())
	u.hook(func(path string) {
		if strings.Contains(path, "zlib") {
			cancel()
			time.Sleep(50 * time.Millisecond)
		}
	})
	if _, err := e.m.Sync(ctx, "arch", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped sync returned %v", err)
	}
	if mirror, _ := e.m.Get("arch"); mirror.Sync.State != StateCancelled {
		t.Errorf("state = %q", mirror.Sync.State)
	}
	u.hook(nil)
	e.sync("arch")
	if got := u.count(coreDir + "bash-1-x86_64.pkg.tar.zst"); got != 1 {
		t.Errorf("the finished package was downloaded %d times", got)
	}
}

func TestRetentionKeepsChannelSnapshots(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	e.pacman(u)
	u.pacmanRepo("core", "x86_64", bashPackage("1"))
	first := e.sync("arch")
	if _, err := e.m.Promote("arch", "stable", ""); err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"2", "3", "4", "5"} {
		u.pacmanRepo("core", "x86_64", bashPackage(version))
		e.sync("arch")
	}
	snapshots, _ := e.m.Snapshots("arch")
	if len(snapshots) != 3 || snapshots[2].ID != first.Snapshot.ID {
		t.Fatalf("kept %d snapshots, want the newest 2 and the stable one", len(snapshots))
	}
	store, err := e.m.open("arch")
	if err != nil {
		t.Fatal(err)
	}
	if store.has(sum256([]byte("bash 2")), -1) || store.has(sum256([]byte("bash 3")), -1) {
		t.Error("packages of deleted snapshots are still on disk")
	}
	e.want("arch/stable/"+coreDir+"bash-1-x86_64.pkg.tar.zst", http.StatusOK, "bash 1")

	if _, err := e.m.DeleteSnapshot("arch", first.Snapshot.ID); !errors.Is(err, ErrInUse) {
		t.Errorf("deleting a snapshot in use returned %v", err)
	}
	if _, err := e.m.Promote("arch", "stable", ""); err != nil {
		t.Fatal(err)
	}
	if freed, err := e.m.DeleteSnapshot("arch", first.Snapshot.ID); err != nil || freed == 0 {
		t.Errorf("delete = %d, %v", freed, err)
	}
	if _, err := e.m.Rollback("arch", "stable"); err == nil {
		t.Error("rolled back to a deleted snapshot")
	}
}

func TestNotEnoughDiskSpace(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	mirror := e.pacman(u)
	mirror.MinFreeGB = 1 << 30
	if err := e.m.Update(mirror); err != nil {
		t.Fatal(err)
	}
	u.pacmanRepo("core", "x86_64", bashPackage("1"))
	if _, err := e.m.Sync(t.Context(), "arch", nil); err == nil || !strings.Contains(err.Error(), "not enough disk space") {
		t.Errorf("sync returned %v", err)
	}
	if u.count(coreDir+"bash-1-x86_64.pkg.tar.zst") != 0 {
		t.Error("packages were downloaded anyway")
	}
	preview, err := e.m.Preview(t.Context(), mirror)
	if err != nil || preview.Fits || preview.DownloadFiles != 1 {
		t.Errorf("preview = %+v, %v", preview, err)
	}
}

func TestPreviewLeavesNothingBehind(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	u.pacmanRepo("core", "x86_64", bashPackage("1"))
	unsaved := &models.PackageMirror{Name: "new", PackageMirrorConfig: models.PackageMirrorConfig{
		Format: FormatPacman, Upstreams: models.StringSlice{u.URL}, Repositories: models.StringSlice{"core"}, Architectures: models.StringSlice{"x86_64"},
	}}
	preview, err := e.m.Preview(t.Context(), unsaved)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Packages != 1 || preview.DownloadBytes != int64(len("bash 1")) {
		t.Errorf("preview = %+v", preview)
	}
	entries, _ := os.ReadDir(e.m.Root())
	if len(entries) != 0 {
		t.Errorf("the preview left %d entries behind", len(entries))
	}
	if mirrors, _ := e.m.List(); len(mirrors) != 0 {
		t.Error("the preview saved the mirror")
	}
}

func TestOnlyOneSyncAtATime(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	e.pacman(u)
	u.pacmanRepo("core", "x86_64", bashPackage("1"))
	entered, release := make(chan struct{}), make(chan struct{})
	u.hook(func(path string) {
		if strings.HasSuffix(path, ".zst") {
			close(entered)
			<-release
		}
	})
	if err := e.m.StartSync("arch"); err != nil {
		t.Fatal(err)
	}
	<-entered
	other := NewManager(e.store, e.m.Root())
	if _, err := other.Sync(t.Context(), "arch", nil); !errors.Is(err, ErrBusy) {
		t.Errorf("a second sync returned %v", err)
	}
	if mirror, _ := other.Get("arch"); mirror.Sync.State != StateRunning {
		t.Errorf("state seen by another process = %q", mirror.Sync.State)
	}
	if err := other.CancelSync("arch"); err == nil || !strings.Contains(err.Error(), "command line") {
		t.Errorf("cancelling another process's sync returned %v", err)
	}
	if err := e.m.Remove("arch", false); !errors.Is(err, ErrBusy) {
		t.Errorf("removing a syncing mirror returned %v", err)
	}
	close(release)
	e.m.wg.Wait()
	e.want("arch/testing/"+coreDir+"bash-1-x86_64.pkg.tar.zst", http.StatusOK, "bash 1")
}

func TestInterruptedSyncIsReported(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	mirror := e.pacman(u)
	if err := e.store.UpdatePackageMirrorSync(mirror.ID, models.PackageSyncStatus{State: StateRunning}); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.m.Get("arch"); got.Sync.State != StateInterrupted {
		t.Errorf("state = %q", got.Sync.State)
	}
}

func TestRemoveDeletesOnlyMirrorFiles(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	e.pacman(u)
	u.pacmanRepo("core", "x86_64", bashPackage("1"))
	e.sync("arch")
	stray := filepath.Join(e.m.Root(), "arch", "notes.txt")
	if err := os.WriteFile(stray, []byte("mine"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Remove("arch", false); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join(e.m.Root(), "arch"))
	if len(entries) != 1 || entries[0].Name() != "notes.txt" {
		t.Errorf("left behind: %v", entries)
	}
	e.want("arch/testing/"+coreDir+"core.db", http.StatusNotFound, "")
}

func TestDisabledMirrorIsNotServed(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	mirror := e.pacman(u)
	u.pacmanRepo("core", "x86_64", bashPackage("1"))
	e.sync("arch")
	e.want("arch/testing/"+coreDir+"bash-1-x86_64.pkg.tar.zst", http.StatusOK, "bash 1")
	mirror.Enabled = false
	if err := e.m.Update(mirror); err != nil {
		t.Fatal(err)
	}
	e.want("arch/testing/"+coreDir+"bash-1-x86_64.pkg.tar.zst", http.StatusNotFound, "")
}

func TestServingRefusesOtherPathsAndMethods(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	e.pacman(u)
	u.pacmanRepo("core", "x86_64", bashPackage("1"))
	e.sync("arch")
	for _, path := range []string{"", "arch", "arch/testing", "arch/testing/", "arch/testing/" + coreDir, "arch/testing/../../.lock", "../arch/testing/x", "arch/other/" + coreDir + "core.db", "arch/snapshot-99/" + coreDir + "core.db"} {
		e.want(path, http.StatusNotFound, "")
	}
	if rec := e.get("arch/testing/"+coreDir+"bash-1-x86_64.pkg.tar.zst", "Range", "bytes=0-3"); rec.Code != http.StatusPartialContent || rec.Body.String() != "bash" {
		t.Errorf("range request = %d %q", rec.Code, rec.Body.String())
	}
}

func TestPackageSignatures(t *testing.T) {
	trusted, stranger := newKey(t, "trusted"), newKey(t, "stranger")
	data := []byte("bash 1")
	cases := map[string]struct {
		signature []byte
		file      []byte
		ok        bool
	}{
		"in the database":     {signature: detached(t, trusted, data), ok: true},
		"beside the package":  {file: detached(t, trusted, data), ok: true},
		"missing":             {},
		"by a stranger":       {signature: detached(t, stranger, data)},
		"for other data":      {signature: detached(t, trusted, []byte("other"))},
		"not a signature":     {signature: []byte("nonsense")},
		"empty separate file": {file: []byte{}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e, u := newEnv(t), newUpstream(t)
			mirror := e.pacman(u)
			mirror.VerifySignatures = true
			mirror.Keyring = armoured(t, trusted)
			if err := e.m.Update(mirror); err != nil {
				t.Fatal(err)
			}
			p := bashPackage("1")
			p.signature = tc.signature
			u.pacmanRepo("core", "x86_64", p)
			if tc.file != nil {
				u.set(coreDir+"bash-1-x86_64.pkg.tar.zst.sig", tc.file)
			}
			result, err := e.m.Sync(t.Context(), "arch", nil)
			if tc.ok {
				if err != nil {
					t.Fatal(err)
				}
				if !result.Snapshot.Verified {
					t.Error("the snapshot is not marked as verified")
				}
				if rec := e.get("arch/testing/" + coreDir + "bash-1-x86_64.pkg.tar.zst.sig"); rec.Code != http.StatusOK || rec.Body.Len() == 0 {
					t.Errorf("signature file = %d", rec.Code)
				}
				return
			}
			var signature *SignatureError
			if !errors.As(err, &signature) {
				t.Errorf("sync returned %v, want a signature error", err)
			}
		})
	}
}

func TestTurningSignatureChecksOnRechecksOldDownloads(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	mirror := e.pacman(u)
	p := bashPackage("1")
	p.signature = detached(t, newKey(t, "stranger"), p.data)
	u.pacmanRepo("core", "x86_64", p)
	e.sync("arch")
	mirror.VerifySignatures = true
	mirror.Keyring = armoured(t, newKey(t, "trusted"))
	if err := e.m.Update(mirror); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.Sync(t.Context(), "arch", nil); err == nil {
		t.Error("a package downloaded before checks were on was accepted without a check")
	}
}

func TestKeyringPackageNeedsMasterKeys(t *testing.T) {
	masters := []*openpgp.Entity{newKey(t, "m1"), newKey(t, "m2"), newKey(t, "m3")}
	for name, tc := range map[string]struct {
		signers int
		revoked bool
		ok      bool
	}{
		"certified by three masters": {signers: 3, ok: true},
		"certified by two masters":   {signers: 2},
		"listed as revoked":          {signers: 3, revoked: true},
	} {
		t.Run(name, func(t *testing.T) {
			packager := newKey(t, "packager")
			for _, master := range masters[:tc.signers] {
				for identity := range packager.Identities {
					if err := packager.SignIdentity(identity, master, nil); err != nil {
						t.Fatal(err)
					}
				}
			}
			ring := armoured(t, append(masters, packager)...)
			files := map[string][]byte{"usr/share/pacman/keyrings/test.gpg": []byte(ring)}
			if tc.revoked {
				files["usr/share/pacman/keyrings/test-revoked"] = []byte(fingerprintOf(packager) + "\n")
			}
			keyring := fakePackage{name: "test-keyring", version: "1", arch: "any", data: pacmanArchive(files)}
			keyring.signature = detached(t, packager, keyring.data)
			bash := bashPackage("1")
			bash.signature = detached(t, packager, bash.data)

			e, u := newEnv(t), newUpstream(t)
			u.pacmanRepo("core", "x86_64", keyring, bash)
			mirror := e.pacman(u)
			mirror.VerifySignatures = true
			mirror.KeyringPackage = "test-keyring"
			for _, master := range masters {
				mirror.TrustedKeys = append(mirror.TrustedKeys, fingerprintOf(master))
			}
			if err := e.m.Update(mirror); err != nil {
				t.Fatal(err)
			}
			_, err := e.m.Sync(t.Context(), "arch", nil)
			if (err == nil) != tc.ok {
				t.Errorf("sync returned %v, want success %v", err, tc.ok)
			}
		})
	}
}

func (e *env) apt(u *upstream, key *openpgp.Entity, suites ...string) *models.PackageMirror {
	e.t.Helper()
	return e.add(&models.PackageMirror{Name: "deb", PackageMirrorConfig: models.PackageMirrorConfig{
		Format: FormatAPT, Upstreams: models.StringSlice{u.URL}, Repositories: suites, Components: models.StringSlice{"main"},
		Architectures: models.StringSlice{"amd64"}, VerifySignatures: true, Keyring: armoured(e.t, key),
	}})
}

func debPackage(name, version, arch string) fakePackage {
	return fakePackage{name: name, version: version, arch: arch, data: []byte(name + version + arch)}
}

func TestAPTSync(t *testing.T) {
	for _, byHash := range []bool{false, true} {
		t.Run("by hash "+strconv.FormatBool(byHash), func(t *testing.T) {
			e, u := newEnv(t), newUpstream(t)
			key := newKey(t, "archive")
			e.apt(u, key, "stable")
			u.aptSuite(t, fakeAPT{suite: "stable", key: key, byHash: byHash, packages: map[string][]fakePackage{
				"main":  {debPackage("bash", "1", "amd64"), debPackage("tzdata", "1", "all"), debPackage("foreign", "1", "arm64")},
				"extra": {debPackage("unwanted", "1", "amd64")},
			}})
			result := e.sync("deb")
			if result.Snapshot.PackageCount != 2 {
				t.Errorf("%d packages, want bash and tzdata", result.Snapshot.PackageCount)
			}
			e.want("deb/testing/pool/main/bash_1_amd64.deb", http.StatusOK, "bash1amd64")
			e.want("deb/testing/pool/main/tzdata_1_all.deb", http.StatusOK, "tzdata1all")
			e.want("deb/testing/pool/main/foreign_1_arm64.deb", http.StatusNotFound, "")
			e.want("deb/testing/pool/extra/unwanted_1_amd64.deb", http.StatusNotFound, "")
			e.want("deb/testing/dists/stable/InRelease", http.StatusOK, "")
			e.want("deb/testing/dists/stable/main/binary-amd64/Packages.gz", http.StatusOK, "")
			if byHash {
				index := e.get("deb/testing/dists/stable/main/binary-amd64/Packages.gz").Body.Bytes()
				e.want("deb/testing/dists/stable/main/binary-amd64/by-hash/SHA256/"+sum256(index), http.StatusOK, string(index))
			}
		})
	}
}

func TestAPTRejectsBadIndexes(t *testing.T) {
	key := newKey(t, "archive")
	packages := map[string][]fakePackage{"main": {debPackage("bash", "1", "amd64")}}
	cases := map[string]struct {
		suite  fakeAPT
		change func(u *upstream, m *models.PackageMirror)
		want   string
	}{
		"signed by a stranger": {suite: fakeAPT{key: newKey(t, "stranger")}, want: "not signed by a trusted key"},
		"changed after signing": {suite: fakeAPT{key: key}, want: "signature check failed", change: func(u *upstream, _ *models.PackageMirror) {
			u.set("dists/stable/InRelease", []byte(strings.Replace(string(u.files["dists/stable/InRelease"]), "Origin: Test", "Origin: Evil", 1)))
		}},
		"not signed": {suite: fakeAPT{key: key}, want: "signature", change: func(u *upstream, _ *models.PackageMirror) {
			u.set("dists/stable/Release", clearsignedText(u.files["dists/stable/InRelease"]))
			u.remove("dists/stable/InRelease")
		}},
		"expired": {suite: fakeAPT{key: key, extra: "Valid-Until: Sat, 01 Jan 2022 00:00:00 UTC\n"}, want: "expired on 1 January 2022"},
		"changed index": {suite: fakeAPT{key: key}, want: "does not match its checksum", change: func(u *upstream, _ *models.PackageMirror) {
			u.set("dists/stable/main/binary-amd64/Packages.gz", gzipped(nil))
		}},
		"unknown component": {suite: fakeAPT{key: key}, want: "component universe", change: func(_ *upstream, m *models.PackageMirror) { m.Components = models.StringSlice{"universe"} }},
		"unknown suite":     {suite: fakeAPT{key: key}, want: "not found", change: func(_ *upstream, m *models.PackageMirror) { m.Repositories = models.StringSlice{"nothing"} }},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e, u := newEnv(t), newUpstream(t)
			mirror := e.apt(u, key, "stable")
			tc.suite.suite, tc.suite.packages = "stable", packages
			u.aptSuite(t, tc.suite)
			if tc.change != nil {
				tc.change(u, mirror)
				if err := e.m.Update(mirror); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := e.m.Sync(t.Context(), "deb", nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("sync returned %v, want %q", err, tc.want)
			}
		})
	}
}

func TestAPTAllowExpired(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	key := newKey(t, "archive")
	mirror := e.apt(u, key, "stable")
	mirror.AllowExpired = true
	if err := e.m.Update(mirror); err != nil {
		t.Fatal(err)
	}
	u.aptSuite(t, fakeAPT{suite: "stable", key: key, extra: "Valid-Until: Sat, 01 Jan 2022 00:00:00 UTC\n", packages: map[string][]fakePackage{"main": {debPackage("bash", "1", "amd64")}}})
	e.sync("deb")
}

func TestAPTFlatRepository(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	key := newKey(t, "vendor")
	mirror := e.apt(u, key, "/")
	if got := []string(mirror.Repositories); len(got) != 1 || got[0] != "./" {
		t.Fatalf("repositories = %q", got)
	}
	index := []byte("Package: tool\nVersion: 1\nArchitecture: amd64\nFilename: ./amd64/tool.deb\nSize: 4\nSHA256: " + sum256([]byte("tool")) + "\n")
	u.set("Packages", index)
	u.set("amd64/tool.deb", []byte("tool"))
	release := []byte("Origin: Vendor\nSHA256:\n " + sum256(index) + " " + strconv.Itoa(len(index)) + " Packages\n")
	u.set("Release", release)
	u.set("Release.gpg", detached(t, key, release))
	e.sync("deb")
	e.want("deb/testing/amd64/tool.deb", http.StatusOK, "tool")
	e.want("deb/testing/Packages", http.StatusOK, string(index))
	e.want("deb/testing/Release.gpg", http.StatusOK, "")
}

func TestUnsafePathsAreRefused(t *testing.T) {
	for _, path := range []string{"../outside.deb", "/etc/passwd", "pool/../../x.deb", "pool\\x.deb", ""} {
		p := &plan{wants: map[string]want{}, inline: map[string]inlineFile{}}
		if err := p.add(want{Path: path, Sum: sum256(nil)}); err == nil {
			t.Errorf("path %q was accepted", path)
		}
		if err := p.put(path, nil); err == nil {
			t.Errorf("inline path %q was accepted", path)
		}
	}
}

func TestRPMSync(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	tree := fakePackage{name: "tree", version: "2", arch: "x86_64", data: []byte("tree 2")}
	u.rpmRepo("44/x86_64/os", tree, fakePackage{name: "docs", version: "1", arch: "noarch", data: []byte("docs")})
	kernel := []byte("kernel")
	u.set("44/x86_64/os/images/vmlinuz", kernel)
	u.set("44/x86_64/os/.treeinfo", []byte("[general]\narch = x86_64\n[checksums]\nimages/vmlinuz = sha256:"+sum256(kernel)+"\nimages/missing.iso = sha256:"+sum256([]byte("gone"))+"\nrepodata/repomd.xml = sha256:"+sum256(nil)+"\n"))
	e.add(&models.PackageMirror{Name: "fedora", PackageMirrorConfig: models.PackageMirrorConfig{
		Format: FormatRPM, Upstreams: models.StringSlice{u.URL}, Repositories: models.StringSlice{"44/{arch}/os"}, Architectures: models.StringSlice{"x86_64"},
	}})
	e.sync("fedora")
	e.want("fedora/testing/44/x86_64/os/Packages/tree-2-1.x86_64.rpm", http.StatusOK, "tree 2")
	e.want("fedora/testing/44/x86_64/os/repodata/filelists.xml.gz", http.StatusOK, "filelists")
	e.want("fedora/testing/44/x86_64/os/images/vmlinuz", http.StatusOK, "kernel")
	e.want("fedora/testing/44/x86_64/os/images/missing.iso", http.StatusNotFound, "")

	u.rpmRepo("44/x86_64/os", tree)
	e.sync("fedora")
	if got := u.count("44/x86_64/os/Packages/tree-2-1.x86_64.rpm"); got != 1 {
		t.Errorf("an unchanged SHA-512 package was downloaded %d times", got)
	}
	e.want("fedora/testing/44/x86_64/os/Packages/docs-1-1.noarch.rpm", http.StatusNotFound, "")
}

func TestRPMRepositoryAtTheRootFiltersArchitectures(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	u.rpmRepo("", fakePackage{name: "a", version: "1", arch: "x86_64", data: []byte("a")}, fakePackage{name: "b", version: "1", arch: "aarch64", data: []byte("b")}, fakePackage{name: "c", version: "1", arch: "noarch", data: []byte("c")})
	for path, data := range u.files {
		u.set(strings.TrimPrefix(path, "/"), data)
	}
	e.add(&models.PackageMirror{Name: "vendor", PackageMirrorConfig: models.PackageMirrorConfig{
		Format: FormatRPM, Upstreams: models.StringSlice{u.URL}, Repositories: models.StringSlice{"/"}, Architectures: models.StringSlice{"x86_64"},
	}})
	e.sync("vendor")
	e.want("vendor/testing/Packages/a-1-1.x86_64.rpm", http.StatusOK, "a")
	e.want("vendor/testing/Packages/c-1-1.noarch.rpm", http.StatusOK, "c")
	e.want("vendor/testing/Packages/b-1-1.aarch64.rpm", http.StatusNotFound, "")
}

func TestRPMIndexSignature(t *testing.T) {
	key := newKey(t, "vendor")
	for name, ok := range map[string]bool{"signed": true, "unsigned": false, "stranger": false} {
		t.Run(name, func(t *testing.T) {
			e, u := newEnv(t), newUpstream(t)
			u.rpmRepo("repo", fakePackage{name: "a", version: "1", arch: "x86_64", data: []byte("a")})
			switch name {
			case "signed":
				u.set("repo/repodata/repomd.xml.asc", detached(t, key, u.files["repo/repodata/repomd.xml"]))
			case "stranger":
				u.set("repo/repodata/repomd.xml.asc", detached(t, newKey(t, "stranger"), u.files["repo/repodata/repomd.xml"]))
			}
			e.add(&models.PackageMirror{Name: "vendor", PackageMirrorConfig: models.PackageMirrorConfig{
				Format: FormatRPM, Upstreams: models.StringSlice{u.URL}, Repositories: models.StringSlice{"repo"}, Architectures: models.StringSlice{"x86_64"},
				VerifySignatures: true, Keyring: armoured(t, key),
			}})
			if _, err := e.m.Sync(t.Context(), "vendor", nil); (err == nil) != ok {
				t.Errorf("sync returned %v, want success %v", err, ok)
			}
		})
	}
}

func TestKeyURLsArePinnedByFingerprint(t *testing.T) {
	key, stranger := newKey(t, "archive"), newKey(t, "stranger")
	for name, tc := range map[string]struct {
		served  *openpgp.Entity
		trusted *openpgp.Entity
		ok      bool
	}{
		"matching": {key, key, true},
		"swapped":  {stranger, key, false},
	} {
		t.Run(name, func(t *testing.T) {
			e, u := newEnv(t), newUpstream(t)
			u.set("key.asc", []byte(armoured(t, tc.served)))
			u.aptSuite(t, fakeAPT{suite: "stable", key: tc.served, packages: map[string][]fakePackage{"main": {debPackage("bash", "1", "amd64")}}})
			mirror := e.apt(u, key, "stable")
			mirror.Keyring = ""
			mirror.KeyURLs = models.StringSlice{u.URL + "/key.asc"}
			mirror.TrustedKeys = models.StringSlice{fingerprintOf(tc.trusted)}
			if err := e.m.Update(mirror); err != nil {
				t.Fatal(err)
			}
			if _, err := e.m.Sync(t.Context(), "deb", nil); (err == nil) != tc.ok {
				t.Errorf("sync returned %v, want success %v", err, tc.ok)
			}
		})
	}
}

func TestChannelCanFollowBeforeTheFirstSync(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	e.pacman(u)
	u.pacmanRepo("core", "x86_64", bashPackage("1"))
	if channel, err := e.m.SaveChannel("arch", "stable", true); err != nil || !channel.Follow {
		t.Fatalf("follow before the first sync = %+v, %v", channel, err)
	}
	e.sync("arch")
	e.want("arch/stable/"+coreDir+"bash-1-x86_64.pkg.tar.zst", http.StatusOK, "bash 1")
}

func TestEmptyChannelSaysWhyNothingIsServed(t *testing.T) {
	e, u := newEnv(t), newUpstream(t)
	e.pacman(u)
	u.pacmanRepo("core", "x86_64", bashPackage("1"))
	e.want("arch/stable/"+coreDir+"core.db", http.StatusNotFound, "Nothing to serve yet: mirror \"arch\" has no snapshot yet; sync it first\n")
	e.sync("arch")
	e.want("arch/stable/"+coreDir+"core.db", http.StatusNotFound, "Nothing to serve yet: channel \"stable\" has no snapshot yet; promote one to it first\n")
	e.want("arch/other/"+coreDir+"core.db", http.StatusNotFound, "404 page not found\n")
}
