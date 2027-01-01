package report

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"github.com/noemaforge/rustydocs/internal/parser"
)

// sameText is the share of its text that a section has to keep to be
// recognized under another heading. Git uses the same share for renamed files.
const sameText = 0.5

// sectionText is a section's text without its heading and blank lines.
type sectionText struct {
	path, title, text string
	lines             map[string]bool // those with a word in them
	words             map[string]int
	count             int
}

func newSectionText(s parser.Section) sectionText {
	t := sectionText{path: strings.Join(s.HeadingPath, "\x00"), title: s.Title, lines: map[string]bool{}, words: map[string]int{}}
	kept := []string{}
	for i, line := range strings.Split(s.Text, "\n") {
		line = strings.TrimRightFunc(line, unicode.IsSpace)
		if line == "" || i == 0 && s.IsHeader {
			continue
		}
		kept = append(kept, line)
		words := splitWords(line)
		for _, word := range words {
			t.words[word]++
		}
		if t.count += len(words); len(words) > 0 {
			t.lines[line] = true
		}
	}
	t.text = strings.Join(kept, "\n")
	return t
}

// splitWords returns the lower-case words of a line. Scripts written without
// spaces give one word for each character.
func splitWords(line string) []string {
	words := []string{}
	var word strings.Builder
	end := func() {
		if word.Len() > 0 {
			words = append(words, word.String())
			word.Reset()
		}
	}
	for _, r := range strings.ToLower(line) {
		switch {
		case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar):
			end()
			words = append(words, string(r))
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r):
			word.WriteRune(r)
		default:
			end()
		}
	}
	end()
	return words
}

// pairSections finds the base section that each head section of a page came
// from, as an index into base or -1. No base section is used twice.
//
// It goes by the text, because headings and places both mislead: renumbered
// steps trade headings, a page can repeat a heading, and a moved section is
// all new lines to a diff. Equal text pairs first. Sections that were edited
// then pair by how much text they share, with the heading as a tie-breaker. A
// section whose text was replaced pairs with nothing, even under its old
// heading.
func pairSections(base, head []parser.Section) []int {
	olds, news := make([]sectionText, len(base)), make([]sectionText, len(head))
	for i, s := range base {
		olds[i] = newSectionText(s)
	}
	for i, s := range head {
		news[i] = newSectionText(s)
	}
	pairs := slices.Repeat([]int{-1}, len(head))
	used := make([]bool, len(base))

	type key struct{ heading, text string }
	for _, heading := range []func(sectionText) string{
		func(t sectionText) string { return t.path },
		func(t sectionText) string { return t.title },
		nil,
	} {
		keyOf := func(t sectionText) (key, bool) {
			if heading == nil {
				return key{text: t.text}, t.count > 0
			}
			return key{heading(t), t.text}, true
		}
		same := map[key][]int{}
		for i, old := range olds {
			if k, ok := keyOf(old); ok && !used[i] {
				same[k] = append(same[k], i)
			}
		}
		for i, text := range news {
			if pairs[i] >= 0 {
				continue
			}
			if k, ok := keyOf(text); ok && len(same[k]) > 0 {
				pairs[i], same[k] = same[k][0], same[k][1:]
				used[pairs[i]] = true
			}
		}
	}

	type candidate struct {
		old, new int
		score    float64
	}
	candidates := []candidate{}
	for i, text := range news {
		if pairs[i] >= 0 {
			continue
		}
		for j, old := range olds {
			if !used[j] {
				if score := similarity(old, text); score > 0 {
					candidates = append(candidates, candidate{j, i, score})
				}
			}
		}
	}
	distance := func(c candidate) int { return max(c.old-c.new, c.new-c.old) }
	slices.SortFunc(candidates, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(distance(a), distance(b)), cmp.Compare(a.new, b.new), cmp.Compare(a.old, b.old))
	})
	for _, c := range candidates {
		if pairs[c.new] < 0 && !used[c.old] {
			pairs[c.new], used[c.old] = c.old, true
		}
	}
	return pairs
}

// similarity scores how likely text is an edited version of old, or returns 0
// when it is not one. Under the same headings it is enough that a line is
// still there.
func similarity(old, text sectionText) float64 {
	if old.count == 0 || text.count == 0 {
		return 0
	}
	shared := 0
	for word, n := range text.words {
		shared += min(n, old.words[word])
	}
	share := float64(shared) / float64(max(old.count, text.count))
	// A section that only grew or shrank keeps the shorter text.
	kept := float64(shared) / float64(min(old.count, text.count))
	switch {
	case old.path == text.path:
		if kept >= sameText || sharesLine(old, text) {
			return share + 0.25
		}
	case old.title == text.title:
		if kept >= sameText {
			return share + 0.15
		}
	case share >= sameText:
		return share
	}
	return 0
}

func sharesLine(a, b sectionText) bool {
	for line := range a.lines {
		if b.lines[line] {
			return true
		}
	}
	return false
}
