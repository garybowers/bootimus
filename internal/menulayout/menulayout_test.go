package menulayout

import (
	"slices"
	"strings"
	"testing"
)

func arrange(listed string, contents Contents) string {
	keys := strings.Fields(listed)
	return strings.Join(Trim(Arrange(keys, contents, func(string) bool { return true }), keys), " ")
}

func TestArrange(test *testing.T) {
	root := Contents{Root: true, Tools: true, Groups: []uint{1, 2}, Images: []string{"a.iso", "b.iso"}}
	for name, scenario := range map[string]struct {
		listed   string
		contents Contents
		want     string
	}{
		"listed order is kept":         {"image:b.iso reboot group:2 local tools image:a.iso group:1", root, "image:b.iso reboot group:2 local tools image:a.iso group:1"},
		"new entries join their kind":  {"tools image:a.iso group:1 local", root, "tools image:a.iso image:b.iso group:1 group:2 local"},
		"new entries precede options":  {"heading:Options: local", root, "tools group:1 group:2 image:a.iso image:b.iso heading:Options: local"},
		"foreign entries are ignored":  {"image:gone.iso group:9 san lock back local tools group:1 group:2 image:a.iso image:b.iso", root, "local tools group:1 group:2 image:a.iso image:b.iso"},
		"repeats are ignored":          {"local local tools tools group:1 group:2 image:a.iso image:b.iso", root, "local tools group:1 group:2 image:a.iso image:b.iso"},
		"emptied sections are dropped": {"heading:One image:gone.iso heading:Two local heading:Three group:9", Contents{Root: true}, "heading:Two local"},
		"stacked headings are kept":    {"heading:One heading:Two local heading:Three", Contents{Root: true}, "heading:One heading:Two local heading:Three"},
		"local boot stays at the root": {"shell", Contents{Root: true}, "local shell"},
		"a submenu keeps a way back":   {"image:a.iso shell", Contents{Images: []string{"a.iso"}}, "image:a.iso back shell"},
		"the lock entry appears":       {"heading:Options: local", Contents{Root: true, Lock: true}, "heading:Options: lock local"},
		"tools can be placed directly": {"tool:memtest local", Contents{Root: true}, "tool:memtest local"},
	} {
		if got := arrange(scenario.listed, scenario.contents); got != scenario.want {
			test.Errorf("%s:\n got %s\nwant %s", name, got, scenario.want)
		}
	}
}

func TestArrangeIsStable(test *testing.T) {
	contents := Contents{Root: true, Tools: true, Groups: []uint{4}, Images: []string{"a.iso"}, SAN: true, Lock: true}
	always := func(string) bool { return true }
	first := Automatic(contents)
	if again := Arrange(first, contents, always); !slices.Equal(first, again) {
		test.Fatalf("saving the automatic layout changes it:\n%v\n%v", first, again)
	}
}

func TestValidate(test *testing.T) {
	for _, key := range []string{"", "image:", "tool:", "group:", "group:0", "group:x", "local:1", "back", "other", "heading:" + strings.Repeat("x", MaxHeading+1), "heading:a\nb"} {
		if Validate(key, true) == nil {
			test.Errorf("%q was accepted", key)
		}
	}
	for _, key := range []string{"image:a b.iso", "tool:memtest", "group:3", "heading:", "heading:Servers", "tools", "san", "lock", "local", "shell", "reboot"} {
		if err := Validate(key, true); err != nil {
			test.Errorf("%q: %v", key, err)
		}
	}
	if Validate("lock", false) == nil || Validate("back", false) != nil {
		test.Error("lock belongs to the main menu and back to submenus")
	}
}

func TestParentsBreakLoops(test *testing.T) {
	id := func(value uint) *uint { return &value }
	groups := map[uint]*uint{1: id(2), 2: id(1), 3: id(1), 4: id(4), 5: nil, 6: id(5), 7: id(99)}
	parents := Parents(groups)
	for group, want := range map[uint]uint{1: 0, 2: 0, 3: 1, 4: 0, 5: 0, 6: 5, 7: 0} {
		if parents[group] != want {
			test.Errorf("parent of %d is %d, want %d", group, parents[group], want)
		}
	}
	if !Loops(groups) || Loops(map[uint]*uint{5: nil, 6: id(5)}) {
		test.Error("loops are not recognised")
	}
}
