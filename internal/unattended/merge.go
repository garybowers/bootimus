package unattended

import (
	"slices"
	"strings"
)

const (
	PreferEdits    = "edits"
	PreferSettings = "settings"
)

type Conflict struct {
	Edits    string `json:"edits"`
	Settings string `json:"settings"`
}

type change struct {
	start, end int
	lines      []string
}

func Merge(base, edited, generated, prefer string) (string, []Conflict) {
	if edited == base {
		return generated, nil
	}
	if generated == base || edited == generated {
		return edited, nil
	}
	original := strings.SplitAfter(base, "\n")
	mine, theirs := changes(original, strings.SplitAfter(edited, "\n")), changes(original, strings.SplitAfter(generated, "\n"))
	var out strings.Builder
	var conflicts []Conflict
	position := 0
	for len(mine) > 0 || len(theirs) > 0 {
		start, end := nextStart(mine, theirs), 0
		end = start
		var left, right []change
		for {
			switch {
			case len(mine) > 0 && touches(mine[0], start, end):
				end = max(end, mine[0].end)
				left, mine = append(left, mine[0]), mine[1:]
				continue
			case len(theirs) > 0 && touches(theirs[0], start, end):
				end = max(end, theirs[0].end)
				right, theirs = append(right, theirs[0]), theirs[1:]
				continue
			}
			break
		}
		out.WriteString(strings.Join(original[position:start], ""))
		position = end
		edits, settings := apply(original, left, start, end), apply(original, right, start, end)
		switch {
		case len(right) == 0 || edits == settings:
			out.WriteString(edits)
		case len(left) == 0:
			out.WriteString(settings)
		default:
			conflicts = append(conflicts, Conflict{Edits: edits, Settings: settings})
			if prefer == PreferSettings {
				out.WriteString(settings)
			} else {
				out.WriteString(edits)
			}
		}
	}
	out.WriteString(strings.Join(original[position:], ""))
	return out.String(), conflicts
}

func nextStart(mine, theirs []change) int {
	if len(theirs) == 0 || (len(mine) > 0 && mine[0].start <= theirs[0].start) {
		return mine[0].start
	}
	return theirs[0].start
}

func touches(c change, start, end int) bool {
	return c.start < end || c.start == start
}

func apply(original []string, list []change, start, end int) string {
	var out strings.Builder
	position := start
	for _, c := range list {
		out.WriteString(strings.Join(original[position:c.start], ""))
		out.WriteString(strings.Join(c.lines, ""))
		position = c.end
	}
	out.WriteString(strings.Join(original[position:end], ""))
	return out.String()
}

func changes(from, to []string) []change {
	head := 0
	for head < len(from) && head < len(to) && from[head] == to[head] {
		head++
	}
	tail := 0
	for tail < len(from)-head && tail < len(to)-head && from[len(from)-1-tail] == to[len(to)-1-tail] {
		tail++
	}
	a, b := from[head:len(from)-tail], to[head:len(to)-tail]
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	if len(a)*len(b) > 16<<20 {
		return []change{{start: head, end: head + len(a), lines: slices.Clone(b)}}
	}
	width := len(b) + 1
	common := make([]int32, (len(a)+1)*width)
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				common[i*width+j] = common[(i+1)*width+j+1] + 1
			} else {
				common[i*width+j] = max(common[(i+1)*width+j], common[i*width+j+1])
			}
		}
	}
	var list []change
	for i, j := 0, 0; i < len(a) || j < len(b); {
		if i < len(a) && j < len(b) && a[i] == b[j] {
			i, j = i+1, j+1
			continue
		}
		c := change{start: head + i}
		for (i < len(a) || j < len(b)) && !(i < len(a) && j < len(b) && a[i] == b[j]) {
			if j == len(b) || (i < len(a) && common[(i+1)*width+j] >= common[i*width+j+1]) {
				i++
			} else {
				c.lines = append(c.lines, b[j])
				j++
			}
		}
		c.end = head + i
		list = append(list, c)
	}
	return list
}
