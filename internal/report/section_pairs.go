package report

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/noemaforge/rustydocs/internal/parser"
)

// A sectionOrigin says where the text of a head section comes from.
type sectionOrigin struct {
	// base is the index of the base section that most of its old text was in,
	// or -1 when the section is new.
	base int
	// newText reports a sentence that is not in the base section. Moved text
	// is not new.
	newText bool
	// removedAfter is the line of the section after which text was removed
	// from the page, or 0.
	removedAfter int
}

// textUnit is a sentence, or a line of code or of a table.
type textUnit struct {
	raw   string
	words []string // sorted
	// The unit is in lines first to last of the page.
	section, first, last int
	// match is the unit of the other page that this one was, or -1. kept
	// counts the words they share, and exact reports equal text.
	match, kept int
	exact       bool
}

// pageText is the text of a page's sections without headings.
type pageText struct {
	units []textUnit
	// ranges and counts hold the units and the number of words of a section.
	ranges [][2]int
	counts []int
	paths  []string
	titles []string
}

var (
	// blockStart matches a line that does not continue a paragraph.
	blockStart = regexp.MustCompile(`^(?:[-*+]|\d+[.)])\s|^[|><]`)
	// bareTag matches a tag that only wraps content. A self-closing tag can be
	// an imported snippet, and attributes can hold text.
	bareTag = regexp.MustCompile(`^</?[A-Za-z][\w.]*>$`)
)

func newPageText(sections []parser.Section) *pageText {
	p := &pageText{}
	for i, s := range sections {
		start := len(p.units)
		p.addSection(i, s)
		count := 0
		for _, u := range p.units[start:] {
			count += len(u.words)
		}
		kind := "text"
		if s.IsHeader {
			kind = "heading"
		}
		p.ranges = append(p.ranges, [2]int{start, len(p.units)})
		p.counts = append(p.counts, count)
		p.paths = append(p.paths, kind+"\x00"+strings.Join(s.HeadingPath, "\x00"))
		p.titles = append(p.titles, s.Title)
	}
	return p
}

func (p *pageText) section(i int) []textUnit { return p.units[p.ranges[i][0]:p.ranges[i][1]] }

func (p *pageText) addSection(index int, s parser.Section) {
	add := func(raw string, words []string, first, last int) {
		slices.Sort(words)
		p.units = append(p.units, textUnit{raw: raw, words: words, section: index, first: first, last: last, match: -1})
	}
	// A paragraph is collected first, so that wrapping it anew changes nothing.
	// One without any punctuation is taken line by line.
	type piece struct {
		text string
		line int
	}
	var paragraph []piece
	flush := func() {
		sentence, first := []string{}, 0
		byLine := !slices.ContainsFunc(paragraph, func(line piece) bool {
			return strings.HasSuffix(line.text, ":") || slices.ContainsFunc(splitSentences(line.text), func(part sentencePart) bool { return part.ends })
		})
		for i, line := range paragraph {
			for _, part := range splitSentences(line.text) {
				if len(sentence) == 0 {
					first = line.line
				}
				sentence = append(sentence, strings.Join(strings.Fields(part.text), " "))
				if part.ends || part.last && (byLine || i == len(paragraph)-1) {
					raw := strings.Join(sentence, " ")
					add(raw, splitWords(raw), first, line.line)
					sentence = sentence[:0]
				}
			}
		}
		paragraph = paragraph[:0]
	}
	fence := ""
	for i, line := range strings.Split(s.Text, "\n") {
		line = strings.TrimRightFunc(line, unicode.IsSpace)
		text, number := strings.TrimSpace(line), s.StartLine+i
		marker := fenceMarker(text)
		switch {
		case i == 0 && s.IsHeader:
		case fence != "":
			if marker == text && strings.HasPrefix(marker, fence) {
				fence = ""
				add(line, nil, number, number)
			} else if text != "" {
				add(line, splitWords(text), number, number)
			}
		case text == "":
			flush()
		case marker != "":
			flush()
			fence = marker
			add(line, nil, number, number)
		case bareTag.MatchString(text):
			flush()
			add(line, nil, number, number)
		case strings.HasPrefix(text, "|"), strings.HasPrefix(text, "<") && strings.HasSuffix(text, ">"):
			flush()
			add(line, splitWords(text), number, number)
		default:
			if blockStart.MatchString(text) {
				flush()
			}
			paragraph = append(paragraph, piece{text, number})
		}
	}
	flush()
}

// fenceMarker returns the run of backticks or tildes that opens or closes a
// code block, or "".
func fenceMarker(text string) string {
	for _, c := range []string{"`", "~"} {
		rest := strings.TrimLeft(text, c)
		if run := text[:len(text)-len(rest)]; len(run) >= 3 && !(c == "`" && strings.Contains(rest, c)) {
			return run
		}
	}
	return ""
}

type sentencePart struct {
	text string
	// ends reports that a sentence ends here, and last that the line does.
	ends, last bool
}

// splitSentences cuts a line after each sentence. A period after a digit does
// not end one: it is a list marker or a version.
func splitSentences(line string) []sentencePart {
	parts := []sentencePart{}
	runes := []rune(line)
	start := 0
	for i := 0; i < len(runes); i++ {
		end := i + 1
		switch runes[i] {
		case '。', '！', '？':
		case '.', '!', '?':
			for end < len(runes) && strings.ContainsRune("\"')]*_`”’", runes[end]) {
				end++
			}
			if i == 0 || unicode.IsDigit(runes[i-1]) || end < len(runes) && !unicode.IsSpace(runes[end]) {
				continue
			}
		default:
			continue
		}
		parts = append(parts, sentencePart{text: string(runes[start:end]), ends: true, last: end == len(runes)})
		start, i = end, end-1
	}
	if start < len(runes) {
		parts = append(parts, sentencePart{text: string(runes[start:]), last: true})
	}
	return parts
}

// splitWords returns the lower-case words of a text. Scripts written without
// spaces give one word for each character.
func splitWords(text string) []string {
	words := []string{}
	var word strings.Builder
	end := func() {
		if word.Len() > 0 {
			words = append(words, word.String())
			word.Reset()
		}
	}
	for _, r := range strings.ToLower(text) {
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

// originsOf finds where the sections of a page's head version come from.
//
// It follows sentences, not sections, because headings and places both
// mislead: renumbered steps trade headings, a page can repeat a heading, and a
// section can be moved, copied, split or merged. Each sentence of the base
// page is matched with at most one of the head page, equal text first and then
// text that shares half of its words, so boilerplate in a new section does not
// make it an old one. When a change copies a section and rewords every sentence
// of the original, the copy is taken for the original: inserting a step that
// resembles the next one looks just the same.
//
// A section under its old headings is old when any of its text is. Under other
// headings, half of its text or half of the base section's has to match.
func originsOf(base, head []parser.Section) []sectionOrigin {
	old, text := newPageText(base), newPageText(head)
	pairs := sectionPairs(old, text)
	matchEqual(old, text, pairs, func(u textUnit) string { return u.raw }, true)
	matchEqual(old, text, pairs, func(u textUnit) string { return strings.Join(u.words, " ") }, false)
	matchReworded(old, text)

	// kept[h][b] counts the words of head section h that were in section b.
	kept := make([]map[int]int, len(head))
	most := make([]int, len(base))
	for h := range head {
		kept[h] = map[int]int{}
		for _, u := range text.section(h) {
			if u.match >= 0 && u.kept > 0 {
				kept[h][old.units[u.match].section] += u.kept
			}
		}
		for b, n := range kept[h] {
			most[b] = max(most[b], n)
		}
	}
	origins := make([]sectionOrigin, len(head))
	for h := range head {
		origin := &origins[h]
		origin.base = -1
		total, largest := 0, 0
		for _, n := range kept[h] {
			total += n
			largest = max(largest, n)
		}
		for _, b := range slices.Sorted(maps.Keys(kept[h])) {
			n := kept[h][b]
			if old.paths[b] == text.paths[h] && n == most[b] && 2*n >= largest {
				origin.base = b
				break
			}
			if n == largest && origin.base < 0 {
				origin.base = b
			}
		}
		if b := origin.base; b >= 0 {
			n := kept[h][b]
			sameHeadings := old.paths[b] == text.paths[h] && n == most[b]
			if !sameHeadings && 2*total < text.counts[h] && 2*n < old.counts[b] {
				origin.base = -1
				continue
			}
			origin.newText = hasNewText(text.section(h), old.section(b))
		}
	}
	markRemovals(old, text, kept, origins)
	return origins
}

func hasNewText(units, base []textUnit) bool {
	before := map[string]bool{}
	for _, u := range base {
		before[u.raw] = true
	}
	return slices.ContainsFunc(units, func(u textUnit) bool { return len(u.words) > 0 && !u.exact && !before[u.raw] })
}

// markRemovals finds the base text that is nowhere on the head page, and marks
// the section that has the text from just before it, or else from just after,
// unless that is only a small part of what was there.
func markRemovals(old, text *pageText, kept []map[int]int, origins []sectionOrigin) {
	for b := range old.ranges {
		units := old.section(b)
		for i, u := range units {
			if u.match >= 0 || len(u.words) == 0 {
				continue
			}
			near := -1
			for j := i - 1; j >= 0 && near < 0; j-- {
				near = units[j].match
			}
			after := near >= 0
			for j := i + 1; j < len(units) && near < 0; j++ {
				near = units[j].match
			}
			if near < 0 {
				break // Nothing of this section is left.
			}
			place := text.units[near]
			origin := &origins[place.section]
			if origin.base < 0 || origin.removedAfter > 0 || origin.base != b && 2*kept[place.section][b] < old.counts[b] || slices.ContainsFunc(text.section(place.section), func(v textUnit) bool { return v.raw == u.raw }) {
				continue
			}
			origin.removedAfter = place.first
			if after {
				origin.removedAfter = place.last
			}
		}
	}
}

// pairLimit bounds the pairs that one repeated sentence or heading suggests,
// and windowSize the units that are compared with one unit for one word, so
// that the work does not grow with the square of the page.
const (
	pairLimit  = 1000
	windowSize = 200
)

type sectionPair struct{ base, head int }

// sectionPairs lists the pairs of sections that share a sentence or all their
// headings, in the order in which they get to match their text. Sections with
// the same headings come first, so a copy of a section does not replace it.
func sectionPairs(old, text *pageText) []sectionPair {
	votes := map[sectionPair]float64{}
	vote := func(base, head map[string][]int, weight func(key string) float64) {
		for key, bs := range base {
			hs := head[key]
			w := weight(key) / float64(max(len(bs), len(hs)))
			if len(bs)*len(hs) <= pairLimit {
				for _, b := range bs {
					for _, h := range hs {
						votes[sectionPair{b, h}] += w
					}
				}
				continue
			}
			for i := range min(len(bs), len(hs)) {
				votes[sectionPair{bs[i], hs[i]}] += w
			}
		}
	}
	byPath := func(p *pageText) map[string][]int {
		sections := map[string][]int{}
		for i, path := range p.paths {
			sections[path] = append(sections[path], i)
		}
		return sections
	}
	byText := func(p *pageText) map[string][]int {
		sections := map[string][]int{}
		for _, u := range p.units {
			if len(u.words) == 0 {
				continue
			}
			key := strings.Join(u.words, " ")
			if s := sections[key]; len(s) == 0 || s[len(s)-1] != u.section {
				sections[key] = append(s, u.section)
			}
		}
		return sections
	}
	vote(byPath(old), byPath(text), func(string) float64 { return 0 })
	vote(byText(old), byText(text), func(key string) float64 { return float64(strings.Count(key, " ") + 1) })

	rank := func(p sectionPair) int {
		switch {
		case old.paths[p.base] == text.paths[p.head]:
			return 0
		case old.titles[p.base] == text.titles[p.head]:
			return 1
		}
		return 2
	}
	pairs := slices.Collect(maps.Keys(votes))
	slices.SortFunc(pairs, func(a, b sectionPair) int {
		return cmp.Or(
			cmp.Compare(min(rank(a), 1), min(rank(b), 1)),
			cmp.Compare(votes[b], votes[a]),
			cmp.Compare(rank(a), rank(b)),
			cmp.Compare(abs(a.base-a.head), abs(b.base-b.head)),
			cmp.Compare(a.head, b.head), cmp.Compare(a.base, b.base))
	})
	return pairs
}

func abs(n int) int { return max(n, -n) }

// matchEqual matches the units of paired sections that have the same key.
func matchEqual(old, text *pageText, pairs []sectionPair, key func(textUnit) string, exact bool) {
	type place struct {
		section int
		key     string
	}
	free := map[place][]int{}
	for i, u := range old.units {
		if u.match < 0 {
			at := place{u.section, key(u)}
			free[at] = append(free[at], i)
		}
	}
	for _, pair := range pairs {
		for i := text.ranges[pair.head][0]; i < text.ranges[pair.head][1]; i++ {
			u := &text.units[i]
			if u.match >= 0 || !exact && len(u.words) == 0 {
				continue
			}
			at := place{pair.base, key(*u)}
			if units := free[at]; len(units) > 0 {
				free[at] = units[1:]
				old.units[units[0]].match = i
				u.match, u.kept, u.exact = units[0], len(u.words), exact
			}
		}
	}
}

// matchReworded matches the units that are left and share at least half of the
// words of the longer one.
func matchReworded(old, text *pageText) {
	frequency := map[string]int{}
	for _, p := range []*pageText{old, text} {
		for _, u := range p.units {
			if u.match < 0 {
				for _, word := range u.words {
					frequency[word]++
				}
			}
		}
	}
	// Two units that share half of their words share one of the rarer half, so
	// only those are looked up.
	rareWords := func(u textUnit) []string {
		words := slices.Clone(u.words)
		slices.SortStableFunc(words, func(a, b string) int { return cmp.Compare(frequency[a], frequency[b]) })
		return slices.Compact(words[:len(words)/2+1])
	}
	index := map[string][]int{}
	for i, u := range old.units {
		if u.match < 0 && len(u.words) > 0 {
			for _, word := range rareWords(u) {
				index[word] = append(index[word], i)
			}
		}
	}
	related := map[sectionPair]bool{}
	for _, u := range text.units {
		if u.match >= 0 {
			related[sectionPair{old.units[u.match].section, u.section}] = true
		}
	}
	type candidate struct {
		old, head, shared int
		share             float64
		related           bool
	}
	candidates := []candidate{}
	seen := map[int]int{}
	for i, u := range text.units {
		if u.match >= 0 || len(u.words) == 0 {
			continue
		}
		for _, word := range rareWords(u) {
			units := index[word]
			if len(units) > windowSize {
				at, _ := slices.BinarySearch(units, i*len(old.units)/len(text.units))
				from := min(max(0, at-windowSize/2), len(units)-windowSize)
				units = units[from : from+windowSize]
			}
			for _, j := range units {
				if last, ok := seen[j]; ok && last == i {
					continue
				}
				seen[j] = i
				v := old.units[j]
				longer := max(len(u.words), len(v.words))
				if 2*min(len(u.words), len(v.words)) < longer {
					continue
				}
				if shared := sharedWords(u.words, v.words); 2*shared >= longer {
					candidates = append(candidates, candidate{j, i, shared, float64(shared) / float64(longer),
						old.paths[v.section] == text.paths[u.section] || related[sectionPair{v.section, u.section}]})
				}
			}
		}
	}
	slices.SortFunc(candidates, func(a, b candidate) int {
		if a.related != b.related {
			if a.related {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(b.share, a.share), cmp.Compare(abs(a.old-a.head), abs(b.old-b.head)), cmp.Compare(a.head, b.head), cmp.Compare(a.old, b.old))
	})
	for _, c := range candidates {
		if u, v := &text.units[c.head], &old.units[c.old]; u.match < 0 && v.match < 0 {
			u.match, u.kept, v.match = c.old, c.shared, c.head
		}
	}
}

// sharedWords counts the words that two sorted lists have in common.
func sharedWords(a, b []string) int {
	shared := 0
	for i, j := 0, 0; i < len(a) && j < len(b); {
		switch cmp.Compare(a[i], b[j]) {
		case 0:
			shared++
			i, j = i+1, j+1
		case -1:
			i++
		default:
			j++
		}
	}
	return shared
}
