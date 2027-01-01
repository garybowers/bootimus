package configfile

import (
	"fmt"
	"slices"
	"strings"

	"bootimus/internal/models"
)

type removal struct {
	section string
	present bool
	kept    func(entry) bool
	remove  func(entry) error
}

func (im *importer) findExtra() error {
	rules, err := im.store.ListEnrolmentRules()
	if err != nil {
		return err
	}
	schedules, err := storedSchedules(im.store)
	if err != nil {
		return err
	}
	tools, err := im.store.ListBootTools()
	if err != nil {
		return err
	}
	clients, err := im.store.ListClients()
	if err != nil {
		return err
	}
	node := func(e entry) bool {
		return slices.ContainsFunc(clients, func(c *models.Client) bool { return c.MACAddress == e.Key && c.ClusterID != nil })
	}
	ruleNames := func(r *models.EnrolmentRule) string { return r.Name }
	scheduleNames := func(t *models.ScheduledTask) string { return t.Name }
	tool := func(e entry) *models.BootTool {
		return tools[slices.IndexFunc(tools, func(t *models.BootTool) bool { return t.Name == e.Key })]
	}
	d := im.document
	removals := []removal{
		{"enrolment_rules", d.EnrolmentRules != nil, nil, func(e entry) error {
			return im.store.DeleteEnrolmentRule(nth(rules, ruleNames, e).ID)
		}},
		{"schedules", d.Schedules != nil, nil, func(e entry) error {
			return im.store.DeleteScheduledTask(nth(schedules, scheduleNames, e).ID)
		}},
		{"clients", d.Clients != nil, node, func(e entry) error { return im.store.DeleteClient(e.Key) }},
		{"client_groups", d.ClientGroups != nil, nil, func(e entry) error { return im.store.DeleteClientGroup(im.clientGroups[e.Key]) }},
		{"deployment_profiles", d.DeploymentProfiles != nil, nil, func(e entry) error { return im.store.DeleteDeploymentProfile(im.profiles[e.Key]) }},
		{"images", d.Images != nil, func(e entry) bool { return im.onDisk(e.Key) }, func(e entry) error { return im.store.DeleteImage(e.Key) }},
		{"image_groups", d.ImageGroups != nil, nil, func(e entry) error { return im.store.DeleteImageGroup(im.imageGroups[e.Key]) }},
		{"san_targets", d.SANTargets != nil, nil, func(e entry) error { return im.store.DeleteSANTarget(im.sanTargets[e.Key]) }},
		{"tools", d.Tools != nil, func(e entry) bool { return tool(e).Downloaded }, func(e entry) error { return im.store.DeleteBootTool(e.Key) }},
		{"distro_profiles", d.DistroProfiles != nil, nil, func(e entry) error { return im.store.DeleteDistroProfile(e.Key) }},
		{"mirrors", d.Mirrors != nil, func(entry) bool { return true }, nil},
	}
	for _, r := range removals {
		if !r.present {
			continue
		}
		extra := im.notInFile(r.section)
		if r.section == "image_groups" {
			slices.SortStableFunc(extra, func(a, b entry) int { return strings.Count(b.Key, "/") - strings.Count(a.Key, "/") })
		}
		for _, e := range extra {
			if r.section == "tools" && !tool(e).Custom {
				continue
			}
			if r.kept != nil && r.kept(e) {
				im.kept = append(im.kept, e.Item)
				continue
			}
			im.extra = append(im.extra, e.Item)
			if !im.options.Prune {
				continue
			}
			if err := r.remove(e); err != nil {
				return fmt.Errorf("delete %s %s: %w", r.section, e.Key, err)
			}
		}
	}
	return nil
}

func (im *importer) notInFile(name string) []entry {
	find := func(d *Document) []entry {
		sections := d.sections()
		return sections[slices.IndexFunc(sections, func(s section) bool { return s.name == name })].entries
	}
	wanted := map[string]bool{}
	for _, e := range find(im.document) {
		wanted[e.id()] = true
	}
	return slices.DeleteFunc(find(im.before.document), func(e entry) bool { return wanted[e.id()] })
}

func nth[T any](items []T, name func(T) string, e entry) T {
	var found T
	count := 0
	for _, item := range items {
		if name(item) == e.Key {
			if count++; count == e.copy {
				return item
			}
		}
	}
	return found
}
