package mirror

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	"bootimus/internal/models"
)

const (
	PinHold    = "hold"
	PinApprove = "approve"

	pinPrefix       = ".pin/"
	maxPinned       = 500
	completeRounds  = 25
	maxNote         = 1000
	maxBlockedNames = 5
)

type PinRequest struct {
	Channels []string     `json:"channels"`
	Packages []PackageRef `json:"packages"`
	Kind     string       `json:"kind"`
	Note     string       `json:"note"`
	By       string       `json:"-"`
	Complete bool         `json:"complete"`
	Check    bool         `json:"check"`
	Force    bool         `json:"force"`
}

type PinnedPackage struct {
	Name    string `json:"name"`
	Arch    string `json:"arch"`
	From    string `json:"from,omitempty"`
	To      string `json:"to"`
	Channel string `json:"channel"`
}

type PinReport struct {
	Packages  []PackageRef    `json:"packages"`
	Changes   []PinnedPackage `json:"changes"`
	Problems  []Problem       `json:"problems"`
	Unchecked int             `json:"unchecked"`
	Notes     []string        `json:"notes"`
}

type BlockedError struct {
	What   string
	Report *PinReport
}

func (e *BlockedError) Error() string {
	var names []string
	for _, p := range e.Report.Problems {
		if !slices.Contains(names, p.Package) {
			names = append(names, p.Package)
		}
	}
	list := strings.Join(names[:min(len(names), maxBlockedNames)], ", ")
	if extra := len(names) - maxBlockedNames; extra > 0 {
		list += fmt.Sprintf(" and %d more", extra)
	}
	return fmt.Sprintf("%s would leave packages without something they need: %s", e.What, list)
}

type PackageVersion struct {
	Version  string `json:"version"`
	Snapshot uint   `json:"snapshot,omitempty"`
	Archive  bool   `json:"archive"`
}

type PackageVersions struct {
	Versions     []PackageVersion  `json:"versions"`
	Channels     map[string]string `json:"channels"`
	Archive      bool              `json:"archive"`
	ArchiveError string            `json:"archive_error,omitempty"`
}

func (m *Manager) Pins(name string) ([]*models.PackagePin, error) {
	mirror, err := m.Get(name)
	if err != nil {
		return nil, err
	}
	pins, err := m.store.ListPackagePins(mirror.ID)
	if err != nil {
		return nil, fmt.Errorf("list held packages: %w", err)
	}
	return pins, nil
}

func (m *Manager) FindPackages(name, ref, query string, limit int) ([]Package, error) {
	manifest, err := m.manifestOf(name, ref)
	if err != nil {
		return nil, err
	}
	query = strings.ToLower(strings.TrimSpace(query))
	var found []Package
	for _, p := range manifest.Packages {
		if p.Arch != "source" && strings.Contains(strings.ToLower(p.Name), query) {
			found = append(found, p)
		}
	}
	rank := func(p Package) int {
		lower := strings.ToLower(p.Name)
		switch {
		case lower == query:
			return 0
		case strings.HasPrefix(lower, query):
			return 1
		}
		return 2
	}
	sort.SliceStable(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if rank(a) != rank(b) {
			return rank(a) < rank(b)
		}
		return a.line() < b.line()
	})
	return found[:min(len(found), limit)], nil
}

func (m *Manager) PackageVersions(ctx context.Context, name, pkg string) (*PackageVersions, error) {
	mirror, err := m.Get(name)
	if err != nil {
		return nil, err
	}
	store, err := m.open(name)
	if err != nil {
		return nil, err
	}
	snapshots, err := m.Snapshots(name)
	if err != nil {
		return nil, err
	}
	versions := map[string]PackageVersion{}
	for _, snapshot := range snapshots {
		manifest, err := store.readManifest(snapshot.Digest)
		if err != nil {
			continue
		}
		for _, p := range manifest.Packages {
			if _, known := versions[p.Version]; p.Name == pkg && !known {
				versions[p.Version] = PackageVersion{Version: p.Version, Snapshot: snapshot.ID}
			}
		}
	}
	if len(versions) == 0 {
		return nil, fmt.Errorf("package %q: %w in this mirror", pkg, ErrNotFound)
	}
	if err := store.prepare(); err != nil {
		return nil, err
	}
	out := &PackageVersions{Channels: map[string]string{}, Archive: mirror.Format != FormatAPT && m.archiveOf(mirror) != ""}
	channels, err := m.store.ListPackageChannels(mirror.ID)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}
	for _, c := range channels {
		if c.SnapshotID == nil {
			continue
		}
		manifest, err := m.manifestOf(name, c.Name)
		if err != nil {
			return nil, err
		}
		if version := newestOf(mirror.Format, manifest, pkg); version != "" {
			out.Channels[c.Name] = version
		}
	}
	archived, err := m.archived(ctx, mirror, store, pkg)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		out.ArchiveError = err.Error()
	}
	for _, p := range archived {
		if _, known := versions[p.version]; !known {
			versions[p.version] = PackageVersion{Version: p.version, Archive: true}
		}
	}
	list := make([]PackageVersion, 0, len(versions))
	for _, v := range versions {
		list = append(list, v)
	}
	slices.SortFunc(list, func(a, b PackageVersion) int {
		if c := compareVersions(mirror.Format, b.Version, a.Version); c != 0 {
			return c
		}
		return strings.Compare(b.Version, a.Version)
	})
	out.Versions = list
	return out, nil
}

func newestOf(format string, manifest *Manifest, name string) string {
	newest := ""
	for _, p := range manifest.Packages {
		if p.Name == name && p.Arch != "source" && (newest == "" || compareVersions(format, p.Version, newest) > 0) {
			newest = p.Version
		}
	}
	return newest
}

func (m *Manager) digestOf(name, ref string) (string, error) {
	snapshot, err := m.FindSnapshot(name, ref)
	if err != nil {
		return "", err
	}
	if c, err := m.channel(name, ref); err == nil && c.Digest != "" {
		return c.Digest, nil
	}
	return snapshot.Digest, nil
}

func (m *Manager) manifestOf(name, ref string) (*Manifest, error) {
	digest, err := m.digestOf(name, ref)
	if err != nil {
		return nil, err
	}
	store, err := m.open(name)
	if err != nil {
		return nil, err
	}
	return store.readManifest(digest)
}

func (s *blobStore) savePin(entries []*entry) (string, error) {
	manifest := NewManifest()
	put := func(path string, data []byte) error {
		sum, size, err := s.put(data)
		manifest.Files[path] = File{Path: path, SHA256: sum, Size: size}
		return err
	}
	for _, e := range entries {
		manifest.Files[e.path] = File{Path: e.path, SHA256: e.sum, Size: e.size}
		if e.signature.SHA256 != "" {
			manifest.Files[e.path+".sig"] = File{Path: e.path + ".sig", SHA256: e.signature.SHA256, Size: e.signature.Size}
		}
		base := pinPrefix + e.arch + "/" + e.dir
		if err := errors.Join(put(base+"/entry", e.raw), put(base+"/files", e.fileList)); err != nil {
			return "", fmt.Errorf("keep %s: %w", e.name, err)
		}
		manifest.Packages = append(manifest.Packages, e.pkg())
	}
	return s.writeManifest(manifest)
}

func (s *blobStore) loadPin(mirror *models.PackageMirror, pin *models.PackagePin) (pinned, error) {
	out := pinned{pin: pin}
	manifest, err := s.readManifest(pin.Digest)
	if err != nil {
		return out, fmt.Errorf("the kept files of %s cannot be used: %w", pin.Name, err)
	}
	repos := map[string]string{}
	for _, d := range indexDirs(mirror) {
		repos[d.dir] = d.repo
	}
	for path, file := range manifest.Files {
		rest, ok := strings.CutPrefix(path, pinPrefix)
		if !ok || !strings.HasSuffix(rest, "/entry") {
			continue
		}
		_, dir, _ := strings.Cut(strings.TrimSuffix(rest, "/entry"), "/")
		raw, err := s.read(file.SHA256)
		if err != nil {
			return out, err
		}
		files, err := s.read(manifest.Files[strings.TrimSuffix(path, "entry")+"files"].SHA256)
		if err != nil {
			return out, err
		}
		e := &entry{dir: dir, repo: repos[dir], raw: raw, fileList: files}
		if mirror.Format == FormatPacman {
			err = e.readPacman()
			e.id = e.name + "-" + e.version
		} else {
			err = e.readRPM()
		}
		if err != nil {
			return out, err
		}
		blob := manifest.Files[e.path]
		e.sum, e.size, e.signature = blob.SHA256, blob.Size, manifest.Files[e.path+".sig"]
		out.entries = append(out.entries, e)
	}
	sort.Slice(out.entries, func(i, j int) bool { return out.entries[i].path < out.entries[j].path })
	return out, nil
}

func (s *blobStore) entriesOf(mirror *models.PackageMirror, manifest *Manifest, match func(e *entry) bool) ([]*entry, error) {
	var found []*entry
	err := s.eachEntry(mirror, manifest, func(e *entry) error {
		if match(e) {
			found = append(found, e.keep())
		}
		return nil
	})
	return found, err
}

func (s *blobStore) complete(mirror *models.PackageMirror, manifest *Manifest, entries []*entry) error {
	for _, e := range entries {
		file := manifest.Files[e.path]
		e.sum, e.size, e.signature = file.SHA256, file.Size, manifest.Files[e.path+".sig"]
		if mirror.Format == FormatRPM {
			if err := s.listRPMFiles(e); err != nil {
				return err
			}
		}
	}
	if mirror.Format != FormatPacman {
		return nil
	}
	for _, d := range indexDirs(mirror) {
		path := inDir(d.dir, d.repo+".files")
		if _, ok := manifest.Files[path]; !ok || !slices.ContainsFunc(entries, func(e *entry) bool { return e.dir == d.dir }) {
			continue
		}
		err := s.eachTarFile(manifest, path, func(header *tar.Header, r io.Reader) error {
			for _, e := range entries {
				if e.dir == d.dir && header.Name == e.id+"/files" {
					data, err := readLimited(r)
					e.fileList = data
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *blobStore) build(mirror *models.PackageMirror, base *Manifest, o *overlay, now time.Time) (string, error) {
	next := NewManifest()
	next.Verified = base.Verified
	for path, file := range base.Files {
		next.Files[path] = file
	}
	gone := map[Package]int{}
	for _, d := range indexDirs(mirror) {
		drop, add := o.drop[d.dir], o.add[d.dir]
		if len(drop) == 0 && len(add) == 0 {
			continue
		}
		var dropped []*entry
		if len(drop) > 0 {
			var err error
			if dropped, err = s.entriesOf(mirror, base, func(e *entry) bool { return e.dir == d.dir && drop[e.id] }); err != nil {
				return "", err
			}
		}
		var err error
		if mirror.Format == FormatPacman {
			err = s.rewritePacman(next, d, drop, add, now)
		} else {
			err = s.rewriteRPM(next, d, drop, add, now)
		}
		if err != nil {
			return "", err
		}
		for _, e := range dropped {
			delete(next.Files, e.path)
			delete(next.Files, e.path+".sig")
			gone[e.pkg()]++
		}
		for _, e := range add {
			next.Files[e.path] = File{Path: e.path, SHA256: e.sum, Size: e.size}
			if e.signature.SHA256 != "" {
				next.Files[e.path+".sig"] = File{Path: e.path + ".sig", SHA256: e.signature.SHA256, Size: e.signature.Size}
			}
			next.Packages = append(next.Packages, e.pkg())
		}
	}
	for _, p := range base.Packages {
		if gone[p] == 0 {
			next.Packages = append(next.Packages, p)
		}
	}
	return s.writeManifest(next)
}

type outcome struct {
	overlay   *overlay
	problems  []Problem
	unchecked int
	notes     []string
}

func (m *Manager) evaluate(ctx context.Context, mirror *models.PackageMirror, store *blobStore, base *Manifest, pins []*models.PackagePin) (*outcome, error) {
	loaded := make([]pinned, 0, len(pins))
	for _, pin := range pins {
		p, err := store.loadPin(mirror, pin)
		if err != nil {
			return nil, err
		}
		loaded = append(loaded, p)
	}
	o, err := store.overlay(mirror, base, loaded)
	if err != nil {
		return nil, err
	}
	out := &outcome{overlay: o}
	all, unchecked, err := store.problems(ctx, mirror, base, o, m.libraries)
	if err != nil {
		return nil, err
	}
	out.unchecked = unchecked
	for _, p := range all {
		if !slices.ContainsFunc(pins, func(pin *models.PackagePin) bool { return slices.Contains(pin.Accepted, p.key()) }) {
			out.problems = append(out.problems, p)
		}
	}
	for _, name := range o.gone {
		out.notes = append(out.notes, fmt.Sprintf("%s is no longer in the repositories, so it is not offered", name))
	}
	for _, e := range o.kept {
		out.notes = append(out.notes, fmt.Sprintf("There is no older %s build of %s, so machines can still get %s of that one", e.arch, e.name, e.version))
	}
	for _, name := range o.included {
		out.notes = append(out.notes, fmt.Sprintf("The channel already has this version of %s, or a newer one", name))
	}
	for _, d := range indexDirs(mirror) {
		if len(o.drop[d.dir]) == 0 && len(o.add[d.dir]) == 0 {
			continue
		}
		signed := []string{inDir(d.dir, d.repo+".db.sig")}
		if mirror.Format == FormatRPM {
			signed = []string{inDir(d.dir, "repodata/repomd.xml.asc")}
		}
		if _, ok := base.Files[signed[0]]; ok {
			out.notes = append(out.notes, fmt.Sprintf("The distribution signs the package list of %s. Bootimus has to change that list, so machines that insist on its signature will refuse it", d.dir))
		}
	}
	return out, nil
}

func (m *Manager) lockedStore(name string) (*models.PackageMirror, *blobStore, func(), error) {
	if _, err := m.Get(name); err != nil {
		return nil, nil, nil, err
	}
	unlock, err := m.lock(name)
	if err != nil {
		return nil, nil, nil, err
	}
	mirror, err := m.Get(name)
	if err != nil {
		unlock()
		return nil, nil, nil, err
	}
	store, err := m.open(name)
	if err == nil {
		err = store.prepare()
	}
	if err != nil {
		unlock()
		return nil, nil, nil, err
	}
	return mirror, store, unlock, nil
}

func pinsOf(pins []*models.PackagePin, channel string) []*models.PackagePin {
	var out []*models.PackagePin
	for _, pin := range pins {
		if pin.Channel == channel {
			out = append(out, pin)
		}
	}
	return out
}

func (m *Manager) Pin(ctx context.Context, name string, req PinRequest) (*PinReport, error) {
	if req.Kind == "" {
		req.Kind = PinHold
	}
	if req.Kind != PinHold && req.Kind != PinApprove {
		return nil, fmt.Errorf("kind must be %s or %s", PinHold, PinApprove)
	}
	req.Note = strings.TrimSpace(req.Note)
	if len(req.Note) > maxNote {
		return nil, fmt.Errorf("the note can have up to %d characters", maxNote)
	}
	if len(req.Packages) == 0 {
		return nil, errors.New("choose at least one package")
	}
	if len(req.Channels) == 0 {
		return nil, errors.New("choose at least one channel")
	}
	mirror, store, unlock, err := m.lockedStore(name)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if mirror.Format == FormatAPT && req.Kind == PinApprove {
		return nil, errors.New("apt machines only accept package lists signed by the distribution, so single packages cannot be approved; promote a snapshot instead")
	}
	snapshots, err := m.Snapshots(name)
	if err != nil {
		return nil, err
	}
	if len(snapshots) == 0 {
		return nil, fmt.Errorf("mirror %q has %w; sync it first", name, ErrEmpty)
	}
	existing, err := m.store.ListPackagePins(mirror.ID)
	if err != nil {
		return nil, fmt.Errorf("list held packages: %w", err)
	}
	var channels []*models.PackageChannel
	for _, channel := range slices.Compact(slices.Sorted(slices.Values(req.Channels))) {
		c, err := m.channel(name, channel)
		if err != nil {
			return nil, err
		}
		channels = append(channels, c)
	}
	g := &gatherer{m: m, ctx: ctx, mirror: mirror, store: store, snapshots: snapshots, manifests: map[uint]*Manifest{}, kept: map[PackageRef]gathered{}}

	report := &PinReport{Changes: []PinnedPackage{}, Problems: []Problem{}, Notes: []string{}}
	refs := []PackageRef{}
	for _, ref := range req.Packages {
		if refs, err = g.addRef(refs, ref, channels[0], req.Kind); err != nil {
			return nil, err
		}
	}
	type result struct {
		channel *models.PackageChannel
		pins    []*models.PackagePin
		base    *Manifest
		outcome *outcome
	}
	var results []result
	for round := 0; ; round++ {
		results = results[:0]
		for _, c := range channels {
			var pins []*models.PackagePin
			for _, pin := range pinsOf(existing, c.Name) {
				if !slices.ContainsFunc(refs, func(ref PackageRef) bool { return ref.Name == pin.Name }) {
					pins = append(pins, pin)
				}
			}
			for _, ref := range refs {
				pin := &models.PackagePin{MirrorID: mirror.ID, Channel: c.Name, Name: ref.Name, Version: ref.Version, Kind: req.Kind, Note: req.Note, CreatedBy: req.By, Accepted: models.StringSlice{}}
				if i := slices.IndexFunc(existing, func(old *models.PackagePin) bool { return old.Channel == c.Name && old.Name == ref.Name }); i >= 0 {
					pin.ID, pin.CreatedAt = existing[i].ID, existing[i].CreatedAt
				}
				if mirror.Format != FormatAPT {
					kept, err := g.gather(ref)
					if err != nil {
						return nil, err
					}
					pin.Digest = kept.digest
				}
				pins = append(pins, pin)
			}
			r := result{channel: c, pins: pins, outcome: &outcome{}}
			if mirror.Format != FormatAPT {
				id := snapshots[0].ID
				if c.SnapshotID != nil {
					id = *c.SnapshotID
				}
				if r.base, err = g.manifest(id); err != nil {
					return nil, err
				}
				if r.outcome, err = m.evaluate(ctx, mirror, store, r.base, pins); err != nil {
					return nil, err
				}
			}
			results = append(results, r)
		}
		var problems []Problem
		seen := map[string]bool{}
		for _, r := range results {
			for _, p := range r.outcome.problems {
				if !seen[p.key()] {
					seen[p.key()] = true
					problems = append(problems, p)
				}
			}
		}
		if err := g.suggest(problems, refs); err != nil {
			return nil, err
		}
		before := len(refs)
		if req.Complete && round < completeRounds {
			for _, p := range problems {
				if p.Suggest != nil && p.Suggest.Version != "" && !slices.ContainsFunc(refs, func(ref PackageRef) bool { return ref.Name == p.Suggest.Name }) {
					refs = append(refs, *p.Suggest)
				}
			}
			if len(refs) > maxPinned {
				return nil, fmt.Errorf("this needs more than %d other packages; promote a snapshot instead", maxPinned)
			}
		}
		if len(refs) == before {
			report.Problems = append(report.Problems, problems...)
			break
		}
	}
	report.Packages = refs
	for _, r := range results {
		report.Unchecked = max(report.Unchecked, r.outcome.unchecked)
		for _, note := range r.outcome.notes {
			if !slices.Contains(report.Notes, note) {
				report.Notes = append(report.Notes, note)
			}
		}
		if r.outcome.overlay != nil {
			for _, e := range r.outcome.overlay.added {
				if slices.ContainsFunc(refs, func(ref PackageRef) bool { return ref.Name == e.name }) {
					report.Changes = append(report.Changes, PinnedPackage{Name: e.name, Arch: e.arch, From: r.outcome.overlay.newest[e.key()], To: e.version, Channel: r.channel.Name})
				}
			}
		}
	}
	if req.Check {
		return report, nil
	}
	if len(report.Problems) > 0 && !req.Force {
		return report, &BlockedError{What: "This", Report: report}
	}
	for _, r := range results {
		if err := m.unmoved(name, r.channel); err != nil {
			return nil, err
		}
		accept(r.pins, r.outcome.problems)
		if err := m.applyPins(mirror, store, r.channel, r.base, r.outcome, r.pins, nil); err != nil {
			return nil, err
		}
	}
	return report, m.refreshPins(mirror, store)
}

func accept(pins []*models.PackagePin, problems []Problem) {
	for _, p := range problems {
		i := max(slices.IndexFunc(pins, func(pin *models.PackagePin) bool { return pin.Name == p.Because }), 0)
		if !slices.Contains(pins[i].Accepted, p.key()) {
			pins[i].Accepted = append(pins[i].Accepted, p.key())
		}
	}
}

func (m *Manager) applyPins(mirror *models.PackageMirror, store *blobStore, c *models.PackageChannel, base *Manifest, result *outcome, save []*models.PackagePin, remove []uint) error {
	digest := ""
	if c.SnapshotID != nil && result.overlay != nil && !result.overlay.empty() {
		var err error
		if digest, err = store.build(mirror, base, result.overlay, m.now().UTC()); err != nil {
			return fmt.Errorf("build the package lists of %s: %w", c.Name, err)
		}
	}
	if c.Digest != digest {
		now := m.now().UTC().Truncate(time.Second)
		c.Digest, c.MovedAt = digest, &now
	}
	if err := m.store.SavePackagePins(c, save, remove); err != nil {
		return fmt.Errorf("save held packages: %w", err)
	}
	m.routes.forget(mirror.Name)
	return nil
}

func (m *Manager) Unpin(ctx context.Context, name, channel string, packages []string, force bool) error {
	mirror, store, unlock, err := m.lockedStore(name)
	if err != nil {
		return err
	}
	defer unlock()
	c, err := m.channel(name, channel)
	if err != nil {
		return err
	}
	all, err := m.store.ListPackagePins(mirror.ID)
	if err != nil {
		return fmt.Errorf("list held packages: %w", err)
	}
	var keep []*models.PackagePin
	var remove []uint
	for _, pin := range pinsOf(all, channel) {
		if slices.Contains(packages, pin.Name) {
			remove = append(remove, pin.ID)
		} else {
			keep = append(keep, pin)
		}
	}
	if len(remove) == 0 {
		return fmt.Errorf("held package %s: %w", strings.Join(packages, ", "), ErrNotFound)
	}
	result := &outcome{}
	var base *Manifest
	if mirror.Format != FormatAPT && c.SnapshotID != nil && len(keep) > 0 {
		if base, err = m.snapshotManifest(name, store, *c.SnapshotID); err != nil {
			return err
		}
		if result, err = m.evaluate(ctx, mirror, store, base, keep); err != nil {
			return err
		}
		if len(result.problems) > 0 && !force {
			return &BlockedError{What: "This", Report: result.report()}
		}
		accept(keep, result.problems)
	}
	if err := m.unmoved(name, c); err != nil {
		return err
	}
	return m.applyPins(mirror, store, c, base, result, keep, remove)
}

func (m *Manager) unmoved(name string, c *models.PackageChannel) error {
	now, err := m.channel(name, c.Name)
	if err != nil {
		return err
	}
	if (now.SnapshotID == nil) != (c.SnapshotID == nil) || (now.SnapshotID != nil && *now.SnapshotID != *c.SnapshotID) {
		return fmt.Errorf("the channel %s moved to another snapshot in the meantime: %w", c.Name, ErrBusy)
	}
	c.Follow = now.Follow
	return nil
}

func (o *outcome) report() *PinReport {
	return &PinReport{Packages: []PackageRef{}, Changes: []PinnedPackage{}, Problems: append([]Problem{}, o.problems...), Unchecked: o.unchecked, Notes: append([]string{}, o.notes...)}
}

func (m *Manager) snapshotManifest(name string, store *blobStore, id uint) (*Manifest, error) {
	snapshot, err := m.FindSnapshot(name, fmt.Sprint(id))
	if err != nil {
		return nil, err
	}
	return store.readManifest(snapshot.Digest)
}

func (m *Manager) settle(ctx context.Context, mirror *models.PackageMirror, store *blobStore, c *models.PackageChannel, snapshot *models.PackageSnapshot, force bool) error {
	all, err := m.store.ListPackagePins(mirror.ID)
	if err != nil {
		return fmt.Errorf("list held packages: %w", err)
	}
	pins := pinsOf(all, c.Name)
	result := &outcome{}
	var base *Manifest
	var remove []uint
	if mirror.Format != FormatAPT && len(pins) > 0 {
		if err := store.prepare(); err != nil {
			return err
		}
		if base, err = store.readManifest(snapshot.Digest); err != nil {
			return err
		}
		forward := c.SnapshotID != nil && snapshot.ID > *c.SnapshotID
		offered := map[string]bool{}
		for _, p := range base.Packages {
			offered[p.Name] = true
		}
		pins = slices.DeleteFunc(pins, func(pin *models.PackagePin) bool {
			dropped := !offered[pin.Name] && snapshot.CreatedAt.After(pin.CreatedAt)
			done := forward && pin.Kind == PinApprove && (pin.Superseded || dropped)
			if done {
				remove = append(remove, pin.ID)
			}
			return done
		})
		if result, err = m.evaluate(ctx, mirror, store, base, pins); err != nil {
			return err
		}
		if len(result.problems) > 0 && !force {
			report := result.report()
			return &BlockedError{What: fmt.Sprintf("Moving %s to snapshot %d with its held and approved packages", c.Name, snapshot.ID), Report: report}
		}
		accept(pins, result.problems)
		for _, pin := range pins {
			pin.Superseded = result.overlay.superseded[pin.ID]
		}
	}
	moved := c.SnapshotID == nil || *c.SnapshotID != snapshot.ID
	if moved {
		now := m.now().UTC().Truncate(time.Second)
		c.PreviousID, c.SnapshotID, c.MovedAt = c.SnapshotID, &snapshot.ID, &now
	}
	c.Blocked = ""
	return m.applyPins(mirror, store, c, base, result, pins, remove)
}

func (m *Manager) refreshPins(mirror *models.PackageMirror, store *blobStore) error {
	pins, err := m.store.ListPackagePins(mirror.ID)
	if err != nil || len(pins) == 0 {
		return err
	}
	_, latest, err := m.latest(mirror, store)
	if err != nil || latest == nil {
		return err
	}
	newest := map[string]string{}
	for _, pin := range pins {
		newest[pin.Name] = ""
	}
	for _, p := range latest.Packages {
		if current, wanted := newest[p.Name]; wanted && (current == "" || compareVersions(mirror.Format, p.Version, current) > 0) {
			newest[p.Name] = p.Version
		}
	}
	var changed []*models.PackagePin
	for _, pin := range pins {
		if pin.Newest != newest[pin.Name] {
			pin.Newest = newest[pin.Name]
			changed = append(changed, pin)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return m.store.SavePackagePins(nil, changed, nil)
}

type gathered struct {
	digest   string
	snapshot uint
}

type gatherer struct {
	m         *Manager
	ctx       context.Context
	mirror    *models.PackageMirror
	store     *blobStore
	snapshots []*models.PackageSnapshot
	manifests map[uint]*Manifest
	kept      map[PackageRef]gathered
	names     map[string]bool
}

func (g *gatherer) manifest(id uint) (*Manifest, error) {
	if known := g.manifests[id]; known != nil {
		return known, nil
	}
	for _, snapshot := range g.snapshots {
		if snapshot.ID == id {
			manifest, err := g.store.readManifest(snapshot.Digest)
			if err != nil {
				return nil, fmt.Errorf("snapshot %d cannot be used: %w", id, err)
			}
			g.manifests[id] = manifest
			return manifest, nil
		}
	}
	return nil, fmt.Errorf("snapshot %d: %w", id, ErrNotFound)
}

func (g *gatherer) version(manifest *Manifest, name string) string {
	return newestOf(g.mirror.Format, manifest, name)
}

func (g *gatherer) addRef(refs []PackageRef, ref PackageRef, c *models.PackageChannel, kind string) ([]PackageRef, error) {
	ref.Name, ref.Version = strings.TrimSpace(ref.Name), strings.TrimSpace(ref.Version)
	if slices.ContainsFunc(refs, func(other PackageRef) bool { return other.Name == ref.Name }) {
		return refs, nil
	}
	known := ""
	for _, snapshot := range g.snapshots {
		manifest, err := g.manifest(snapshot.ID)
		if err != nil {
			continue
		}
		if known = g.version(manifest, ref.Name); known != "" {
			break
		}
	}
	if known == "" {
		return nil, fmt.Errorf("package %q: %w in this mirror", ref.Name, ErrNotFound)
	}
	if ref.Version == "" {
		ref.Version = known
		if kind == PinHold && c.SnapshotID != nil {
			current, err := g.m.manifestOf(g.mirror.Name, c.Name)
			if err != nil {
				return nil, err
			}
			if version := g.version(current, ref.Name); version != "" {
				ref.Version = version
			}
		}
	}
	return append(refs, ref), nil
}

func (g *gatherer) gather(ref PackageRef) (gathered, error) {
	if known, ok := g.kept[ref]; ok {
		return known, nil
	}
	var current []*entry
	for _, snapshot := range g.snapshots {
		manifest, err := g.manifest(snapshot.ID)
		if err != nil || !slices.ContainsFunc(manifest.Packages, func(p Package) bool { return p.Name == ref.Name && p.Version == ref.Version }) {
			continue
		}
		entries, err := g.store.entriesOf(g.mirror, manifest, func(e *entry) bool { return e.name == ref.Name && e.version == ref.Version })
		if err != nil {
			return gathered{}, err
		}
		if err := g.store.complete(g.mirror, manifest, entries); err != nil {
			return gathered{}, err
		}
		return g.keep(ref, entries, snapshot.ID)
	}
	for _, snapshot := range g.snapshots {
		manifest, err := g.manifest(snapshot.ID)
		if err != nil {
			continue
		}
		if current, err = g.store.entriesOf(g.mirror, manifest, func(e *entry) bool { return e.name == ref.Name }); err != nil {
			return gathered{}, err
		}
		if len(current) > 0 {
			break
		}
	}
	entries, err := g.m.fromArchive(g.ctx, g.mirror, g.store, current, ref)
	if err != nil {
		return gathered{}, err
	}
	if len(entries) == 0 {
		return gathered{}, fmt.Errorf("%s %s is %w in any snapshot or in the archive of older packages", ref.Name, ref.Version, ErrNotFound)
	}
	return g.keep(ref, entries, 0)
}

func (g *gatherer) keep(ref PackageRef, entries []*entry, snapshot uint) (gathered, error) {
	digest, err := g.store.savePin(entries)
	if err != nil {
		return gathered{}, err
	}
	g.kept[ref] = gathered{digest: digest, snapshot: snapshot}
	return g.kept[ref], nil
}

func (g *gatherer) offered(name string) bool {
	if g.names == nil {
		g.names = map[string]bool{}
		for _, snapshot := range g.snapshots {
			manifest, err := g.manifest(snapshot.ID)
			if err != nil {
				continue
			}
			for _, p := range manifest.Packages {
				g.names[p.Name] = true
			}
		}
	}
	return g.names[name]
}

func (g *gatherer) suggest(problems []Problem, refs []PackageRef) error {
	if len(problems) == 0 {
		return nil
	}
	var donors []uint
	for _, ref := range refs {
		if from := g.kept[ref].snapshot; from != 0 && !slices.Contains(donors, from) {
			donors = append(donors, from)
		}
	}
	for i := range problems {
		p := &problems[i]
		if p.Kind != ProblemMissing {
			p.Suggest = &PackageRef{Name: p.Package}
		} else if p.library == "" && p.relation.Op == "=" && strings.Contains(p.relation.Version, "-") && g.offered(p.relation.Name) {
			p.Suggest = &PackageRef{Name: p.relation.Name, Version: p.relation.Version}
		}
	}
	for _, id := range donors {
		manifest, err := g.manifest(id)
		if err != nil {
			return err
		}
		wanted := map[string][]*Problem{}
		for i := range problems {
			p := &problems[i]
			if p.Kind == ProblemMissing && p.library == "" {
				wanted[p.relation.Name] = append(wanted[p.relation.Name], p)
			}
			if p.Kind != ProblemMissing && p.Suggest.Version == "" {
				if version := g.version(manifest, p.Package); version != p.Version {
					p.Suggest.Version = version
				}
			}
		}
		if len(wanted) == 0 {
			continue
		}
		err = g.store.eachEntry(g.mirror, manifest, func(e *entry) error {
			e.load(g.mirror.Format)
			for _, r := range e.provides {
				for _, p := range wanted[r.Name] {
					better := p.Suggest == nil || p.Suggest.Name == r.Name && e.name == r.Name
					if p.relation.accepts(g.mirror.Format, r.Version) && better {
						p.Suggest = &PackageRef{Name: e.name, Version: e.version}
					}
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	for i := range problems {
		p := &problems[i]
		if p.Suggest == nil || p.Suggest.Name == "" {
			continue
		}
		if slices.ContainsFunc(refs, func(ref PackageRef) bool { return ref.Name == p.Suggest.Name }) {
			p.Suggest = nil
			continue
		}
		if !g.offered(p.Suggest.Name) {
			p.Suggest = nil
		}
	}
	return nil
}

func aptPreferences(m *models.PackageMirror, pins []*models.PackagePin) *ClientFile {
	var out bytes.Buffer
	for _, pin := range pins {
		if out.Len() > 0 {
			out.WriteString("\n")
		}
		if pin.Note != "" {
			fmt.Fprintf(&out, "Explanation: %s\n", strings.Join(strings.Fields(pin.Note), " "))
		}
		fmt.Fprintf(&out, "Package: %s\nPin: version %s\nPin-Priority: 1001\n\nPackage: %s\nPin: release *\nPin-Priority: -1\n", pin.Name, pin.Version, pin.Name)
	}
	if out.Len() == 0 {
		return nil
	}
	return &ClientFile{
		Path:    "/etc/apt/preferences.d/" + m.Name + "-holds",
		Content: out.String(),
		Note:    "Holds these packages at the version you chose. Copy it again after you hold or release a package, and delete it when nothing is held.",
	}
}
