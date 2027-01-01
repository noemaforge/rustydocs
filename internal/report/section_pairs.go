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
	// key is the text without formatting and plain its words in order.
	key, plain string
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
	// whole is the text of a section, however it is cut into units.
	whole  []string
	paths  []string
	titles []string
}

const (
	tagPattern     = `</?[A-Za-z][\w.]*\s*>|<[bh]r\s*/>`
	commentPattern = `<!--.*?-->|\{/\*.*?\*/\}`
)

var (
	quoteMarker = regexp.MustCompile(`^(?:> ?)+`)
	listMarker  = regexp.MustCompile(`^(?:[-*+]|\d+[.)])\s+(?:\[[ xX]\]\s+)?`)
	directive   = regexp.MustCompile(`^:::+ *\w*`)
	// ruler matches thematic breaks and the underlines of headings.
	ruler = regexp.MustCompile(`^(?:(?:[-*_]\s*){3,}|=+|-+)$`)
	// tableRuler is the line below the header of a table.
	tableRuler = regexp.MustCompile(`^\|?\s*:?-+:?\s*(?:\|\s*:?-+:?\s*)*\|?$`)
	// wrapper matches tags that only wrap content, such as <Steps>, and
	// comments, or a code span, where they are text. A self-closing tag can be
	// an imported snippet, and attributes can hold text.
	wrapper  = regexp.MustCompile("`[^`]*`|" + tagPattern + `|` + commentPattern)
	autolink = regexp.MustCompile(`<(\w+:[^<>\s]+)>`)
)

// withoutWrappers removes the tags that only wrap content, and comments.
func withoutWrappers(line string) string {
	return wrapper.ReplaceAllStringFunc(line, func(match string) string {
		if match[0] == '`' {
			return match
		}
		return ""
	})
}

// unformatted returns a text without spaces and the characters of Markdown
// that change only its looks.
func unformatted(text string) string {
	runes := []rune(autolink.ReplaceAllString(text, "$1"))
	isWord := func(i int) bool {
		return i >= 0 && i < len(runes) && (unicode.IsLetter(runes[i]) || unicode.IsDigit(runes[i]))
	}
	isSpace := func(i int) bool { return i < 0 || i >= len(runes) || unicode.IsSpace(runes[i]) }
	var sb strings.Builder
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch r {
		case '`': // What is in a code span is not Markdown.
			start := i
			for i+1 < len(runes) && runes[i+1] == '`' {
				i++
			}
			if code, ok := codeSpan(runes[i+1:], i+1-start); ok {
				sb.WriteString(strings.Join(strings.Fields(string(code)), ""))
				i += len(code) + i + 1 - start
			}
			continue
		case '\\', '|':
			continue
		case '*', '_': // Not in a_b, a\_b or 2*3.
			before := i - 1
			for before >= 0 && runes[before] == '\\' {
				before--
			}
			if !isWord(before) || !isWord(i+1) {
				continue
			}
		case '<': // A tag, but not in a < b.
			if isWord(i+1) || i+1 < len(runes) && runes[i+1] == '/' {
				continue
			}
		case '>':
			if !isSpace(i - 1) {
				continue
			}
		}
		if !unicode.IsSpace(r) {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// codeSpan returns the text up to the next run of n backticks.
func codeSpan(text []rune, n int) ([]rune, bool) {
	run := 0
	for i, r := range text {
		if r == '`' {
			run++
		}
		if last := i == len(text)-1; run == n && (last || text[i+1] != '`') {
			return text[:i+1-n], true
		}
		if r != '`' || i+1 < len(text) && text[i+1] != '`' {
			run = 0
		}
	}
	return nil, false
}

// textKey identifies a text by its words and its other characters.
func textKey(text string) string {
	return strings.Join(splitWords(text), " ") + "\x00" + unformatted(text)
}

func newPageText(sections []parser.Section) *pageText {
	p := &pageText{}
	for i, s := range sections {
		start := len(p.units)
		p.addSection(i, s)
		count := 0
		var plain, rest strings.Builder
		for _, u := range p.units[start:] {
			count += len(u.words)
			words, other, _ := strings.Cut(u.key, "\x00")
			plain.WriteString(words + " ")
			rest.WriteString(other)
		}
		p.whole = append(p.whole, plain.String()+"\x00"+rest.String())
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

// addSection splits a section into units. Spacing, wrapping, and the markers
// of lists, quotes and code blocks are not text.
func (p *pageText) addSection(index int, s parser.Section) {
	add := func(text string, prose, code bool, first, last int) {
		words := splitWords(text)
		if len(words) == 0 {
			return
		}
		plain := strings.Join(words, " ")
		slices.Sort(words)
		key := textKey(text)
		if code {
			key = plain + "\x00" + strings.Join(strings.Fields(text), "")
		}
		p.units = append(p.units, textUnit{key: key, plain: " " + plain + " ", words: words, prose: prose, section: index, first: first, last: last, match: -1})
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
					add(sentence, true, false, first, line.line)
					sentence = ""
				}
			}
		}
		paragraph = paragraph[:0]
	}
	fence, quote, table := "", 0, false
	for i, line := range strings.Split(s.Text, "\n") {
		if i == 0 && s.IsHeader {
			continue
		}
		text, number := strings.TrimSpace(line), s.StartLine+i
		if fence == "" {
			marker := quoteMarker.FindString(text)
			if depth := strings.Count(marker, ">"); depth != quote {
				flush()
				quote, table = depth, false
			}
			text = strings.TrimSpace(text[len(marker):])
		} else if quote > 0 {
			text = strings.TrimSpace(quoteMarker.ReplaceAllString(text, ""))
		}
		marker := fenceMarker(text)
		table = table && text != "" && marker == ""
		switch {
		case fence != "":
			if marker == text && strings.HasPrefix(marker, fence) {
				fence = ""
			} else {
				add(text, false, true, number, number)
			}
		case marker != "":
			flush()
			fence = marker
		case ruler.MatchString(text):
			flush()
		case directive.MatchString(text):
			flush()
			add(directive.ReplaceAllString(text, ""), false, false, number, number)
		case len(paragraph) > 0 && strings.Contains(text, "|") && tableRuler.MatchString(text):
			header := paragraph[len(paragraph)-1]
			paragraph = paragraph[:len(paragraph)-1]
			flush()
			add(header.text, false, false, header.line, header.line)
			table = true
		case table || strings.HasPrefix(text, "|"):
			flush()
			add(withoutWrappers(text), false, false, number, number)
		default:
			if item := listMarker.FindString(text); item != "" {
				flush()
				text = text[len(item):]
			}
			if text = strings.TrimSpace(withoutWrappers(text)); text == "" {
				flush()
			} else {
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
	matchWhole(old, text, pairs)
	matchEqual(old, text, pairs, func(u textUnit) string { return u.key }, true)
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
		key     string
	}
	count := func(p *pageText) (map[string]int, map[place]int) {
		total, in := map[string]int{}, map[place]int{}
		for _, title := range p.titles { // A heading can become text.
			total[textKey(title)]++
		}
		for _, u := range p.units {
			total[u.key]++
			in[place{u.section, u.key}]++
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
		if b := origins[u.section].base; b >= 0 && !u.exact && after[u.key] > before[u.key] && inHead[place{u.section, u.key}] > inBase[place{b, u.key}] {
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
			if u.match >= 0 || before[u.key] <= after[u.key] {
				continue
			}
			at, line := previous, 0
			if at >= 0 {
				line = text.units[at].last
			} else if at = next[i]; at >= 0 {
				line = text.units[at].first
			}
			if at >= 0 && inHead[place{text.units[at].section, u.key}] < inBase[place{b, u.key}] {
				mark(text.units[at].section, line)
			}
		}
	}
}

// pairLimit bounds the pairs that one repeated word or heading suggests, and
// windowSize the units that are compared with one unit, so that the work does
// not grow with the square of the page.
const (
	pairLimit  = 400
	windowSize = 200
)

type sectionPair struct{ base, head int }

// sectionPairs lists the pairs of sections that share words or headings, in
// the order in which they get to match their text: first those that share the
// most, where a word counts less the more sections have it. What very many
// sections have suggests no pair.
func sectionPairs(old, text *pageText) []sectionPair {
	// Whole numbers, because the order of a map must not change a sum.
	votes := map[sectionPair]int{}
	vote := func(index func(*pageText) map[string][]int, weight int) {
		heads := index(text)
		for key, bs := range index(old) {
			hs := heads[key]
			if len(bs)*len(hs) > pairLimit {
				continue
			}
			for _, b := range bs {
				for _, h := range hs {
					votes[sectionPair{b, h}] += weight / max(len(bs), len(hs))
				}
			}
		}
	}
	bySection := func(keys func(*pageText) []string) func(*pageText) map[string][]int {
		return func(p *pageText) map[string][]int {
			sections := map[string][]int{}
			for i, key := range keys(p) {
				sections[key] = append(sections[key], i)
			}
			return sections
		}
	}
	byUnit := func(keys func(textUnit) []string) func(*pageText) map[string][]int {
		return func(p *pageText) map[string][]int {
			sections := map[string][]int{}
			for _, u := range p.units {
				for _, key := range keys(u) {
					if s := sections[key]; len(s) == 0 || s[len(s)-1] != u.section {
						sections[key] = append(s, u.section)
					}
				}
			}
			return sections
		}
	}
	vote(bySection(func(p *pageText) []string { return p.paths }), 0)
	vote(bySection(func(p *pageText) []string { return p.titles }), 0)
	vote(bySection(func(p *pageText) []string { return p.whole }), 0)
	vote(byUnit(func(u textUnit) []string { return []string{u.plain} }), 1<<20)
	vote(byUnit(func(u textUnit) []string { return u.words }), 1<<20)

	headings := func(p sectionPair) int {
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
			cmp.Compare(votes[b], votes[a]),
			cmp.Compare(headings(a), headings(b)),
			cmp.Compare(abs(a.base-a.head), abs(b.base-b.head)),
			cmp.Compare(a.head, b.head), cmp.Compare(a.base, b.base))
	})
	return pairs
}

func abs(n int) int { return max(n, -n) }

// matchWhole matches the sections whose text is the same, even when a change
// of formatting cut it into other units.
func matchWhole(old, text *pageText, pairs []sectionPair) {
	match := func(b, h int) {
		base, head := old.ranges[b], text.ranges[h]
		for i := base[0]; i < base[1]; i++ {
			old.units[i].match = head[0]
		}
		for i := head[0]; i < head[1]; i++ {
			u := &text.units[i]
			u.match, u.kept, u.exact = base[0], len(u.words), true
		}
	}
	// A section that has the same title and all of the text comes first in the
	// pairs. It is the same section, and not the copy that is equal.
	taken := map[*pageText]map[int]bool{old: {}, text: {}}
	isFree := func(p *pageText, i int) bool {
		return p.counts[i] > 0 && p.units[p.ranges[i][0]].match < 0 && !taken[p][i]
	}
	for _, pair := range pairs {
		if !isFree(old, pair.base) || !isFree(text, pair.head) {
			continue
		}
		if old.whole[pair.base] == text.whole[pair.head] {
			match(pair.base, pair.head)
		} else if old.titles[pair.base] == text.titles[pair.head] {
			taken[old][pair.base], taken[text][pair.head] = true, true
		}
	}
	// Sections that are like very many others are matched in their order.
	free := map[string][]int{}
	for b, whole := range old.whole {
		if isFree(old, b) {
			free[whole] = append(free[whole], b)
		}
	}
	for h, whole := range text.whole {
		if same := free[whole]; len(same) > 0 && isFree(text, h) {
			match(same[0], h)
			free[whole] = same[1:]
		}
	}
}

// matchEqual matches the units of paired sections that have the same key.
func matchEqual(old, text *pageText, pairs []sectionPair, key func(textUnit) string, exact bool) {
	type place struct {
		section int
		key     string
	}
	index := func(p *pageText) map[place][]int {
		free := map[place][]int{}
		for i, u := range p.units {
			if u.match < 0 {
				at := place{u.section, key(u)}
				free[at] = append(free[at], i)
			}
		}
		return free
	}
	olds, heads := index(old), index(text)
	for _, pair := range pairs {
		// The shorter section is read, as a long one can have many pairs.
		p, section := text, pair.head
		if len(old.section(pair.base)) < len(text.section(pair.head)) {
			p, section = old, pair.base
		}
		for _, u := range p.section(section) {
			from, to := place{pair.base, key(u)}, place{pair.head, key(u)}
			if b, h := olds[from], heads[to]; u.match < 0 && len(b) > 0 && len(h) > 0 {
				olds[from], heads[to] = b[1:], h[1:]
				head := &text.units[h[0]]
				old.units[b[0]].match = h[0]
				head.match, head.kept, head.exact = b[0], len(head.words), exact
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
	for h := range text.ranges {
		bases := slices.Clone(byPath[text.paths[h]])
		for _, u := range text.section(h) {
			if u.match >= 0 {
				bases = append(bases, old.units[u.match].section)
			}
		}
		slices.Sort(bases)
		candidates := []int{}
		for _, b := range slices.Compact(bases) {
			candidates = append(candidates, free[b]...)
		}
		if len(candidates) == 0 {
			continue
		}
		start, end := text.ranges[h][0], text.ranges[h][1]
		for i := start; i < end; i++ {
			u := &text.units[i]
			if u.match >= 0 || !u.prose {
				continue
			}
			near := candidates
			if len(near) > windowSize {
				from := (len(near) - windowSize) * (i - start) / (end - start)
				near = near[from : from+windowSize]
			}
			best := -1
			for _, j := range near {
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
			if best >= 0 {
				u.match, old.units[best].match = best, i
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
