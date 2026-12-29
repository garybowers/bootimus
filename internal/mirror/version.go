package mirror

import (
	"strings"
)

type relation struct {
	Name    string
	Op      string
	Version string
}

func (r relation) String() string {
	return r.Name + r.Op + r.Version
}

func parseRelation(text string) relation {
	for _, op := range []string{">=", "<=", "=", "<", ">"} {
		if name, version, ok := strings.Cut(text, op); ok {
			return relation{Name: name, Op: op, Version: version}
		}
	}
	return relation{Name: text}
}

func splitVersion(v string) (epoch, version, release string) {
	epoch = "0"
	if head, rest, ok := strings.Cut(v, ":"); ok && strings.Trim(head, "0123456789") == "" {
		if head != "" {
			epoch = head
		}
		v = rest
	}
	if i := strings.LastIndex(v, "-"); i >= 0 {
		return epoch, v[:i], v[i+1:]
	}
	return epoch, v, ""
}

func compareVersions(format, a, b string) int {
	if a == b {
		return 0
	}
	segments := compareRPMSegments
	if format == FormatPacman {
		segments = comparePacmanSegments
	}
	epochA, versionA, releaseA := splitVersion(a)
	epochB, versionB, releaseB := splitVersion(b)
	if c := segments(epochA, epochB); c != 0 {
		return c
	}
	if c := segments(versionA, versionB); c != 0 {
		return c
	}
	if releaseA == "" || releaseB == "" {
		return 0
	}
	return segments(releaseA, releaseB)
}

func (r relation) accepts(format, provided string) bool {
	if r.Op == "" {
		return true
	}
	if provided == "" {
		return format == FormatRPM
	}
	c := compareVersions(format, provided, r.Version)
	switch r.Op {
	case "=":
		return c == 0
	case ">=":
		return c >= 0
	case "<=":
		return c <= 0
	case ">":
		return c > 0
	case "<":
		return c < 0
	}
	return false
}

func digit(c byte) bool  { return c >= '0' && c <= '9' }
func letter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func span(s string, kind func(byte) bool) int {
	i := 0
	for i < len(s) && kind(s[i]) {
		i++
	}
	return i
}

func separator(c byte) bool { return !digit(c) && !letter(c) }

func compareSegment(a, b string, numeric bool) int {
	if numeric {
		a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
		if len(a) != len(b) {
			return sign(len(a) - len(b))
		}
	}
	return strings.Compare(a, b)
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}

func comparePacmanSegments(a, b string) int {
	if a == b {
		return 0
	}
	for a != "" && b != "" {
		gapA, gapB := span(a, separator), span(b, separator)
		a, b = a[gapA:], b[gapB:]
		if a == "" || b == "" {
			break
		}
		if gapA != gapB {
			return sign(gapA - gapB)
		}
		numeric := digit(a[0])
		kind := letter
		if numeric {
			kind = digit
		}
		lenA, lenB := span(a, kind), span(b, kind)
		if lenB == 0 {
			if numeric {
				return 1
			}
			return -1
		}
		if c := compareSegment(a[:lenA], b[:lenB], numeric); c != 0 {
			return c
		}
		a, b = a[lenA:], b[lenB:]
	}
	if a == "" && b == "" {
		return 0
	}
	if (a == "" && !letter(b[0])) || (a != "" && letter(a[0])) {
		return -1
	}
	return 1
}

func compareRPMSegments(a, b string) int {
	if a == b {
		return 0
	}
	skip := func(c byte) bool { return separator(c) && c != '~' && c != '^' }
	for a != "" || b != "" {
		a, b = a[span(a, skip):], b[span(b, skip):]
		tildeA, tildeB := strings.HasPrefix(a, "~"), strings.HasPrefix(b, "~")
		if tildeA || tildeB {
			if !tildeA {
				return 1
			}
			if !tildeB {
				return -1
			}
			a, b = a[1:], b[1:]
			continue
		}
		caretA, caretB := strings.HasPrefix(a, "^"), strings.HasPrefix(b, "^")
		if caretA || caretB {
			switch {
			case a == "":
				return -1
			case b == "":
				return 1
			case !caretA:
				return 1
			case !caretB:
				return -1
			}
			a, b = a[1:], b[1:]
			continue
		}
		if a == "" || b == "" {
			break
		}
		numeric := digit(a[0])
		kind := letter
		if numeric {
			kind = digit
		}
		lenA, lenB := span(a, kind), span(b, kind)
		if lenB == 0 {
			if numeric {
				return 1
			}
			return -1
		}
		if c := compareSegment(a[:lenA], b[:lenB], numeric); c != 0 {
			return c
		}
		a, b = a[lenA:], b[lenB:]
	}
	return sign(len(a) - len(b))
}
