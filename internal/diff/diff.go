// Package diff compares two texts line by line, for the inspector's view of
// what changed between two captured exchanges.
package diff

import (
	"strings"
)

// Kind is what happened to a line on the way from the left text to the right
// one.
type Kind int

const (
	// Same is a line both texts hold, in the same place.
	Same Kind = iota
	// Removed is a line only the left text holds.
	Removed
	// Added is a line only the right text holds.
	Added
)

// Line is one line of the comparison, and what happened to it.
type Line struct {
	Kind Kind
	Text string
}

// Lines compares two texts and returns their lines in order: the lines they
// share, and the lines one side has and the other does not, as an editor
// shows a diff.
func Lines(left, right string) []Line {
	a, b := splitLines(left), splitLines(right)
	// A body that differs only at the end should not pay for comparing the
	// whole of it twice: the shared beginning and end are cut first.
	start := 0
	for start < len(a) && start < len(b) && a[start] == b[start] {
		start++
	}
	end := 0
	for end < len(a)-start && end < len(b)-start && a[len(a)-1-end] == b[len(b)-1-end] {
		end++
	}
	out := make([]Line, 0, max(len(a), len(b)))
	for _, text := range a[:start] {
		out = append(out, Line{Kind: Same, Text: text})
	}

	midA, midB := a[start:len(a)-end], b[start:len(b)-end]
	// A pair of large texts with little in common would cost more to align
	// than the answer is worth; the block is shown as replaced instead.
	if len(midA)*len(midB) > maxMatrix {
		for _, text := range midA {
			out = append(out, Line{Kind: Removed, Text: text})
		}
		for _, text := range midB {
			out = append(out, Line{Kind: Added, Text: text})
		}
	} else {
		out = append(out, align(midA, midB)...)
	}

	for _, text := range a[len(a)-end:] {
		out = append(out, Line{Kind: Same, Text: text})
	}
	return out
}

// maxMatrix is the largest product of line counts aligned exactly. It is
// about 4 million pairs, which is a few megabytes of table and a few
// milliseconds of work.
const maxMatrix = 4 << 20

// align is the longest common subsequence of two line lists, walked back
// into the lines to keep and the lines each side alone has.
func align(a, b []string) []Line {
	if len(a) == 0 {
		return added(b)
	}
	if len(b) == 0 {
		return removed(a)
	}
	// table[i][j] is the length of the longest common subsequence of a[i:]
	// and b[j:], which the walk below reads forward.
	w := len(b) + 1
	table := make([]int32, (len(a)+1)*w)
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				table[i*w+j] = table[(i+1)*w+j+1] + 1
			} else {
				table[i*w+j] = max(table[(i+1)*w+j], table[i*w+j+1])
			}
		}
	}
	out := make([]Line, 0, len(a)+len(b))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			out = append(out, Line{Kind: Same, Text: a[i]})
			i++
			j++
		case table[(i+1)*w+j] >= table[i*w+j+1]:
			out = append(out, Line{Kind: Removed, Text: a[i]})
			i++
		default:
			out = append(out, Line{Kind: Added, Text: b[j]})
			j++
		}
	}
	for ; i < len(a); i++ {
		out = append(out, Line{Kind: Removed, Text: a[i]})
	}
	for ; j < len(b); j++ {
		out = append(out, Line{Kind: Added, Text: b[j]})
	}
	return out
}

func added(lines []string) []Line {
	out := make([]Line, 0, len(lines))
	for _, text := range lines {
		out = append(out, Line{Kind: Added, Text: text})
	}
	return out
}

func removed(lines []string) []Line {
	out := make([]Line, 0, len(lines))
	for _, text := range lines {
		out = append(out, Line{Kind: Removed, Text: text})
	}
	return out
}

// Stats counts the lines each side alone has.
func Stats(lines []Line) (added, removed int) {
	for _, line := range lines {
		switch line.Kind {
		case Added:
			added++
		case Removed:
			removed++
		}
	}
	return added, removed
}

// Identical reports whether the comparison found nothing but shared lines.
func Identical(lines []Line) bool {
	for _, line := range lines {
		if line.Kind != Same {
			return false
		}
	}
	return true
}

// splitLines splits on \n and keeps a final empty line, so a text that ends
// in a newline compares as it reads.
func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
