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
	// base is the index of the base section that the head section continues,
	// or -1 when it is new.
	base int
	// absorbed lists the other base sections that are mostly in this one.
	absorbed []int
	// editedAt is the line of the first sentence that is not in the base
	// section, or the line after which text was removed from the page, or 0.
	// Moved text is not an edit.
	editedAt int
}

// textUnit is a sentence, or a line of code or of a table.
type textUnit struct {
	// raw is the text without spaces and plain its words in order.
	raw, plain string
	words      []string // sorted
	prose      bool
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
}

const (
	tagPattern     = `</?[A-Za-z][\w.]*>`
	commentPattern = `<!--.*?-->|\{/\*.*?\*/\}`
)

var (
	quoteMarker = regexp.MustCompile(`^(?:> ?)+`)
	listMarker  = regexp.MustCompile(`^(?:[-*+]|\d+[.)])\s+(?:\[[ xX]\]\s+)?`)
	// noText matches a line that only wraps content, such as <Steps> or
	// :::note, and comments. A self-closing tag can be an imported snippet,
	// and attributes can hold text.
	noText = regexp.MustCompile(`^(?:` + tagPattern + `|` + commentPattern + `|:::+ *\w*|\s)+$`)
	// outerTags matches such tags around a line's text.
	outerTags = regexp.MustCompile(`^(?:` + tagPattern + `)+|(?:` + tagPattern + `)+$`)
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
	}
	return p
}

func (p *pageText) section(i int) []textUnit { return p.units[p.ranges[i][0]:p.ranges[i][1]] }

// addSection splits a section into units. Spacing, wrapping, and the markers
// of lists, quotes and code blocks are not text.
func (p *pageText) addSection(index int, s parser.Section) {
	add := func(text string, prose bool, first, last int) {
		words := splitWords(text)
		if len(words) == 0 {
			return
		}
		plain := " " + strings.Join(words, " ") + " "
		slices.Sort(words)
		raw := strings.Join(strings.Fields(text), "")
		p.units = append(p.units, textUnit{raw: raw, plain: plain, words: words, prose: prose, section: index, first: first, last: last, match: -1})
	}
	// A paragraph is collected first, so that wrapping it anew changes nothing.
	type piece struct {
		text string
		line int
	}
	var paragraph []piece
	flush := func() {
		sentence, first := "", 0
		for i, line := range paragraph {
			for _, part := range splitSentences(line.text) {
				if sentence == "" {
					first = line.line
				}
				sentence += part.text + " "
				if part.ends || i == len(paragraph)-1 && part.last {
					add(sentence, true, first, line.line)
					sentence = ""
				}
			}
		}
		paragraph = paragraph[:0]
	}
	fence, quote := "", 0
	for i, line := range strings.Split(s.Text, "\n") {
		if i == 0 && s.IsHeader {
			continue
		}
		text, number := strings.TrimSpace(line), s.StartLine+i
		if fence == "" {
			marker := quoteMarker.FindString(text)
			if depth := strings.Count(marker, ">"); depth != quote {
				flush()
				quote = depth
			}
			text = strings.TrimSpace(text[len(marker):])
		} else if quote > 0 {
			text = strings.TrimSpace(quoteMarker.ReplaceAllString(text, ""))
		}
		marker := fenceMarker(text)
		switch {
		case fence != "":
			if marker == text && strings.HasPrefix(marker, fence) {
				fence = ""
			} else {
				add(text, false, number, number)
			}
		case marker != "":
			flush()
			fence = marker
		case text == "" || noText.MatchString(text):
			flush()
		case strings.HasPrefix(text, "|"), strings.HasPrefix(text, "<") && strings.HasSuffix(text, ">") && !outerTags.MatchString(text):
			flush()
			add(text, false, number, number)
		default:
			if item := listMarker.FindString(text); item != "" {
				flush()
				text = text[len(item):]
			}
			if text = outerTags.ReplaceAllString(text, ""); text != "" {
				paragraph = append(paragraph, piece{text, number})
			}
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
		case '。', '！', '？', '।', '॥', '؟', '۔':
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
// page is matched with at most one of the head page, so boilerplate in a new
// section does not make it an old one. Sections that have the most in common
// match first, and headings only break a tie. When a change copies a section
// and also rewords the original, the copy can be taken for the original:
// inserting a step that resembles the next one looks just the same.
//
// A section under its old headings is old when any of its text is. Under other
// headings, half of its text or half of the base section's has to match.
func originsOf(base, head []parser.Section) []sectionOrigin {
	old, text := newPageText(base), newPageText(head)
	pairs := sectionPairs(old, text)
	matchEqual(old, text, pairs, func(u textUnit) string { return u.plain + u.raw }, true)
	matchEqual(old, text, pairs, func(u textUnit) string { return u.plain }, false)
	matchReworded(old, text)
	matchParts(old, text)

	// kept[h][b] counts the words of head section h that were in section b.
	kept := make([]map[int]int, len(head))
	origins := make([]sectionOrigin, len(head))
	for h := range head {
		kept[h] = map[int]int{}
		total := 0
		for _, u := range text.section(h) {
			if u.match >= 0 {
				kept[h][old.units[u.match].section] += u.kept
				total += u.kept
			}
		}
		origin := &origins[h]
		origin.base = -1
		from := slices.Sorted(maps.Keys(kept[h]))
		slices.SortStableFunc(from, func(a, b int) int { return cmp.Compare(kept[h][b], kept[h][a]) })
		if own := slices.IndexFunc(from, func(b int) bool { return old.paths[b] == text.paths[h] }); own >= 0 {
			origin.base = from[own]
		} else if len(from) > 0 && (2*total >= text.counts[h] || 2*kept[h][from[0]] >= old.counts[from[0]]) {
			origin.base = from[0]
		}
		for _, b := range from {
			if origin.base >= 0 && b != origin.base && 2*kept[h][b] >= old.counts[b] {
				origin.absorbed = append(origin.absorbed, b)
			}
		}
	}
	markEdits(old, text, origins)
	return origins
}

// markEdits sets editedAt where a section has a new sentence, and where base
// text is nowhere on the head page. Removed text belongs to the section that
// continues its own and has the nearest text before it, or else after it.
func markEdits(old, text *pageText, origins []sectionOrigin) {
	type place struct {
		section int
		raw     string
	}
	count := func(p *pageText) (map[string]int, map[place]bool) {
		total, in := map[string]int{}, map[place]bool{}
		for _, u := range p.units {
			total[u.raw]++
			in[place{u.section, u.raw}] = true
		}
		return total, in
	}
	before, inBase := count(old)
	after, inHead := count(text)
	mark := func(h, line int) {
		if at := &origins[h].editedAt; *at == 0 || line < *at {
			*at = line
		}
	}
	for _, u := range text.units {
		if b := origins[u.section].base; b >= 0 && !u.exact && after[u.raw] > before[u.raw] && !inBase[place{b, u.raw}] {
			mark(u.section, u.first)
		}
	}

	// Sections that only absorbed a base section count when none continues it.
	continued := make([]bool, len(old.ranges))
	for _, o := range origins {
		if o.base >= 0 {
			continued[o.base] = true
		}
	}
	for b := range old.ranges {
		units := old.section(b)
		near := func(i int) int {
			m := units[i].match
			if m < 0 {
				return -1
			}
			if o := origins[text.units[m].section]; o.base == b || !continued[b] && slices.Contains(o.absorbed, b) {
				return m
			}
			return -1
		}
		next := make([]int, len(units)+1)
		next[len(units)] = -1
		for i := len(units) - 1; i >= 0; i-- {
			if next[i] = near(i); next[i] < 0 {
				next[i] = next[i+1]
			}
		}
		previous := -1
		for i, u := range units {
			if m := near(i); m >= 0 {
				previous = m
			}
			if u.match >= 0 || before[u.raw] <= after[u.raw] {
				continue
			}
			at, line := previous, 0
			if at >= 0 {
				line = text.units[at].last
			} else if at = next[i]; at >= 0 {
				line = text.units[at].first
			}
			if at >= 0 && !inHead[place{text.units[at].section, u.raw}] {
				mark(text.units[at].section, line)
			}
		}
	}
}

// pairLimit bounds the pairs that one repeated word or heading suggests, and
// windowSize the units that are compared with one unit for one word, so that
// the work does not grow with the square of the page.
const (
	pairLimit  = 400
	windowSize = 200
)

type sectionPair struct{ base, head int }

// sectionPairs lists the pairs of sections that share words or all their
// headings, in the order in which they get to match their text: first those
// that share the most, where a word counts less the more sections have it.
func sectionPairs(old, text *pageText) []sectionPair {
	// Whole numbers, because the order of a map must not change a sum.
	votes := map[sectionPair]int{}
	vote := func(base, head map[string][]int, weight int) {
		for key, bs := range base {
			hs := head[key]
			w := weight / max(len(bs), len(hs))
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
	byWord := func(p *pageText) map[string][]int {
		sections := map[string][]int{}
		for _, u := range p.units {
			for _, word := range u.words {
				if s := sections[word]; len(s) == 0 || s[len(s)-1] != u.section {
					sections[word] = append(s, u.section)
				}
			}
		}
		return sections
	}
	vote(byPath(old), byPath(text), 0)
	vote(byWord(old), byWord(text), 1<<20)

	otherHeadings := func(p sectionPair) int {
		if old.paths[p.base] == text.paths[p.head] {
			return 0
		}
		return 1
	}
	pairs := slices.Collect(maps.Keys(votes))
	slices.SortFunc(pairs, func(a, b sectionPair) int {
		return cmp.Or(
			cmp.Compare(votes[b], votes[a]),
			cmp.Compare(otherHeadings(a), otherHeadings(b)),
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
			if u.match >= 0 {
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

// matchParts matches a sentence that is left with a longer one that contains
// it, in related sections: most of a sentence was removed, or much was added.
// Three words in a row are needed to tell it from chance.
func matchParts(old, text *pageText) {
	free := make([][]int, len(old.ranges))
	for i, u := range old.units {
		if u.match < 0 && u.prose {
			free[u.section] = append(free[u.section], i)
		}
	}
	byPath := map[string][]int{}
	for b, path := range old.paths {
		if len(free[b]) > 0 && len(byPath[path]) < windowSize/10 {
			byPath[path] = append(byPath[path], b)
		}
	}
	bases := make([][]int, len(text.ranges))
	for h := range bases {
		bases[h] = slices.Clone(byPath[text.paths[h]])
		for _, u := range text.section(h) {
			if u.match >= 0 && len(free[old.units[u.match].section]) > 0 {
				bases[h] = append(bases[h], old.units[u.match].section)
			}
		}
		slices.Sort(bases[h])
		bases[h] = slices.Compact(bases[h])
	}
	for i := range text.units {
		u := &text.units[i]
		if u.match >= 0 || !u.prose {
			continue
		}
		best := -1
		for _, b := range bases[u.section] {
			units := free[b]
			if len(units) > windowSize {
				r := text.ranges[u.section]
				from := (len(units) - windowSize) * (i - r[0]) / (r[1] - r[0])
				units = units[from : from+windowSize]
			}
			for _, j := range units {
				v := old.units[j]
				shorter, longer := u.plain, v.plain
				if len(shorter) > len(longer) {
					shorter, longer = longer, shorter
				}
				n := min(len(u.words), len(v.words))
				if v.match < 0 && n >= 3 && n > u.kept && strings.Contains(longer, shorter) {
					best, u.kept = j, n
				}
			}
		}
		if best >= 0 {
			u.match, old.units[best].match = best, i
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
