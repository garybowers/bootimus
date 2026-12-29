package mirror

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"bootimus/internal/models"
)

const (
	ProblemBreaks   = "breaks"
	ProblemMissing  = "missing"
	ProblemConflict = "conflict"

	librarySearchTime = 45 * time.Second
	librarySearchers  = 3
)

type PackageRef struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

type Problem struct {
	Kind    string      `json:"kind"`
	Package string      `json:"package"`
	Version string      `json:"version"`
	Needs   string      `json:"needs"`
	Because string      `json:"because"`
	Suggest *PackageRef `json:"suggest,omitempty"`

	relation relation
	library  string
}

func (p Problem) key() string {
	name := p.relation.Name
	if p.library != "" {
		name = p.library
	}
	return p.Kind + " " + p.Package + " " + name
}

type overlay struct {
	drop       map[string]map[string]bool
	add        map[string][]*entry
	removed    []*entry
	added      []*entry
	newest     map[string]string
	superseded map[uint]bool
	gone       []string
	included   []string
	kept       []*entry
}

type pinned struct {
	pin     *models.PackagePin
	entries []*entry
}

func (s *blobStore) overlay(mirror *models.PackageMirror, base *Manifest, pins []pinned) (*overlay, error) {
	o := &overlay{drop: map[string]map[string]bool{}, add: map[string][]*entry{}, newest: map[string]string{}, superseded: map[uint]bool{}}
	byName := map[string][]*entry{}
	for _, p := range pins {
		byName[p.pin.Name] = nil
	}
	err := s.eachEntry(mirror, base, func(e *entry) error {
		if current, ok := o.newest[e.key()]; !ok || compareVersions(mirror.Format, e.version, current) > 0 {
			o.newest[e.key()] = e.version
		}
		if _, wanted := byName[e.name]; wanted {
			byName[e.name] = append(byName[e.name], e.keep())
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	dirs := map[string]bool{}
	var fallback indexDir
	for _, d := range indexDirs(mirror) {
		dirs[d.dir] = true
		fallback = d
	}
	for _, p := range pins {
		current := byName[p.pin.Name]
		if p.pin.Kind == PinHold && len(current) == 0 {
			o.gone = append(o.gone, p.pin.Name)
			continue
		}
		if p.pin.Kind == PinApprove && len(current) > 0 && slices.ContainsFunc(current, func(e *entry) bool {
			return compareVersions(mirror.Format, e.version, p.pin.Version) >= 0
		}) {
			o.superseded[p.pin.ID] = true
			o.included = append(o.included, p.pin.Name)
			continue
		}
		have := map[string]bool{}
		replaced := map[string]bool{}
		for _, e := range p.entries {
			replaced[e.arch] = true
		}
		for _, e := range current {
			if compareVersions(mirror.Format, e.version, p.pin.Version) <= 0 {
				replaced[e.arch] = true
			}
		}
		for _, e := range current {
			c := compareVersions(mirror.Format, e.version, p.pin.Version)
			if c > 0 && !replaced[e.arch] && !replaced["noarch"] && !replaced["any"] && e.arch != "noarch" && e.arch != "any" {
				o.kept = append(o.kept, e)
				continue
			}
			if c > 0 || (c != 0 && mirror.Format == FormatPacman) {
				if o.drop[e.dir] == nil {
					o.drop[e.dir] = map[string]bool{}
				}
				o.drop[e.dir][e.id] = true
				if o.newest[e.key()] == e.version {
					o.removed = append(o.removed, e)
				}
				continue
			}
			if c == 0 {
				have[e.arch] = true
			}
		}
		for _, e := range p.entries {
			if have[e.arch] {
				continue
			}
			if !dirs[e.dir] {
				moved := *e
				moved.path = inDir(fallback.dir, strings.TrimPrefix(e.path, e.dir+"/"))
				moved.dir, moved.repo = fallback.dir, fallback.repo
				e = &moved
			}
			o.add[e.dir] = append(o.add[e.dir], e)
			o.added = append(o.added, e)
			for _, old := range current {
				if old.key() == e.key() && o.newest[e.key()] == old.version && !slices.Contains(o.removed, old) {
					o.removed = append(o.removed, old)
				}
			}
		}
		o.added = append(o.added, o.fallbacks(mirror.Format, p.pin.Name, current)...)
	}
	return o, nil
}

func (o *overlay) fallbacks(format, name string, current []*entry) []*entry {
	left := map[string]*entry{}
	for _, e := range current {
		if o.drop[e.dir][e.id] || e.version == o.newest[e.key()] {
			continue
		}
		if best := left[e.key()]; best == nil || compareVersions(format, e.version, best.version) > 0 {
			left[e.key()] = e
		}
	}
	var found []*entry
	for _, e := range o.removed {
		if e.name != name || left[e.key()] == nil || slices.ContainsFunc(o.added, func(a *entry) bool { return a.key() == e.key() }) {
			continue
		}
		found = append(found, left[e.key()])
	}
	return found
}

func (o *overlay) empty() bool { return len(o.drop) == 0 && len(o.add) == 0 }

type provider struct {
	version string
	before  bool
	after   bool
}

type dependencies struct {
	format    string
	providers map[string][]provider
}

func (d *dependencies) met(r relation, before bool) bool {
	return slices.ContainsFunc(d.providers[r.Name], func(p provider) bool {
		return (before && p.before || !before && p.after) && r.accepts(d.format, p.version)
	})
}

func (s *blobStore) problems(ctx context.Context, mirror *models.PackageMirror, base *Manifest, o *overlay, scan *libraryCache) ([]Problem, int, error) {
	if len(o.removed) == 0 && len(o.added) == 0 {
		return nil, 0, nil
	}
	d := &dependencies{format: mirror.Format, providers: map[string][]provider{}}
	lost, gained := map[string]string{}, map[string]string{}
	for _, e := range o.removed {
		e.load(mirror.Format)
		for _, r := range e.provides {
			lost[r.Name] = e.name
		}
		for _, f := range e.files {
			lost[f] = e.name
		}
	}
	names := map[string]bool{}
	for _, e := range o.added {
		e.load(mirror.Format)
		for _, r := range e.provides {
			gained[r.Name] = e.name
		}
		for _, r := range slices.Concat(e.requires, e.conflicts) {
			names[r.Name] = true
		}
	}
	for name := range lost {
		names[name] = true
	}
	for name := range gained {
		names[name] = true
	}
	provide := func(e *entry, before, after bool) {
		for _, r := range e.provides {
			if names[r.Name] {
				d.providers[r.Name] = append(d.providers[r.Name], provider{r.Version, before, after})
			}
		}
		for _, f := range e.files {
			if names[f] {
				d.providers[f] = append(d.providers[f], provider{"", before, after})
			}
		}
	}
	type user struct {
		entry *entry
		uses  []relation
		bars  []relation
	}
	var users []user
	var suppliers []*entry
	needed := map[string]bool{}
	for _, e := range o.added {
		for _, r := range e.requires {
			needed[r.Name] = true
		}
	}
	changed := map[string]bool{}
	for _, e := range slices.Concat(o.removed, o.added) {
		changed[e.key()] = true
	}
	for _, e := range o.removed {
		provide(e, true, false)
	}
	for _, e := range o.added {
		provide(e, false, true)
	}
	err := s.eachEntry(mirror, base, func(e *entry) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if changed[e.key()] || o.newest[e.key()] != e.version {
			return nil
		}
		e.load(mirror.Format)
		provide(e, true, true)
		if mirror.Format == FormatPacman && slices.ContainsFunc(e.provides, func(r relation) bool { return needed[r.Name] }) {
			suppliers = append(suppliers, e.keep())
		}
		u := user{}
		for _, r := range e.requires {
			if _, ok := lost[r.Name]; ok {
				u.uses = append(u.uses, r)
			}
		}
		for _, r := range e.conflicts {
			if _, ok := gained[r.Name]; ok && r.Op != "" {
				u.bars = append(u.bars, r)
			}
		}
		if len(u.uses)+len(u.bars) > 0 {
			u.entry = e.keep()
			users = append(users, u)
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}

	var found []Problem
	seen := map[string]bool{}
	report := func(p Problem) {
		if !seen[p.key()] {
			seen[p.key()] = true
			found = append(found, p)
		}
	}
	for _, u := range users {
		for _, r := range u.uses {
			if d.met(r, true) && !d.met(r, false) {
				report(Problem{Kind: ProblemBreaks, Package: u.entry.name, Version: u.entry.version, Needs: r.String(), Because: lost[r.Name], relation: r})
			}
		}
		for _, r := range u.bars {
			if !d.met(r, true) && d.met(r, false) {
				report(Problem{Kind: ProblemConflict, Package: u.entry.name, Version: u.entry.version, Needs: r.String(), Because: gained[r.Name], relation: r})
			}
		}
	}
	unknown := map[string]bool{}
	for _, e := range o.removed {
		for _, r := range e.requires {
			if !d.met(r, true) {
				unknown[r.Name] = true
			}
		}
	}
	for _, e := range o.added {
		for _, r := range e.requires {
			if !d.met(r, false) && !unknown[r.Name] && !strings.HasPrefix(r.Name, "/") {
				report(Problem{Kind: ProblemMissing, Package: e.name, Version: e.version, Needs: r.String(), Because: e.name, relation: r})
			}
		}
		for _, r := range e.conflicts {
			if r.Op != "" && !d.met(r, true) && d.met(r, false) {
				report(Problem{Kind: ProblemConflict, Package: e.name, Version: e.version, Needs: r.String(), Because: e.name, relation: r})
			}
		}
	}
	unchecked := 0
	if mirror.Format == FormatPacman && scan != nil {
		var direct []*entry
		for _, u := range users {
			if len(u.uses) > 0 && !slices.ContainsFunc(found, func(p Problem) bool { return p.Package == u.entry.name }) {
				direct = append(direct, u.entry)
			}
		}
		libraryProblems, skipped, err := s.libraryProblems(ctx, base, o, direct, suppliers, scan)
		if err != nil {
			return nil, 0, err
		}
		unchecked = skipped
		for _, p := range libraryProblems {
			report(p)
		}
	}
	slices.SortStableFunc(found, func(a, b Problem) int { return strings.Compare(a.Package, b.Package) })
	return found, unchecked, nil
}

type libraryCache struct {
	mu    sync.Mutex
	found map[string]*libraries
	limit time.Duration
}

func newLibraryCache() *libraryCache {
	return &libraryCache{found: map[string]*libraries{}, limit: librarySearchTime}
}

func (c *libraryCache) of(ctx context.Context, s *blobStore, sum string) (*libraries, error) {
	c.mu.Lock()
	known := c.found[sum]
	c.mu.Unlock()
	if known != nil {
		return known, nil
	}
	read, err := s.libraries(ctx, sum)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.found[sum] = read
	c.mu.Unlock()
	return read, nil
}

func (s *blobStore) libraryProblems(ctx context.Context, base *Manifest, o *overlay, direct, suppliers []*entry, scan *libraryCache) ([]Problem, int, error) {
	before, after := &libraries{offers: map[string]bool{}, needs: map[string]bool{}}, &libraries{offers: map[string]bool{}, needs: map[string]bool{}}
	owner := map[string]string{}
	unchecked := 0
	for _, side := range []struct {
		entries []*entry
		into    *libraries
	}{{o.removed, before}, {o.added, after}} {
		for _, e := range side.entries {
			sum := e.blob(base)
			if sum == "" {
				continue
			}
			read, err := scan.of(ctx, s, sum)
			if err != nil {
				return nil, 0, err
			}
			if read.skipped {
				unchecked++
			}
			for name := range read.offers {
				side.into.offers[name] = true
				if owner[name] == "" {
					owner[name] = e.name
				}
			}
			maps.Copy(side.into.needs, read.needs)
		}
	}
	var found []Problem
	lost := map[string]bool{}
	for name := range before.offers {
		if !after.offers[name] {
			lost[name] = true
		}
	}
	if len(lost) > 0 {
		limited, cancel := context.WithTimeout(ctx, scan.limit)
		defer cancel()
		var mu sync.Mutex
		var wg sync.WaitGroup
		queue := make(chan *entry)
		for range librarySearchers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for e := range queue {
					read, err := scan.of(limited, s, e.blob(base))
					mu.Lock()
					if err != nil || read.skipped {
						unchecked++
					}
					if err == nil {
						for _, name := range slices.Sorted(maps.Keys(read.needs)) {
							if lost[name] {
								found = append(found, Problem{Kind: ProblemBreaks, Package: e.name, Version: e.version, Needs: name, Because: owner[name], library: name})
							}
						}
					}
					mu.Unlock()
				}
			}()
		}
		for _, e := range direct {
			queue <- e
		}
		close(queue)
		wg.Wait()
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
	}
	extra := map[string]bool{}
	for name := range after.needs {
		if !before.needs[name] && !after.offers[name] {
			extra[name] = true
		}
	}
	if len(extra) > 0 && len(before.needs) > 0 {
		if err := s.dropAvailable(ctx, base, suppliers, extra, before.needs, scan); err != nil && !errors.Is(err, context.DeadlineExceeded) {
			return nil, 0, err
		}
		for _, name := range slices.Sorted(maps.Keys(extra)) {
			for _, e := range o.added {
				read, err := scan.of(ctx, s, e.blob(base))
				if err == nil && read.needs[name] {
					found = append(found, Problem{Kind: ProblemMissing, Package: e.name, Version: e.version, Needs: name, Because: e.name, library: name})
				}
			}
		}
	}
	return found, unchecked, nil
}

func libraryStem(name string) string {
	stem, _, _ := strings.Cut(name, ".so")
	return stem
}

func (s *blobStore) dropAvailable(ctx context.Context, base *Manifest, suppliers []*entry, wanted, known map[string]bool, scan *libraryCache) error {
	stems := map[string]bool{}
	for name := range known {
		stems[libraryStem(name)] = true
	}
	maps.DeleteFunc(wanted, func(name string, _ bool) bool { return !stems[libraryStem(name)] })
	for _, e := range suppliers {
		if len(wanted) == 0 {
			return nil
		}
		read, err := scan.of(ctx, s, e.blob(base))
		if err != nil {
			return err
		}
		maps.DeleteFunc(wanted, func(name string, _ bool) bool { return read.offers[name] })
	}
	return nil
}

func (e *entry) blob(m *Manifest) string {
	if e.sum != "" {
		return e.sum
	}
	return m.Files[e.path].SHA256
}
