package unattended

import (
	"strings"
	"testing"
)

func TestMergeKeepsHandEditsAndSettings(t *testing.T) {
	base := "one\ntwo\nthree\nfour\nfive\n"
	for _, tt := range []struct {
		name, edited, generated, want string
		conflicts                     int
	}{
		{"nothing edited", base, "one\nTWO\n", "one\nTWO\n", 0},
		{"nothing regenerated", "mine\n", base, "mine\n", 0},
		{"apart", "ONE\ntwo\nthree\nfour\nfive\n", "one\ntwo\nthree\nfour\nFIVE\n", "ONE\ntwo\nthree\nfour\nFIVE\n", 0},
		{"added at the end", base + "six\n", strings.Replace(base, "two", "2", 1), "one\n2\nthree\nfour\nfive\nsix\n", 0},
		{"removed and added", "one\nthree\nfour\nfive\n", strings.Replace(base, "four\n", "four\n4.5\n", 1), "one\nthree\nfour\n4.5\nfive\n", 0},
		{"same change", strings.Replace(base, "two", "2", 1) + "x\n", strings.Replace(base, "two", "2", 1), "one\n2\nthree\nfour\nfive\nx\n", 0},
		{"same line", strings.Replace(base, "two", "mine", 1), strings.Replace(base, "two", "form", 1), "one\nmine\nthree\nfour\nfive\n", 1},
		{"both insert", strings.Replace(base, "two\n", "two\nmine\n", 1), strings.Replace(base, "two\n", "two\nform\n", 1), "one\ntwo\nmine\nthree\nfour\nfive\n", 1},
	} {
		got, conflicts := Merge(base, tt.edited, tt.generated, "")
		if got != tt.want || len(conflicts) != tt.conflicts {
			t.Errorf("%s: got %q with %d conflicts, want %q with %d", tt.name, got, len(conflicts), tt.want, tt.conflicts)
		}
	}
	got, conflicts := Merge(base, strings.Replace(base, "two", "mine", 1), strings.Replace(base, "two", "form", 1), PreferSettings)
	if got != "one\nform\nthree\nfour\nfive\n" || len(conflicts) != 1 || conflicts[0] != (Conflict{Edits: "mine\n", Settings: "form\n"}) {
		t.Errorf("preferring the settings gave %q, %v", got, conflicts)
	}
}
