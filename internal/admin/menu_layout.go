package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"
	"unicode"

	"bootimus/internal/menulayout"
	"bootimus/internal/models"
)

type layoutEntry struct {
	Key   string `json:"key"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
	State string `json:"state,omitempty"`
}

type layoutMenu struct {
	ID          uint          `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	ParentID    uint          `json:"parent_id"`
	Enabled     bool          `json:"enabled"`
	Arranged    bool          `json:"arranged"`
	Entries     []layoutEntry `json:"entries"`
}

type layoutView struct {
	Revision string        `json:"revision"`
	Menus    []layoutMenu  `json:"menus"`
	Tools    []layoutEntry `json:"tools"`
}

type layoutUpdate struct {
	Revision string `json:"revision"`
	Menus    []struct {
		ID      uint     `json:"id"`
		Entries []string `json:"entries"`
	} `json:"menus"`
}

type layoutError struct {
	status  int
	message string
}

func (e *layoutError) Error() string { return e.message }

func badLayout(format string, args ...interface{}) error {
	return &layoutError{status: http.StatusBadRequest, message: fmt.Sprintf(format, args...)}
}

func layoutConflict(format string, args ...interface{}) error {
	return &layoutError{status: http.StatusConflict, message: fmt.Sprintf(format, args...)}
}

type layoutData struct {
	theme   *models.MenuTheme
	groups  []*models.ImageGroup
	images  []*models.Image
	tools   []*models.BootTool
	hasSAN  bool
	byID    map[uint]*models.ImageGroup
	parents map[uint]uint
	owners  map[string]uint
}

func (h *Handler) loadLayout() (*layoutData, error) {
	data := &layoutData{byID: map[uint]*models.ImageGroup{}, owners: map[string]uint{}}
	var err error
	if data.theme, err = h.storage.GetMenuTheme(); err != nil {
		return nil, fmt.Errorf("load menu settings: %w", err)
	}
	if data.groups, err = h.storage.ListImageGroups(); err != nil {
		return nil, fmt.Errorf("load submenus: %w", err)
	}
	if data.images, err = h.storage.ListImages(); err != nil {
		return nil, fmt.Errorf("load images: %w", err)
	}
	if data.tools, err = h.storage.ListBootTools(); err != nil {
		return nil, fmt.Errorf("load tools: %w", err)
	}
	targets, err := h.storage.ListSANTargets()
	if err != nil {
		return nil, fmt.Errorf("load SAN targets: %w", err)
	}
	data.hasSAN = len(targets) > 0
	sort.SliceStable(data.images, func(i, j int) bool {
		return strings.ToLower(data.images[i].Name) < strings.ToLower(data.images[j].Name)
	})
	parentIDs := map[uint]*uint{}
	for _, group := range data.groups {
		data.byID[group.ID] = group
		parentIDs[group.ID] = group.ParentID
	}
	data.parents = menulayout.Parents(parentIDs)
	data.claim(0, data.theme.MenuEntries)
	for _, group := range data.groups {
		data.claim(group.ID, group.MenuEntries)
	}
	return data, nil
}

func (data *layoutData) claim(menu uint, listed []string) {
	for _, key := range listed {
		switch kind, _ := menulayout.Split(key); kind {
		case menulayout.Tool, menulayout.Tools, menulayout.SAN:
			if _, claimed := data.owners[key]; !claimed {
				data.owners[key] = menu
			}
		}
	}
}

func (data *layoutData) listed(menu uint) []string {
	if menu == 0 {
		return data.theme.MenuEntries
	}
	return data.byID[menu].MenuEntries
}

func (data *layoutData) imageMenu(image *models.Image) uint {
	if image.GroupID == nil || data.byID[*image.GroupID] == nil {
		return 0
	}
	return *image.GroupID
}

func (data *layoutData) tool(name string) *models.BootTool {
	for _, tool := range data.tools {
		if tool.Name == name {
			return tool
		}
	}
	return nil
}

func usableTool(tool *models.BootTool) bool { return tool.Enabled && tool.Downloaded }

func (data *layoutData) owns(menu uint, key string) bool {
	owner, claimed := data.owners[key]
	return claimed && owner == menu
}

func (data *layoutData) keys(menu uint) []string {
	contents := menulayout.Contents{Root: menu == 0}
	for _, group := range data.groups {
		if data.parents[group.ID] == menu {
			contents.Groups = append(contents.Groups, group.ID)
		}
	}
	for _, image := range data.images {
		if data.imageMenu(image) == menu {
			contents.Images = append(contents.Images, image.Filename)
		}
	}
	spare := false
	for _, tool := range data.tools {
		if _, placed := data.owners[menulayout.ToolKey(tool.Name)]; !placed && usableTool(tool) {
			spare = true
		}
	}
	_, toolsPlaced := data.owners[menulayout.Tools]
	_, sanPlaced := data.owners[menulayout.SAN]
	contents.Tools = data.owns(menu, menulayout.Tools) || menu == 0 && !toolsPlaced && spare
	contents.SAN = data.owns(menu, menulayout.SAN) || menu == 0 && !sanPlaced && data.hasSAN
	contents.Lock = menu == 0 && data.theme.BootPasswordRequired
	return menulayout.Arrange(data.listed(menu), contents, func(key string) bool {
		_, name := menulayout.Split(key)
		return data.owns(menu, key) && data.tool(name) != nil
	})
}

func (data *layoutData) empty(menu uint) bool {
	occupied := false
	for _, key := range data.keys(menu) {
		kind, value := menulayout.Split(key)
		switch kind {
		case menulayout.Tools, menulayout.SAN:
			return false
		case menulayout.Tool:
			if usableTool(data.tool(value)) {
				return false
			}
		case menulayout.Image:
			occupied = true
			for _, image := range data.images {
				if image.Filename == value && image.Enabled {
					return false
				}
			}
		case menulayout.Group:
			occupied = true
			if id, _ := menulayout.GroupID(key); data.byID[id].Enabled && !data.empty(id) {
				return false
			}
		}
	}
	return occupied || !menulayout.OnlyOptions(data.listed(menu))
}

func toolEntry(tool *models.BootTool) layoutEntry {
	entry := layoutEntry{Key: menulayout.ToolKey(tool.Name), Kind: menulayout.Tool, Label: tool.DisplayName}
	if !usableTool(tool) {
		entry.State = "unavailable"
	}
	return entry
}

func (data *layoutData) entry(key string) layoutEntry {
	kind, value := menulayout.Split(key)
	entry := layoutEntry{Key: key, Kind: kind, Label: value}
	switch kind {
	case menulayout.Tool:
		return toolEntry(data.tool(value))
	case menulayout.Image:
		for _, image := range data.images {
			if image.Filename == value {
				entry.Label = image.Name
				if !image.Enabled {
					entry.State = "disabled"
				}
			}
		}
	case menulayout.Group:
		id, _ := menulayout.GroupID(key)
		entry.Label = data.byID[id].Name
		if !data.byID[id].Enabled {
			entry.State = "disabled"
		} else if data.empty(id) {
			entry.State = "empty"
		}
	}
	return entry
}

func (data *layoutData) menu(menu uint) layoutMenu {
	view := layoutMenu{ID: menu, Enabled: true, Arranged: len(data.listed(menu)) > 0, Entries: []layoutEntry{}}
	if group := data.byID[menu]; group != nil {
		view.Name, view.Description, view.Enabled, view.ParentID = group.Name, group.Description, group.Enabled, data.parents[menu]
	}
	for _, key := range data.keys(menu) {
		view.Entries = append(view.Entries, data.entry(key))
	}
	return view
}

func (data *layoutData) view() layoutView {
	view := layoutView{Menus: []layoutMenu{data.menu(0)}, Tools: []layoutEntry{}}
	for _, group := range data.groups {
		view.Menus = append(view.Menus, data.menu(group.ID))
	}
	digest := sha256.New()
	for _, menu := range view.Menus {
		fmt.Fprintf(digest, "%d %d %t\n", menu.ID, menu.ParentID, menu.Arranged)
		for _, entry := range menu.Entries {
			fmt.Fprintf(digest, "%q\n", entry.Key)
		}
	}
	view.Revision = hex.EncodeToString(digest.Sum(nil)[:12])
	for _, tool := range data.tools {
		if usableTool(tool) {
			view.Tools = append(view.Tools, toolEntry(tool))
		}
	}
	return view
}

func (data *layoutData) plan(update layoutUpdate) (*models.MenuLayout, error) {
	layout := &models.MenuLayout{Entries: map[uint]models.StringSlice{}, GroupParents: map[uint]*uint{}, ImageGroups: map[string]*uint{}}
	images := map[string]*models.Image{}
	for _, image := range data.images {
		images[image.Filename] = image
	}
	submitted := map[uint]bool{}
	placed := map[string]bool{}
	for _, menu := range update.Menus {
		if menu.ID != 0 && data.byID[menu.ID] == nil {
			return nil, layoutConflict("Submenu %d no longer exists", menu.ID)
		}
		if submitted[menu.ID] {
			return nil, badLayout("Menu %d is listed twice", menu.ID)
		}
		if len(menu.Entries) > menulayout.MaxEntries {
			return nil, badLayout("A menu can have at most %d entries", menulayout.MaxEntries)
		}
		submitted[menu.ID] = true
		var target *uint
		if menu.ID != 0 {
			id := menu.ID
			target = &id
		}
		options := map[string]bool{}
		for _, key := range menu.Entries {
			if err := menulayout.Validate(key, menu.ID == 0); err != nil {
				return nil, badLayout("%s", err)
			}
			kind, value := menulayout.Split(key)
			if kind == menulayout.Heading {
				continue
			}
			if menulayout.Repeatable(kind) {
				if options[key] {
					return nil, badLayout("Menu entry %q is listed twice", key)
				}
				options[key] = true
				continue
			}
			if placed[key] {
				return nil, badLayout("Menu entry %q is listed twice", key)
			}
			if kind != menulayout.Back {
				placed[key] = true
			}
			switch kind {
			case menulayout.Image:
				image := images[value]
				if image == nil {
					return nil, layoutConflict("Image %s no longer exists", value)
				}
				if data.imageMenu(image) != menu.ID {
					layout.ImageGroups[value] = target
				}
			case menulayout.Group:
				id, _ := menulayout.GroupID(key)
				if data.byID[id] == nil {
					return nil, layoutConflict("Submenu %d no longer exists", id)
				}
				if data.parents[id] != menu.ID {
					layout.GroupParents[id] = target
				}
			case menulayout.Tool:
				if data.tool(value) == nil {
					return nil, layoutConflict("Tool %s no longer exists", value)
				}
			}
		}
		entries := append(models.StringSlice{}, menu.Entries...)
		if menu.ID == 0 {
			layout.Root = &entries
		} else {
			layout.Entries[menu.ID] = entries
		}
	}
	moved := func(key string) bool { return placed[key] }
	if !submitted[0] {
		if kept, changed := menulayout.Remove(data.theme.MenuEntries, moved); changed {
			entries := models.StringSlice(kept)
			layout.Root = &entries
		}
	}
	for _, group := range data.groups {
		if !submitted[group.ID] {
			if kept, changed := menulayout.Remove(group.MenuEntries, moved); changed {
				layout.Entries[group.ID] = kept
			}
		}
	}
	for id, parent := range layout.GroupParents {
		if err := checkSubmenu(data.groups, id, data.byID[id].Name, parent, layout.GroupParents); err != nil {
			return nil, err
		}
	}
	return layout, nil
}

func checkSubmenu(groups []*models.ImageGroup, id uint, name string, parent *uint, moves map[uint]*uint) error {
	parents := map[uint]*uint{}
	for _, group := range groups {
		parents[group.ID] = group.ParentID
		if moved, ok := moves[group.ID]; ok {
			parents[group.ID] = moved
		}
	}
	if parent != nil {
		if _, exists := parents[*parent]; !exists {
			return badLayout("The parent submenu does not exist")
		}
	}
	for _, group := range groups {
		other := parents[group.ID]
		if group.ID != id && group.Name == name && (other == nil) == (parent == nil) && (parent == nil || *other == *parent) {
			return layoutConflict("There is already a submenu called %s in this menu", name)
		}
	}
	if id == 0 {
		return nil
	}
	seen := map[uint]bool{id: true}
	for current := parent; current != nil; current = parents[*current] {
		if *current == id {
			return badLayout("A submenu cannot be placed inside itself")
		}
		if seen[*current] {
			break
		}
		seen[*current] = true
	}
	return nil
}

func (h *Handler) validateImageGroup(group, previous *models.ImageGroup) error {
	group.Name = strings.TrimSpace(group.Name)
	if group.Name == "" {
		return badLayout("Group name is required")
	}
	if strings.IndexFunc(group.Name, unicode.IsControl) >= 0 {
		return badLayout("Group names must not contain control characters")
	}
	if group.ParentID != nil && *group.ParentID == 0 {
		group.ParentID = nil
	}
	group.Parent = nil
	if previous != nil && group.Name == previous.Name && (group.ParentID == nil) == (previous.ParentID == nil) && (group.ParentID == nil || *group.ParentID == *previous.ParentID) {
		return nil
	}
	groups, err := h.storage.ListImageGroups()
	if err != nil {
		return fmt.Errorf("load submenus: %w", err)
	}
	return checkSubmenu(groups, group.ID, group.Name, group.ParentID, nil)
}

func (h *Handler) sendLayoutError(w http.ResponseWriter, err error) {
	var refused *layoutError
	if errors.As(err, &refused) {
		h.sendJSON(w, refused.status, Response{Success: false, Error: refused.message})
		return
	}
	log.Printf("Boot menu layout: %v", err)
	h.sendJSON(w, http.StatusInternalServerError, Response{Success: false, Error: "The boot menu layout could not be loaded or saved"})
}

func (h *Handler) MenuLayout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPut {
		w.Header().Set("Allow", "GET, PUT")
		h.sendJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Error: "Method not allowed"})
		return
	}
	data, err := h.loadLayout()
	if err != nil {
		h.sendLayoutError(w, err)
		return
	}
	if r.Method == http.MethodGet {
		h.sendJSON(w, http.StatusOK, Response{Success: true, Data: data.view()})
		return
	}
	var update layoutUpdate
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&update); err != nil || len(update.Menus) == 0 {
		h.sendJSON(w, http.StatusBadRequest, Response{Success: false, Error: "Invalid request body"})
		return
	}
	if update.Revision != "" && update.Revision != data.view().Revision {
		h.sendJSON(w, http.StatusConflict, Response{Success: false, Error: "The boot menu has changed since it was loaded"})
		return
	}
	layout, err := data.plan(update)
	if err == nil {
		err = h.storage.SaveMenuLayout(layout)
	}
	if err == nil {
		data, err = h.loadLayout()
	}
	if err != nil {
		h.sendLayoutError(w, err)
		return
	}
	log.Printf("Admin: Updated boot menu layout")
	h.sendJSON(w, http.StatusOK, Response{Success: true, Message: "Boot menu updated", Data: data.view()})
}
