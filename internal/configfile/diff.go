package configfile

import (
	"fmt"
	"reflect"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const (
	ActionAdd    = "add"
	ActionChange = "change"
	ActionDelete = "delete"

	longestShownValue = 200
)

type Item struct {
	Section string `json:"section"`
	Key     string `json:"key"`
	Name    string `json:"name"`
}

type Change struct {
	Item
	Action string        `json:"action"`
	Fields []FieldChange `json:"fields,omitempty"`
}

type FieldChange struct {
	Field string `json:"field"`
	From  string `json:"from"`
	To    string `json:"to"`
	Long  bool   `json:"long,omitempty"`
}

type entry struct {
	Item
	copy  int
	value interface{}
}

type section struct {
	name    string
	entries []entry
}

func list[T any](name string, items []T, identify func(T) (key, label string)) section {
	s := section{name: name}
	seen := map[string]int{}
	for _, item := range items {
		key, label := identify(item)
		seen[key]++
		s.entries = append(s.entries, entry{Item: Item{Section: name, Key: key, Name: orText(label, key)}, copy: seen[key], value: item})
	}
	return s
}

func (e entry) id() string { return fmt.Sprintf("%d/%s", e.copy, e.Key) }

func named(name string) (string, string) { return name, name }

func (d *Document) sections() []section {
	single := func(name string, present bool, value interface{}) section {
		s := section{name: name}
		if present {
			s.entries = []entry{{Item: Item{Section: name, Key: name, Name: name}, copy: 1, value: value}}
		}
		return s
	}
	return []section{
		list("clients", d.Clients, func(c Client) (string, string) { return c.MAC, c.Name }),
		list("client_groups", d.ClientGroups, func(g ClientGroup) (string, string) { return named(g.Name) }),
		list("deployment_profiles", d.DeploymentProfiles, func(p DeploymentProfile) (string, string) { return named(p.Name) }),
		list("enrolment_rules", d.EnrolmentRules, func(r EnrolmentRule) (string, string) { return named(r.Name) }),
		list("schedules", d.Schedules, func(s Schedule) (string, string) { return named(s.Name) }),
		list("images", d.Images, func(i Image) (string, string) { return i.Filename, i.Name }),
		list("image_groups", d.ImageGroups, func(g ImageGroup) (string, string) { return named(g.Path) }),
		single("menu", d.Menu != nil, d.Menu),
		list("san_targets", d.SANTargets, func(t SANTarget) (string, string) { return named(t.Name) }),
		list("tools", d.Tools, func(t Tool) (string, string) { return named(t.Name) }),
		list("distro_profiles", d.DistroProfiles, func(p DistroProfile) (string, string) { return p.ID, p.DisplayName }),
		list("mirrors", d.Mirrors, func(m Mirror) (string, string) { return named(m.Name) }),
		single("housekeeping", d.Housekeeping != nil, d.Housekeeping),
		list("auto_install_files", d.AutoInstallFiles, func(f AutoInstallFile) (string, string) { return named(f.Path) }),
	}
}

func diff(before, after *Document) ([]Change, error) {
	changes := []Change{}
	old, updated := before.sections(), after.sections()
	for i := range updated {
		previous := map[string]entry{}
		for _, e := range old[i].entries {
			previous[e.id()] = e
		}
		for _, e := range updated[i].entries {
			was, known := previous[e.id()]
			if !known {
				changes = append(changes, Change{Item: e.Item, Action: ActionAdd})
				continue
			}
			delete(previous, e.id())
			fields, err := compare(was.value, e.value)
			if err != nil {
				return nil, err
			}
			if len(fields) > 0 {
				changes = append(changes, Change{Item: e.Item, Action: ActionChange, Fields: fields})
			}
		}
		for _, e := range old[i].entries {
			if _, gone := previous[e.id()]; gone {
				changes = append(changes, Change{Item: e.Item, Action: ActionDelete})
			}
		}
	}
	return changes, nil
}

type field struct {
	name, value string
}

func compare(before, after interface{}) ([]FieldChange, error) {
	old, err := flatten(before)
	if err != nil {
		return nil, err
	}
	updated, err := flatten(after)
	if err != nil {
		return nil, err
	}
	was := map[string]string{}
	for _, f := range old {
		was[f.name] = f.value
	}
	is := map[string]bool{}
	var changes []FieldChange
	for _, f := range updated {
		is[f.name] = true
		if was[f.name] != f.value {
			changes = append(changes, fieldChange(f.name, was[f.name], f.value))
		}
	}
	for _, f := range old {
		if !is[f.name] && f.value != "" {
			changes = append(changes, fieldChange(f.name, f.value, ""))
		}
	}
	return changes, nil
}

func fieldChange(name, from, to string) FieldChange {
	for _, value := range []string{from, to} {
		if strings.Contains(value, "\n") || utf8.RuneCountInString(value) > longestShownValue {
			return FieldChange{Field: name, Long: true}
		}
	}
	return FieldChange{Field: name, From: from, To: to}
}

func flatten(value interface{}) ([]field, error) {
	node, err := encodeNode(reflect.ValueOf(value))
	if err != nil {
		return nil, err
	}
	var fields []field
	var walk func(prefix string, node *yaml.Node) error
	walk = func(prefix string, node *yaml.Node) error {
		switch node.Kind {
		case yaml.MappingNode:
			for i := 0; i+1 < len(node.Content); i += 2 {
				name := node.Content[i].Value
				if prefix != "" {
					name = prefix + "." + name
				}
				if err := walk(name, node.Content[i+1]); err != nil {
					return err
				}
			}
			return nil
		case yaml.SequenceNode:
			parts := make([]string, 0, len(node.Content))
			for _, child := range node.Content {
				if child.Kind == yaml.ScalarNode {
					parts = append(parts, child.Value)
					continue
				}
				child.Style = yaml.FlowStyle
				text, err := yaml.Marshal(child)
				if err != nil {
					return fmt.Errorf("compare configuration: %w", err)
				}
				parts = append(parts, strings.Join(strings.Fields(string(text)), " "))
			}
			fields = append(fields, field{prefix, strings.Join(parts, ", ")})
			return nil
		}
		fields = append(fields, field{prefix, node.Value})
		return nil
	}
	return fields, walk("", node)
}

func orText(text, fallback string) string {
	if text == "" {
		return fallback
	}
	return text
}
