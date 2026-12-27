package server

import (
	"fmt"
	"strings"

	"bootimus/internal/menulayout"
	"bootimus/internal/models"
	"bootimus/internal/tools"
)

type arrangedMenus struct {
	mb      *MenuBuilder
	groups  map[uint]*models.ImageGroup
	parents map[uint]uint
	images  map[uint][]*models.Image
	tools   map[string]tools.EnabledTool
	owners  map[string]uint
	spare   []tools.EnabledTool
	visible map[uint]bool
}

func (s *Server) occupiedGroups() (map[uint]bool, error) {
	images, err := s.config.Storage.ListImages()
	if err != nil {
		return nil, err
	}
	occupied := map[uint]bool{}
	for _, image := range images {
		if image.GroupID != nil {
			occupied[*image.GroupID] = true
		}
	}
	return occupied, nil
}

func (mb *MenuBuilder) isArranged() bool {
	if mb.theme != nil && len(mb.theme.MenuEntries) > 0 {
		return true
	}
	for _, group := range mb.groups {
		if len(group.MenuEntries) > 0 {
			return true
		}
	}
	return false
}

func (mb *MenuBuilder) prepareLayout() {
	parentIDs := make(map[uint]*uint, len(mb.groups))
	for _, group := range mb.groups {
		parentIDs[group.ID] = group.ParentID
	}
	parents := menulayout.Parents(parentIDs)
	if menulayout.Loops(parentIDs) {
		groups := make([]*models.ImageGroup, len(mb.groups))
		for i, group := range mb.groups {
			groups[i] = group
			if parents[group.ID] == 0 && group.ParentID != nil {
				detached := *group
				detached.ParentID = nil
				groups[i] = &detached
			}
		}
		mb.groups = groups
	}
	if mb.isArranged() {
		mb.layout = newArrangedMenus(mb, parents)
	}
}

func newArrangedMenus(mb *MenuBuilder, parents map[uint]uint) *arrangedMenus {
	layout := &arrangedMenus{
		mb:      mb,
		groups:  map[uint]*models.ImageGroup{},
		parents: parents,
		images:  map[uint][]*models.Image{},
		tools:   map[string]tools.EnabledTool{},
		owners:  map[string]uint{},
		visible: map[uint]bool{},
	}
	for _, group := range mb.groups {
		layout.groups[group.ID] = group
	}
	layout.collectImages()
	for _, tool := range mb.enabledTools {
		layout.tools[menulayout.ToolKey(tool.Name)] = tool
	}
	layout.claim(0)
	for _, group := range mb.groups {
		layout.claim(group.ID)
	}
	for _, tool := range mb.enabledTools {
		if _, placed := layout.owners[menulayout.ToolKey(tool.Name)]; !placed {
			layout.spare = append(layout.spare, tool)
		}
	}
	return layout
}

func (layout *arrangedMenus) collectImages() {
	ordered := layout.mb.getUngroupedImages()
	for _, group := range layout.mb.groups {
		ordered = append(ordered, layout.mb.getGroupImages(group.ID)...)
	}
	for i := range ordered {
		menu := uint(0)
		if ordered[i].GroupID != nil {
			menu = *ordered[i].GroupID
		}
		layout.images[menu] = append(layout.images[menu], &ordered[i])
	}
}

func (layout *arrangedMenus) entries(menu uint) []string {
	if menu != 0 {
		return layout.groups[menu].MenuEntries
	}
	if layout.mb.theme == nil {
		return nil
	}
	return layout.mb.theme.MenuEntries
}

func (layout *arrangedMenus) claim(menu uint) {
	for _, key := range layout.entries(menu) {
		switch kind, _ := menulayout.Split(key); kind {
		case menulayout.SAN:
			if !layout.reachable(menu) {
				continue
			}
		case menulayout.Tool, menulayout.Tools:
		default:
			continue
		}
		if _, claimed := layout.owners[key]; !claimed {
			layout.owners[key] = menu
		}
	}
}

func (layout *arrangedMenus) reachable(menu uint) bool {
	for ; menu != 0; menu = layout.parents[menu] {
		if !layout.groups[menu].Enabled {
			return false
		}
	}
	return true
}

func (layout *arrangedMenus) hasTool(menu uint, key string) bool {
	owner, placed := layout.owners[key]
	_, enabled := layout.tools[key]
	return placed && enabled && owner == menu
}

func (layout *arrangedMenus) children(menu uint) []uint {
	var ids []uint
	for _, group := range layout.mb.groups {
		if layout.parents[group.ID] == menu {
			ids = append(ids, group.ID)
		}
	}
	return ids
}

func (layout *arrangedMenus) contents(menu uint) menulayout.Contents {
	contents := menulayout.Contents{
		Root:  menu == 0,
		Tools: len(layout.spare) > 0 && layout.owners[menulayout.Tools] == menu,
		SAN:   layout.mb.sanTarget != nil && layout.owners[menulayout.SAN] == menu,
		Lock:  menu == 0 && layout.mb.bootAccess.session != "",
	}
	for _, id := range layout.children(menu) {
		if layout.shows(id) {
			contents.Groups = append(contents.Groups, id)
		}
	}
	for _, image := range layout.images[menu] {
		contents.Images = append(contents.Images, image.Filename)
	}
	return contents
}

func (layout *arrangedMenus) shows(menu uint) bool {
	if shown, known := layout.visible[menu]; known {
		return shown
	}
	shown := false
	if layout.groups[menu].Enabled {
		contents := layout.contents(menu)
		shown = contents.Tools || contents.SAN || len(contents.Groups) > 0 || len(contents.Images) > 0
		for _, key := range layout.entries(menu) {
			shown = shown || layout.hasTool(menu, key)
		}
		if !shown && !layout.mb.occupiedGroups[menu] && len(layout.children(menu)) == 0 {
			shown = menulayout.OnlyOptions(layout.entries(menu))
		}
	}
	layout.visible[menu] = shown
	return shown
}

func (layout *arrangedMenus) keys(menu uint) []string {
	listed := layout.entries(menu)
	return menulayout.Trim(menulayout.Arrange(listed, layout.contents(menu), func(key string) bool {
		return layout.hasTool(menu, key)
	}), listed)
}

func (layout *arrangedMenus) label(menu uint) string {
	if menu == 0 || !layout.reachable(menu) || !layout.shows(menu) {
		return "start"
	}
	return fmt.Sprintf("group%d", menu)
}

func (layout *arrangedMenus) imageMenu(image *models.Image) uint {
	if image.GroupID == nil || layout.groups[*image.GroupID] == nil {
		return 0
	}
	return *image.GroupID
}

func (layout *arrangedMenus) item(menu uint, key string) string {
	kind, value := menulayout.Split(key)
	switch kind {
	case menulayout.Heading:
		return "item --gap -- " + ipxeText(value)
	case menulayout.Tools:
		return "item tools Tools >>"
	case menulayout.Tool:
		tool := layout.tools[key]
		return fmt.Sprintf("item tool-%s %s", tool.Name, ipxeText(tool.DisplayName))
	case menulayout.Group:
		id, _ := menulayout.GroupID(key)
		return fmt.Sprintf("item group%d %s", id, ipxeText(layout.groups[id].Name))
	case menulayout.Image:
		for _, image := range layout.images[menu] {
			if image.Filename == value {
				suffix := ""
				if image.Extracted {
					suffix = " [kernel]"
				}
				return fmt.Sprintf("item iso%d %s (%s)%s", image.ID, ipxeText(image.Name), formatSize(image.Size), suffix)
			}
		}
	case menulayout.SAN:
		return "item san Boot from SAN: " + ipxeText(layout.mb.sanTarget.Name)
	case menulayout.Lock:
		return "item lock Lock network-boot menu"
	case menulayout.Local:
		return "item local Boot from Local Disk"
	case menulayout.Shell:
		return "item shell Drop to iPXE shell"
	case menulayout.Reboot:
		return "item reboot Reboot"
	case menulayout.Back:
		if parent := layout.parents[menu]; parent != 0 {
			return fmt.Sprintf("item group%d Back to %s", parent, ipxeText(layout.groups[parent].Name))
		}
		return "item start Back to Main Menu"
	}
	return ""
}

func (layout *arrangedMenus) defaults() map[uint]string {
	mb := layout.mb
	for i := range mb.images {
		image := &mb.images[i]
		if image.Enabled && image.ID == mb.nextBootImageID {
			if path := layout.path(layout.imageMenu(image), fmt.Sprintf("iso%d", image.ID)); path != nil {
				return path
			}
		}
	}
	if mb.sanTarget != nil && (mb.nextBootSAN || mb.sanDefault) {
		return layout.path(layout.owners[menulayout.SAN], "san")
	}
	for i := range mb.images {
		image := &mb.images[i]
		if image.Enabled && image.ID == mb.profileImageID {
			if path := layout.path(layout.imageMenu(image), fmt.Sprintf("iso%d", image.ID)); path != nil {
				return path
			}
		}
	}
	keys := layout.keys(0)
	if mb.theme != nil && !mb.forceLocalDefault {
		switch mb.theme.DefaultMenuItem {
		case menulayout.Local, menulayout.Shell, menulayout.Reboot:
			for _, key := range keys {
				if key == mb.theme.DefaultMenuItem {
					return map[uint]string{0: key}
				}
			}
			return map[uint]string{0: menulayout.Local}
		}
	}
	if !mb.forceLocalDefault {
		for _, key := range keys {
			if kind, _ := menulayout.Split(key); kind == menulayout.Group || kind == menulayout.Image {
				return map[uint]string{0: strings.Fields(layout.item(0, key))[1]}
			}
		}
	}
	return map[uint]string{0: menulayout.Local}
}

func (layout *arrangedMenus) path(menu uint, item string) map[uint]string {
	if !layout.reachable(menu) {
		return nil
	}
	path := map[uint]string{menu: item}
	for ; menu != 0; menu = layout.parents[menu] {
		path[layout.parents[menu]] = fmt.Sprintf("group%d", menu)
	}
	return path
}

func (mb *MenuBuilder) buildArrangedMenus() string {
	layout := mb.layout
	defaults := layout.defaults()
	var sb strings.Builder
	sb.WriteString(layout.menu(0, defaults[0]))
	for _, group := range mb.groups {
		if layout.reachable(group.ID) && layout.shows(group.ID) {
			sb.WriteString(layout.menu(group.ID, defaults[group.ID]))
		}
	}
	return sb.String()
}

func (layout *arrangedMenus) menu(menu uint, selected string) string {
	label, above, title := "start", "start", layout.mb.menuTitle()
	timeout := layout.mb.menuTimeoutMs()
	if menu != 0 {
		label = fmt.Sprintf("group%d", menu)
		above = layout.label(layout.parents[menu])
		title += " - " + ipxeText(layout.groups[menu].Name)
	} else if layout.mb.nextBootImageID > 0 && timeout == 0 {
		timeout = 10000
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, ":%s\nmenu %s\n", label, title)
	for _, key := range layout.keys(menu) {
		sb.WriteString(layout.item(menu, key) + "\n")
	}
	sb.WriteString("choose")
	if selected != "" {
		sb.WriteString(" --default " + selected)
	}
	if timeout > 0 {
		fmt.Fprintf(&sb, " --timeout %d", timeout)
	}
	fmt.Fprintf(&sb, " selected || goto %s\ngoto ${selected}\n\n", above)
	return sb.String()
}

func (mb *MenuBuilder) buildArrangedToolsMenu() string {
	layout := mb.layout
	if len(layout.spare) == 0 {
		return ""
	}
	parent := layout.owners[menulayout.Tools]
	back := "main menu"
	if label := layout.label(parent); label != "start" {
		back = ipxeText(layout.groups[parent].Name)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, ":tools\nmenu %s - Tools\n", mb.menuTitle())
	for _, tool := range layout.spare {
		fmt.Fprintf(&sb, "item tool-%s %s\n", tool.Name, ipxeText(tool.DisplayName))
	}
	fmt.Fprintf(&sb, "item --gap --\nitem back << Back to %s\nchoose selected || goto %s\ngoto ${selected}\n\n:back\ngoto %s\n\n", back, layout.label(parent), layout.label(parent))
	return sb.String()
}
