package diff

import (
	"strings"
	"testing"
)

// kinds is the diff as one letter per line, which reads in a failure
// message: " =" for a shared line, "-" removed, "+" added.
func kinds(lines []Line) string {
	var b strings.Builder
	for _, line := range lines {
		switch line.Kind {
		case Same:
			b.WriteString("=")
		case Removed:
			b.WriteString("-")
		case Added:
			b.WriteString("+")
		}
	}
	return b.String()
}

func TestLinesOfIdenticalTexts(t *testing.T) {
	got := Lines("a\nb\nc\n", "a\nb\nc\n")
	if kinds(got) != "===" {
		t.Fatalf("kinds %q", kinds(got))
	}
	if !Identical(got) {
		t.Error("identical texts do not compare the same")
	}
}

func TestLinesOfAnInsertion(t *testing.T) {
	got := Lines("a\nc", "a\nb\nc")
	if kinds(got) != "=+=" {
		t.Fatalf("kinds %q: %+v", kinds(got), got)
	}
	if added, removed := Stats(got); added != 1 || removed != 0 {
		t.Errorf("stats +%d -%d", added, removed)
	}
}

func TestLinesOfADeletionAndAChange(t *testing.T) {
	got := Lines("keep\ngone\nold\n", "keep\nnew\n")
	// "gone" is removed, "old" is replaced by "new": one of each.
	if kinds(got) != "=--+" && kinds(got) != "=-+-" {
		t.Fatalf("kinds %q: %+v", kinds(got), got)
	}
	added, removed := Stats(got)
	if added != 1 || removed != 2 {
		t.Errorf("stats +%d -%d", added, removed)
	}
}

func TestLinesKeepTheOrderOfBothSides(t *testing.T) {
	got := Lines("one\ntwo\nthree", "one\nTWO\nthree\nfour")
	var left, right []string
	for _, line := range got {
		switch line.Kind {
		case Same, Removed:
			left = append(left, line.Text)
		case Added:
			right = append(right, line.Text)
		}
	}
	if strings.Join(left, "|") != "one|two|three" {
		t.Errorf("left %q", strings.Join(left, "|"))
	}
	if strings.Join(right, "|") != "TWO|four" {
		t.Errorf("right %q", strings.Join(right, "|"))
	}
}

func TestLinesOfEmptySides(t *testing.T) {
	if got := Lines("", "a\nb"); kinds(got) != "++" {
		t.Errorf("empty left: %q", kinds(got))
	}
	if got := Lines("a\nb", ""); kinds(got) != "--" {
		t.Errorf("empty right: %q", kinds(got))
	}
	if got := Lines("", ""); len(got) != 0 {
		t.Errorf("both empty: %+v", got)
	}
}

func TestLinesIgnoreCarriageReturns(t *testing.T) {
	if got := Lines("a\r\nb\r\n", "a\nb\n"); kinds(got) != "==" {
		t.Errorf("kinds %q", kinds(got))
	}
}

// A pair of large texts with nothing in common still comes back whole, with
// the shared ends left alone.
func TestLinesOfLargeTexts(t *testing.T) {
	var left, right strings.Builder
	left.WriteString("same start\n")
	right.WriteString("same start\n")
	for i := 0; i < 5000; i++ {
		left.WriteString("left\n")
		right.WriteString("right\n")
	}
	left.WriteString("same end\n")
	right.WriteString("same end\n")
	got := Lines(left.String(), right.String())
	if got[0].Kind != Same || got[len(got)-1].Kind != Same {
		t.Errorf("the shared ends are not shared: first %+v last %+v", got[0], got[len(got)-1])
	}
	added, removed := Stats(got)
	if added != 5000 || removed != 5000 {
		t.Errorf("stats +%d -%d", added, removed)
	}
}
