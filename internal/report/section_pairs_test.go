package report

import (
	"slices"
	"strings"
	"testing"

	"github.com/noemaforge/rustydocs/internal/parser"
)

// page splits "path: text" entries into sections. The last part of a
// slash-separated path is the heading, and "\n" separates lines of text.
func page(entries ...string) []parser.Section {
	sections := []parser.Section{}
	for _, entry := range entries {
		path, text, _ := strings.Cut(entry, ": ")
		headings := strings.Split(path, "/")
		title := headings[len(headings)-1]
		sections = append(sections, parser.Section{HeadingPath: headings, Title: title, IsHeader: true, Text: "## " + title + "\n\n" + text + "\n"})
	}
	return sections
}

func TestPairSections(t *testing.T) {
	for _, tt := range []struct {
		name       string
		base, head []parser.Section
		want       []int
	}{
		{"unchanged", page("G/A: a1", "G/B: b1"), page("G/A: a1", "G/B: b1"), []int{0, 1}},
		{"swapped", page("G/A: a1", "G/B: b1"), page("G/B: b1", "G/A: a1"), []int{1, 0}},
		{"repeated heading swapped", page("G/Note: a1", "G/Note: b1"), page("G/Note: b1", "G/Note: a1"), []int{1, 0}},
		{"repeated heading inserted", page("G/Note: a1", "G/Note: b1"), page("G/Note: n1", "G/Note: a1", "G/Note: b1"), []int{-1, 0, 1}},
		{"repeated heading deleted", page("G/Note: a1", "G/Note: b1", "G/Note: c1"), page("G/Note: b1", "G/Note: c1"), []int{1, 2}},
		{"same text under both", page("G/A/Next: go on", "G/B/Next: go on"), page("G/B/Next: go on", "G/A/Next: go on"), []int{1, 0}},
		{"renamed page title", page("G/A: a1", "G/A/Next: go on", "G/B/Next: go on"), page("H/A: a1", "H/A/Next: go on", "H/B/Next: go on"), []int{0, 1, 2}},
		{"renumbered", page("Step 1: a1 a2 a3", "Step 2: b1 b2 b3"), page("Step 1: n1 n2 n3", "Step 2: a1 a2 a3", "Step 3: b1 b2 X"), []int{-1, 0, 1}},
		// Sharing an opening line with the old step 1 does not beat its text.
		{"renumbered with a common line", page("Step 1: Run this:\na1 a2 a3 a4"), page("Step 1: Run this:\nn1 n2 n3 n4", "Step 2: Run this:\na1 a2 a3 X"), []int{-1, 0}},
		{"headings traded", page("Setup: a1 a2 a3", "Usage: b1 b2 b3"), page("Install: a1 a2 X", "Setup: b1 b2 X"), []int{0, 1}},
		{"reworded on one line", page("A: the command checks policies and ignore files"), page("A: the command checks policies, ignore files and findings"), []int{0}},
		{"one line kept under a heading", page("A: kept\na b c d e f"), page("A: kept\nu v w x y z"), []int{0}},
		{"grown", page("A: a1 a2"), page("A: a1 a2\nn1 n2 n3 n4 n5 n6 n7 n8"), []int{0}},
		{"replaced under a heading", page("A: a b c d"), page("A: w x y z"), []int{-1}},
		{"renamed and half replaced", page("A: a b c d"), page("B: a b y z"), []int{0}},
		{"renamed and mostly replaced", page("A: a b c d"), page("B: a x y z"), []int{-1}},
		{"no text", page("A: ", "B: "), page("B: ", "C: "), []int{1, -1}},
		{"punctuation only", page("A: ---"), page("B: ---"), []int{-1}},
		{"no spaces between words", page("A: \u6587\u66f8\u3092\u66f4\u65b0"), page("B: \u6587\u66f8\u3092\u524a\u9664"), []int{0}},
		{"nothing before", nil, page("A: a"), []int{-1}},
		{"nothing after", page("A: a"), nil, []int{}},
	} {
		if got := pairSections(tt.base, tt.head); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}

// Line endings, trailing spaces and blank lines are not text, and a preamble
// has no heading to leave out.
func TestSectionText(t *testing.T) {
	heading := newSectionText(parser.Section{IsHeader: true, Text: "## Title\r\n\r\nOne  two\r\n  three \r\n"})
	if heading.text != "One  two\n  three" || heading.count != 3 || len(heading.lines) != 2 {
		t.Errorf("section: %+v", heading)
	}
	if preamble := newSectionText(parser.Section{Text: "One\ntwo"}); preamble.text != "One\ntwo" {
		t.Errorf("preamble: %+v", preamble)
	}
}

// A long page must not cost much: only edited sections are compared pairwise.
func BenchmarkPairSections(b *testing.B) {
	entries := []string{}
	for i := range 2000 {
		entries = append(entries, strings.Repeat("x", i%7)+": "+strings.Repeat("word"+strings.Repeat("y", i%50)+" ", 40)+string(rune('a'+i%26))+strings.Repeat("z", i/26))
	}
	base := page(entries...)
	for i := range entries {
		if i%10 == 0 {
			entries[i] += " edited"
		}
	}
	head := page(entries...)
	for b.Loop() {
		pairSections(base, head)
	}
}
