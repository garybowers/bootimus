package menulayout

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	Image   = "image"
	Group   = "group"
	Tool    = "tool"
	Heading = "heading"
	Tools   = "tools"
	SAN     = "san"
	Lock    = "lock"
	Local   = "local"
	Shell   = "shell"
	Reboot  = "reboot"
	Back    = "back"

	MaxHeading = 60
	MaxEntries = 2000
)

func ImageKey(filename string) string { return Image + ":" + filename }
func GroupKey(id uint) string         { return Group + ":" + strconv.FormatUint(uint64(id), 10) }
func ToolKey(name string) string      { return Tool + ":" + name }
func HeadingKey(text string) string   { return Heading + ":" + text }

func Split(key string) (string, string) {
	kind, value, _ := strings.Cut(key, ":")
	return kind, value
}

func GroupID(key string) (uint, bool) {
	kind, value := Split(key)
	if kind != Group {
		return 0, false
	}
	id, err := strconv.ParseUint(value, 10, 32)
	return uint(id), err == nil && id != 0
}

func Repeatable(kind string) bool {
	return kind == Local || kind == Shell || kind == Reboot
}

func Validate(key string, root bool) error {
	kind, value := Split(key)
	switch kind {
	case Image, Tool:
		if value == "" {
			return fmt.Errorf("menu entry %q has no name", key)
		}
	case Group:
		if _, ok := GroupID(key); !ok {
			return fmt.Errorf("menu entry %q has no submenu", key)
		}
	case Heading:
		if utf8.RuneCountInString(value) > MaxHeading {
			return fmt.Errorf("headings can have at most %d characters", MaxHeading)
		}
		if strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return fmt.Errorf("headings must not contain control characters")
		}
	case Tools, SAN, Local, Shell, Reboot, Lock, Back:
		if key != kind {
			return fmt.Errorf("unknown menu entry %q", key)
		}
		if kind == Lock && !root || kind == Back && root {
			return fmt.Errorf("menu entry %q does not belong in this menu", key)
		}
	default:
		return fmt.Errorf("unknown menu entry %q", key)
	}
	return nil
}

type Contents struct {
	Root   bool
	Tools  bool
	Groups []uint
	Images []string
	SAN    bool
	Lock   bool
}

func (c Contents) members() []string {
	var keys []string
	if c.Tools {
		keys = append(keys, Tools)
	}
	for _, id := range c.Groups {
		keys = append(keys, GroupKey(id))
	}
	for _, filename := range c.Images {
		keys = append(keys, ImageKey(filename))
	}
	if c.SAN {
		keys = append(keys, SAN)
	}
	if c.Lock {
		keys = append(keys, Lock)
	}
	if c.Root {
		return append(keys, Local)
	}
	return append(keys, Back)
}

func Automatic(c Contents) []string {
	var keys []string
	if c.Tools {
		keys = append(keys, HeadingKey("Tools:"), Tools)
	}
	if len(c.Groups) > 0 {
		if c.Root {
			keys = append(keys, HeadingKey("Groups:"))
		} else {
			keys = append(keys, HeadingKey("Subgroups:"))
		}
		for _, id := range c.Groups {
			keys = append(keys, GroupKey(id))
		}
	}
	if len(c.Images) > 0 {
		keys = append(keys, HeadingKey("Images:"))
		for _, filename := range c.Images {
			keys = append(keys, ImageKey(filename))
		}
	}
	if c.SAN {
		keys = append(keys, HeadingKey("SAN:"), SAN)
	}
	if c.Root {
		keys = append(keys, HeadingKey("Options:"))
		if c.Lock {
			keys = append(keys, Lock)
		}
	} else {
		keys = append(keys, HeadingKey("Navigation:"), Back)
	}
	return append(keys, Local, Shell, Reboot)
}

func Arrange(listed []string, c Contents, visible func(key string) bool) []string {
	if len(listed) == 0 {
		return Automatic(c)
	}
	members := c.members()
	belongs := make(map[string]bool, len(members))
	for _, key := range members {
		belongs[key] = true
	}
	seen := map[string]bool{}
	var keys []string
	for _, key := range listed {
		kind, _ := Split(key)
		if kind != Heading {
			if seen[key] || !Repeatable(kind) && !belongs[key] && !(kind == Tool && visible(key)) {
				continue
			}
			seen[key] = true
		}
		keys = append(keys, key)
	}
	for _, key := range members {
		if !seen[key] {
			keys = insert(keys, key)
		}
	}
	return keys
}

func insert(keys []string, key string) []string {
	kind, _ := Split(key)
	at := -1
	for i, other := range keys {
		if k, _ := Split(other); k == kind {
			at = i + 1
		}
	}
	if at < 0 {
		at = len(keys)
		for i, other := range keys {
			if k, _ := Split(other); Repeatable(k) || k == Lock || k == Back {
				at = i
				break
			}
		}
		for kind != Back && kind != Lock && at > 0 && strings.HasPrefix(keys[at-1], Heading+":") {
			at--
		}
	}
	keys = append(keys, "")
	copy(keys[at+1:], keys[at:])
	keys[at] = key
	return keys
}

func Trim(keys, listed []string) []string {
	var deliberate []bool
	for i, key := range listed {
		if isHeading(key) {
			deliberate = append(deliberate, i+1 == len(listed) || isHeading(listed[i+1]))
		}
	}
	var trimmed []string
	heading := 0
	for i, key := range keys {
		if isHeading(key) {
			kept := heading < len(deliberate) && deliberate[heading]
			heading++
			if !kept && (i+1 == len(keys) || isHeading(keys[i+1])) {
				continue
			}
		}
		trimmed = append(trimmed, key)
	}
	return trimmed
}

func isHeading(key string) bool {
	kind, _ := Split(key)
	return kind == Heading
}

func OnlyOptions(listed []string) bool {
	options := false
	for _, key := range listed {
		switch kind, _ := Split(key); {
		case Repeatable(kind):
			options = true
		case kind != Heading && kind != Back:
			return false
		}
	}
	return options
}

func Remove(listed []string, drop func(key string) bool) ([]string, bool) {
	kept := make([]string, 0, len(listed))
	for _, key := range listed {
		if !drop(key) {
			kept = append(kept, key)
		}
	}
	return kept, len(kept) != len(listed)
}

func Parents(groups map[uint]*uint) map[uint]uint {
	parents := make(map[uint]uint, len(groups))
	for id := range groups {
		seen := map[uint]bool{id: true}
		parent := uint(0)
		for current := groups[id]; current != nil; {
			next, exists := groups[*current]
			if !exists {
				break
			}
			if seen[*current] {
				if *current == id {
					parent = 0
				}
				break
			}
			if parent == 0 {
				parent = *current
			}
			seen[*current] = true
			current = next
		}
		parents[id] = parent
	}
	return parents
}

func Loops(groups map[uint]*uint) bool {
	for id := range groups {
		seen := map[uint]bool{id: true}
		for current := groups[id]; current != nil; current = groups[*current] {
			if seen[*current] {
				return true
			}
			seen[*current] = true
		}
	}
	return false
}
