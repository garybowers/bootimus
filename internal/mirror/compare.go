package mirror

import (
	"slices"
	"sort"
	"strings"
)

type Change struct {
	Repo string `json:"repo"`
	Name string `json:"name"`
	Arch string `json:"arch"`
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
}

type Changes struct {
	Added   []Change `json:"added"`
	Removed []Change `json:"removed"`
	Changed []Change `json:"changed"`
}

func (m *Manager) Compare(name, from, to string) (*Changes, error) {
	old, err := m.FindSnapshot(name, from)
	if err != nil {
		return nil, err
	}
	next, err := m.FindSnapshot(name, to)
	if err != nil {
		return nil, err
	}
	store, err := m.open(name)
	if err != nil {
		return nil, err
	}
	oldManifest, err := store.readManifest(old.Digest)
	if err != nil {
		return nil, err
	}
	nextManifest, err := store.readManifest(next.Digest)
	if err != nil {
		return nil, err
	}
	return compare(oldManifest, nextManifest), nil
}

func compare(old, next *Manifest) *Changes {
	changes := &Changes{Added: []Change{}, Removed: []Change{}, Changed: []Change{}}
	before, after := versions(old), versions(next)
	for key, to := range after {
		from, existed := before[key]
		switch {
		case !existed:
			key.To = to
			changes.Added = append(changes.Added, key)
		case from != to:
			key.From, key.To = from, to
			changes.Changed = append(changes.Changed, key)
		}
	}
	for key, from := range before {
		if _, kept := after[key]; !kept {
			key.From = from
			changes.Removed = append(changes.Removed, key)
		}
	}
	for _, list := range [][]Change{changes.Added, changes.Removed, changes.Changed} {
		sort.Slice(list, func(i, j int) bool {
			a, b := list[i], list[j]
			if a.Name != b.Name {
				return a.Name < b.Name
			}
			if a.Repo != b.Repo {
				return a.Repo < b.Repo
			}
			return a.Arch < b.Arch
		})
	}
	return changes
}

func versions(m *Manifest) map[Change]string {
	found := map[Change][]string{}
	for _, p := range m.Packages {
		key := Change{Repo: p.Repo, Name: p.Name, Arch: p.Arch}
		if !slices.Contains(found[key], p.Version) {
			found[key] = append(found[key], p.Version)
		}
	}
	joined := make(map[Change]string, len(found))
	for key, list := range found {
		sort.Strings(list)
		joined[key] = strings.Join(list, ", ")
	}
	return joined
}
