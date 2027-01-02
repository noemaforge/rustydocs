package report

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/noemaforge/rustydocs/internal/parser"
)

// textUnit is a sentence, or a line of code or of a table.
type textUnit struct {
	// key is the text without formatting and plain its words in order.
	key, plain string
	// words is sorted, and empty for a line such as "}".
	words []string
	prose bool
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
	// whole is the text of a section without formatting, and source the text
	// with it, without spaces and the markers of code blocks. A change that
	// keeps either one is a change of formatting, however it moved the places
	// where the text is cut into units.
	whole, source []string
	paths, titles []string
	isMDX         bool
}

// componentLine matches a line that starts with the tag of a component.
var componentLine = regexp.MustCompile(`^ {0,3}</?[A-Z]\w*[a-z][\w.]*(?:[\s/>]|$)`)

// isMDX reports whether a page uses components outside of its code.
func isMDX(sections []parser.Section) bool {
	for _, s := range sections {
		fence := ""
		for line := range strings.Lines(s.Text) {
			marker := fenceMarker(strings.TrimSpace(line))
			switch {
			case fence == "" && marker == "" && componentLine.MatchString(line):
				return true
			case fence == "":
				fence = marker
			case marker == strings.TrimSpace(line) && strings.HasPrefix(marker, fence):
				fence = ""
			}
		}
	}
	return false
}

// readPages reads the two versions of a page. When only one is MDX, indented
// text in the other is read in the way that leaves more of it unchanged.
func readPages(base, head []parser.Section) (old, text *pageText) {
	baseMDX, headMDX := isMDX(base), isMDX(head)
	old, text = newPageText(base, baseMDX), newPageText(head, headMDX)
	if baseMDX != headMDX {
		if o, t := newPageText(base, true), newPageText(head, true); wordsInBoth(o, t) > wordsInBoth(old, text) {
			return o, t
		}
	}
	return old, text
}

// wordsInBoth counts the words of the units that both pages have.
func wordsInBoth(a, b *pageText) int {
	count, words := map[string]int{}, 0
	for _, u := range a.units {
		count[u.key]++
	}
	for _, u := range b.units {
		if count[u.key] > 0 {
			count[u.key]--
			words += len(u.words)
		}
	}
	return words
}

// newPageText reads the sections of a page. In MDX, indented text is not code.
func newPageText(sections []parser.Section, isMDX bool) *pageText {
	p := &pageText{isMDX: isMDX}
	for i, s := range sections {
		start := len(p.units)
		p.source = append(p.source, p.addSection(i, s))
		count := 0
		var plain, rest strings.Builder
		for _, u := range p.units[start:] {
			count += len(u.words)
			words, other, _ := strings.Cut(u.key, "\x00")
			plain.WriteString(words + " ")
			rest.WriteString(other)
		}
		p.whole = append(p.whole, strings.Join(strings.Fields(plain.String()), " ")+"\x00"+rest.String())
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

// textKey identifies a text by its words and its other characters, whatever
// its spacing is.
func textKey(text string) string {
	return strings.Join(splitWords(text), " ") + "\x00" + strings.Join(strings.Fields(text), "")
}

var (
	quoteMarker = regexp.MustCompile(`^(?:> ?)+`)
	listMarker  = regexp.MustCompile(`^(?:[-*+]|\d+[.)])(?:\s+|$)`)
	// indented matches the first line of a note or a tab in MkDocs, whose text
	// is indented.
	indented  = regexp.MustCompile(`^(?:(?:!!!|\?\?\?\+?) +\w|=== +["'])`)
	directive = regexp.MustCompile(`^:::+ *\w*`)
	footnote  = regexp.MustCompile(`^\[\^[^\]]+\]:(?:\s|$)`)
	// definition matches a link definition, whose address and title can be on
	// lines of their own.
	definition        = regexp.MustCompile(`^\[[^\]^][^\]]*\]:\s*`)
	definitionAddress = regexp.MustCompile(`^(?:<[^>]*>|\S+)(?:\s+(?:"[^"]*"|'[^']*'|\([^)]*\)))?$`)
	definitionTitle   = regexp.MustCompile(`^(?:"[^"]*"|'[^']*'|\([^)]*\))$`)
	// ruler matches thematic breaks and the underlines of headings.
	ruler = regexp.MustCompile(`^(?:(?:[-*_]\s*){3,}|=+|-+)$`)
	// tableRuler is the line below the header of a table.
	tableRuler = regexp.MustCompile(`^\|?\s*:?-+:?\s*(?:\|\s*:?-+:?\s*)*\|?$`)
)

// addSection splits a section into units and returns its source.
func (p *pageText) addSection(index int, s parser.Section) string {
	add := func(text []glyph, prose bool) {
		first, last := 0, 0
		for _, g := range text {
			if !unicode.IsSpace(g.r) {
				if last = g.line; first == 0 {
					first = g.line
				}
			}
		}
		if last == 0 {
			return
		}
		key := keyOf(text)
		plain, _, _ := strings.Cut(key, "\x00")
		words := strings.Fields(plain)
		slices.Sort(words)
		p.units = append(p.units, textUnit{key: key, plain: " " + plain + " ", words: words, prose: prose, section: index, first: first, last: last, match: -1})
	}
	// A paragraph is collected first, so that wrapping it anew changes nothing.
	var paragraph []glyph
	flush := func() {
		for _, sentence := range splitSentences(withoutFormatting(paragraph)) {
			add(sentence, true)
		}
		paragraph = nil
	}
	var source strings.Builder
	fence, quote, rows, inTag := "", 0, 0, false
	// Indented code can start after a blank line. items holds the columns
	// where the text of the open list items starts, and outside those of the
	// items that a quote is in.
	afterBlank, items, outside := true, []int{}, []int{}
	content := func() int {
		if len(items) == 0 {
			return 0
		}
		return items[len(items)-1]
	}
	closeItems := func(indent int) {
		for content() > indent {
			items = items[:len(items)-1]
		}
	}
	lines := strings.Split(s.Text, "\n")
	if s.IsHeader {
		lines[0] = ""
	}
	next := func(i int) string {
		if i+1 == len(lines) {
			return ""
		}
		return strings.TrimSpace(quoteMarker.ReplaceAllString(strings.TrimSpace(lines[i+1]), ""))
	}
	unclosed := map[string]bool{}
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		text, number := strings.TrimSpace(line), s.StartLine+i
		raw := text
		if fence != "" {
			if quote > 0 {
				text = strings.TrimSpace(quoteMarker.ReplaceAllString(text, ""))
			}
			if marker := fenceMarker(text); marker == text && strings.HasPrefix(marker, fence) {
				fence = ""
				continue
			}
			source.WriteString(raw + "\n")
			add(glyphs(text, number), false)
			continue
		}
		if inTag = inTag && text != ""; inTag && quote == 0 {
			source.WriteString(raw + "\n")
			paragraph = append(paragraph, glyphs("\n"+text, number)...)
			inTag = opensTag(text, true)
			continue
		}
		canBeCode := afterBlank && !p.isMDX && len(paragraph) == 0
		afterBlank = false
		indent := indentation(line)
		if marker := quoteMarker.FindString(text); !canBeCode || quote > 0 || indent < content()+4 {
			if depth := strings.Count(marker, ">"); depth != quote {
				flush()
				if quote == 0 {
					closeItems(indent)
					outside = items
				}
				if items = nil; depth == 0 {
					items = outside
				}
				quote, rows = depth, 0
				canBeCode = !p.isMDX
			}
			if marker != "" {
				indent = indentation(text[len(marker):])
				text = strings.TrimSpace(text[len(marker):])
			}
		}
		if text != "" && len(paragraph) == 0 {
			closeItems(indent)
			if canBeCode && indent >= content()+4 {
				source.WriteString(raw + "\n")
				add(glyphs(text, number), false)
				afterBlank = true
				continue
			}
		}
		if closing := opensComment(text); closing != "" && !unclosed[closing] {
			end := slices.IndexFunc(lines[i+1:], func(l string) bool { return strings.Contains(l, closing) })
			if unclosed[closing] = end < 0; end >= 0 {
				flush()
				i += end
				_, lines[i+1], _ = strings.Cut(lines[i+1], closing)
				continue
			}
		}
		isTable := strings.Contains(text, "|")
		if !isTable {
			rows = 0
		}
		if item := listMarker.FindString(text); item != "" && !ruler.MatchString(text) {
			// In a paragraph, only the number 1 starts a list.
			if number := strings.TrimRight(item, ".) \t"); len(paragraph) == 0 || indent < content() || strings.Contains("-*+1", number) {
				flush()
				closeItems(indent)
				text = text[len(item):]
				items = append(items, indent+min(len(item), len(strings.TrimSpace(item))+4))
				afterBlank = text == ""
			}
		}
		if fence = fenceMarker(text); fence != "" {
			flush()
			if title := fenceTitle(text[len(fence):]); title != "" {
				source.WriteString(title + "\n")
				add(glyphs(title, number), false)
			}
			continue
		}
		source.WriteString(raw + "\n")
		switch {
		case text == "" || ruler.MatchString(text):
			flush()
			afterBlank = true
		case footnote.MatchString(text):
			flush()
			paragraph = glyphs(text, number)
			closeItems(indent)
			items = append(items, indent+4) // Its next paragraphs are indented.
		case len(paragraph) == 0 && isDefinition(text, next(i)):
			line := glyphs(text, number)
			if definition.FindString(text) == text {
				i++
				source.WriteString(next(i-1) + "\n")
				line = append(line, glyphs("\n"+next(i-1), number+1)...)
			}
			if definitionTitle.MatchString(next(i)) {
				i++
				source.WriteString(next(i-1) + "\n")
				line = append(line, glyphs("\n"+next(i-1), s.StartLine+i)...)
			}
			add(withoutFormatting(line), false)
		case indented.MatchString(text):
			flush()
			closeItems(indent)
			items = append(items, indent+4)
			add(withoutFormatting(glyphs(text, number)), false)
		case directive.MatchString(text):
			flush()
			add(withoutFormatting(glyphs(directive.ReplaceAllString(text, ""), number)), false)
		case isTable && tableRuler.MatchString(text) && (rows == 1 || rows == 0 && len(paragraph) > 0):
			if rows == 0 {
				header := len(paragraph)
				for header > 0 && paragraph[header-1].r != '\n' {
					header--
				}
				row := paragraph[header:]
				paragraph = paragraph[:header]
				flush()
				add(tableRow(row), false)
			}
			rows = 2
		case rows > 0 || strings.HasPrefix(text, "|"):
			flush()
			add(tableRow(glyphs(text, number)), false)
			rows++
		default:
			line := glyphs(text, number)
			if strings.ContainsAny(text[:1], "<{") && isBlank(withoutFormatting(line)) {
				flush() // A line with only tags or comments is between paragraphs.
				continue
			}
			if len(paragraph) > 0 {
				paragraph = append(paragraph, glyph{r: '\n', line: number})
			}
			paragraph = append(paragraph, line...)
			inTag = opensTag(text, false)
		}
	}
	flush()
	return textKey(source.String())
}

// isDefinition reports whether a line, with the next one, defines a link.
func isDefinition(text, next string) bool {
	label := definition.FindString(text)
	if label == text {
		text = next
	}
	return label != "" && definitionAddress.MatchString(strings.TrimPrefix(text, label))
}

// indentation returns the column where the text of a line starts.
func indentation(line string) int {
	column := 0
	for _, r := range line {
		switch r {
		case ' ':
			column++
		case '\t':
			column += 4 - column%4
		default:
			return column
		}
	}
	return column
}

// opensComment returns the end of the comment that a line starts and does not
// end, or "".
func opensComment(text string) string {
	for opening, closing := range map[string]string{"<!--": "-->", "{/*": "*/}"} {
		if rest, ok := strings.CutPrefix(text, opening); ok && !strings.Contains(rest, closing) {
			return closing
		}
	}
	return ""
}

var (
	titleWord   = regexp.MustCompile(`^[\p{Lu}\p{Lo}]|\p{Lu}{2}|[^.]\.[^.]`)
	quotedTitle = regexp.MustCompile(`\b(?:title|filename|name)=(?:"([^"]*)"|'([^']*)'|([^\s"'{]+))`)
	// fenceOption matches what sets the looks of a code block.
	fenceOption = regexp.MustCompile(`(?i)(?:[\w-]+=)?(?:\{[^}]*\}|"[^"]*"|'[^']*')|(?:^|\s)(?:[\w-]+=)?/[^/]*/\w*(?:\s|$)|[\w-]+=\S+|\b(?:(?:show|no)?LineNumbers|lines|(?:no)?wrap|expandable|copy|twoslash)\b`)
)

// fenceTitle returns the title of a code block, which is after its language.
func fenceTitle(info string) string {
	if m := quotedTitle.FindStringSubmatch(info); m != nil {
		return m[1] + m[2] + m[3]
	}
	info = strings.TrimSpace(info)
	if strings.HasPrefix(info, "{") {
		return ""
	}
	_, rest, _ := strings.Cut(info, " ")
	words := strings.Fields(fenceOption.ReplaceAllString(rest, " "))
	// Other words are options too, such as "live", unless one looks like a name.
	start := slices.IndexFunc(words, titleWord.MatchString)
	if start < 0 {
		return ""
	}
	return strings.Join(words[start:], " ")
}

var headingEnd = regexp.MustCompile(`\s*\{#[^}]*\}\s*$|\s+#+\s*$`)

// titleKeys returns the keys that a heading can have as text, with or without
// its number, and with or without a colon or period at its end.
func titleKeys(title string) []string {
	title = headingEnd.ReplaceAllString(headingEnd.ReplaceAllString(title, ""), "")
	title = strings.TrimRight(title, ":. ")
	keys := map[string]bool{}
	for _, start := range []string{title, title[len(listMarker.FindString(title)):]} {
		for _, end := range []string{"", ":", "."} {
			for _, sentence := range splitSentences(withoutFormatting(glyphs(start+end, 0))) {
				if !isBlank(sentence) {
					keys[keyOf(sentence)] = true
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(keys))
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

// A glyph is a character of a page.
type glyph struct {
	r    rune
	line int
	// literal marks what is in a code span, a tag or a link: it is neither
	// formatting nor the end of a sentence.
	literal bool
}

func glyphs(text string, line int) []glyph {
	result := make([]glyph, 0, len(text))
	for _, r := range text {
		result = append(result, glyph{r: r, line: line})
	}
	return result
}

func keyOf(text []glyph) string {
	var sb strings.Builder
	for _, g := range text {
		sb.WriteRune(g.r)
	}
	return textKey(sb.String())
}

func isBlank(text []glyph) bool {
	return !slices.ContainsFunc(text, func(g glyph) bool { return !unicode.IsSpace(g.r) })
}

// tableRow returns a row without formatting. The places of its cells count, but
// not the pipes around the row, nor empty cells at its end.
func tableRow(row []glyph) []glyph {
	cells := [][]glyph{}
	start := 0
	for i := 0; i <= len(row); i++ {
		switch {
		case i < len(row) && row[i].r == '\\':
			i++
		case i >= len(row) || row[i].r == '|':
			cells = append(cells, withoutFormatting(row[start:min(i, len(row))]))
			start = i + 1
		}
	}
	if start <= len(row) && len(row) > 0 && row[len(row)-1].r == '\\' {
		cells = append(cells, withoutFormatting(row[start:]))
	}
	if len(cells) > 1 && isBlank(cells[0]) && row[0].r == '|' {
		cells = cells[1:]
	}
	for len(cells) > 0 && isBlank(cells[len(cells)-1]) {
		cells = cells[:len(cells)-1]
	}
	result := []glyph{}
	for i, cell := range cells {
		if i > 0 {
			result = append(result, glyph{r: '|', line: row[0].line, literal: true})
		}
		result = append(result, cell...)
	}
	return result
}

const tagName = `[A-Za-z][\w.:-]*`

var (
	tag      = regexp.MustCompile(`^</?(` + tagName + `)((?:\s[^<>]*)?/?)>`)
	tagStart = regexp.MustCompile(`^<(` + tagName + `)(?:\s|$)`)
	autolink = regexp.MustCompile(`^<[A-Za-z][\w+.-]*:[^<>\s]+>`)
	// component matches the names of components, but not <ORG> or <YOUR_KEY>.
	component = regexp.MustCompile(`^[A-Z][\w.]*[a-z][\w.]*$`)
	// htmlTags are the elements that occur in Markdown. In others, such as
	// <org>, the name is a placeholder.
	htmlTags = func() map[string]bool {
		names := maps.Clone(inlineTags)
		for _, name := range strings.Fields(`article aside audio blockquote br button caption center col colgroup
			dd details dfn div dl dt figcaption figure footer h1 h2 h3 h4 h5 h6 header hr iframe img input label li main
			nav ol p picture pre script section source style summary svg table tbody td tfoot th thead tr ul video`) {
			names[name] = true
		}
		return names
	}()
	// inlineTags are those that can be inside a word.
	inlineTags = map[string]bool{"a": true, "abbr": true, "b": true, "cite": true, "code": true, "del": true,
		"em": true, "font": true, "i": true, "ins": true, "kbd": true, "mark": true, "q": true, "s": true,
		"samp": true, "small": true, "span": true, "strike": true, "strong": true, "sub": true, "sup": true,
		"tt": true, "u": true, "var": true}
)

func isTag(name string) bool { return component.MatchString(name) || htmlTags[strings.ToLower(name)] }

// opensTag reports whether a tag is open at the end of a line.
func opensTag(line string, open bool) bool {
	if at := strings.LastIndexByte(line, '<'); at >= 0 {
		name := tagStart.FindStringSubmatch(line[at:])
		return name != nil && isTag(name[1]) && !strings.Contains(line[at:], ">")
	}
	return open && !strings.Contains(line, ">")
}

// withoutFormatting removes what changes only the looks of a text: emphasis,
// escapes, the marks of code spans and links, comments, and tags that only
// wrap content, such as <Steps>. It removes whole constructs only, as a single
// "<" or "_" is text. A self-closing component can be an imported snippet, and
// attributes can hold text, so those stay.
func withoutFormatting(text []glyph) []glyph {
	var sb strings.Builder
	offsets := make([]int, len(text)+1)
	for i, g := range text {
		offsets[i] = sb.Len()
		sb.WriteRune(g.r)
	}
	source := sb.String()
	offsets[len(text)] = len(source)

	// The next run of as many backticks closes a code span.
	runs := map[int][]int{}
	for i := 0; i < len(text); {
		n := runLength(text, i)
		if text[i].r == '`' {
			runs[n] = append(runs[n], i)
		}
		i += n
	}
	result := make([]glyph, 0, len(text))
	keep := func(from, to int) {
		for _, g := range text[from:to] {
			g.literal = true
			result = append(result, g)
		}
	}
	space := func(i int) { result = append(result, glyph{r: ' ', line: text[i].line}) }
	marks := []emphasis{}
	openComment := map[string]bool{"-->": true, "*/}": true}
	for i := 0; i < len(text); {
		n := 1
		switch r := text[i].r; r {
		case '\\':
			if i+1 < len(text) && (text[i+1].r == '\n' || isASCIIPunct(text[i+1].r)) {
				if n = 2; text[i+1].r != '\n' {
					keep(i+1, i+2)
				} else {
					space(i)
				}
			} else {
				result = append(result, text[i])
			}
		case '`':
			n = runLength(text, i)
			for len(runs[n]) > 0 && runs[n][0] <= i {
				runs[n] = runs[n][1:]
			}
			if len(runs[n]) > 0 {
				end := runs[n][0]
				keep(i+n, end)
				n = end + n - i
			} else {
				keep(i, i+n)
			}
		case '<', '{':
			rest := source[offsets[i]:]
			length := 0
			opening, closing := "<!--", "-->"
			if r == '{' {
				opening, closing = "{/*", "*/}"
			}
			if strings.HasPrefix(rest, opening) && openComment[closing] {
				if at := strings.Index(rest[len(opening):], closing); at >= 0 {
					length = len(opening) + at + len(closing)
					space(i)
				}
				openComment[closing] = length > 0
			} else if m := autolink.FindString(rest); r == '<' && m != "" {
				length = len(m)
				keep(i+1, i+len([]rune(m))-1)
			} else if m := tag.FindStringSubmatch(rest); r == '<' && m != nil {
				name, attributes := strings.ToLower(m[1]), strings.TrimSpace(strings.TrimSuffix(m[2], "/"))
				isSelfClosing := strings.HasSuffix(m[2], "/")
				switch {
				case !isTag(m[1]) && !strings.Contains(attributes, "="):
				case attributes == "" && (!isSelfClosing || htmlTags[name]):
					if length = len(m[0]); !inlineTags[name] {
						space(i)
					}
				default:
					length = len(m[0])
					end := i + len([]rune(m[0])) - 1
					if isSelfClosing && htmlTags[name] { // <img> and <img /> are the same.
						end--
					}
					space(i)
					keep(i+1, end)
					space(i)
				}
			}
			if length == 0 {
				result = append(result, text[i])
				break
			}
			for i+n < len(text) && offsets[i+n] < offsets[i]+length {
				n++
			}
		case '*', '_':
			n = runLength(text, i)
			marks = append(marks, newEmphasis(text, i, n, len(result)))
			result = append(result, text[i:i+n]...)
		default:
			result = append(result, text[i])
		}
		i += n
	}
	return withoutEmphasis(result, marks)
}

func runLength(text []glyph, i int) int {
	n := 1
	for i+n < len(text) && text[i+n].r == text[i].r {
		n++
	}
	return n
}

func isASCIIPunct(r rune) bool {
	return r < unicode.MaxASCII && (unicode.IsPunct(r) || unicode.IsSymbol(r))
}

// emphasis is a run of asterisks or underscores that can open or close
// emphasis, as CommonMark defines it.
type emphasis struct {
	r           rune
	at, n       int
	open, close bool
}

func newEmphasis(text []glyph, i, n, at int) emphasis {
	isSpace := func(i int) bool { return i < 0 || i >= len(text) || unicode.IsSpace(text[i].r) }
	isPunct := func(i int) bool {
		return i >= 0 && i < len(text) && (unicode.IsPunct(text[i].r) || unicode.IsSymbol(text[i].r))
	}
	before, after := i-1, i+n
	left := !isSpace(after) && (!isPunct(after) || isSpace(before) || isPunct(before))
	right := !isSpace(before) && (!isPunct(before) || isSpace(after) || isPunct(after))
	e := emphasis{text[i].r, at, n, left, right}
	if e.r == '_' {
		e.open, e.close = left && (!right || isPunct(before)), right && (!left || isPunct(after))
	}
	return e
}

// maxOpenEmphasis bounds the search for the start of emphasis.
const maxOpenEmphasis = 16

// withoutEmphasis removes the marks that have a partner.
func withoutEmphasis(text []glyph, marks []emphasis) []glyph {
	remove := map[int]bool{}
	drop := func(from, n int) {
		for i := range n {
			remove[from+i] = true
		}
	}
	open := []emphasis{}
	for _, e := range marks {
		for i := len(open) - 1; e.close && e.n > 0 && i >= max(0, len(open)-maxOpenEmphasis); i-- {
			start := &open[i]
			if start.r != e.r {
				continue
			}
			n := min(start.n, e.n)
			drop(start.at+start.n-n, n)
			drop(e.at, n)
			start.n, e.n, e.at = start.n-n, e.n-n, e.at+n
			if open = open[:i+1]; start.n == 0 {
				open = open[:i]
			}
			i = len(open)
		}
		if e.open && e.n > 0 {
			open = append(open, e)
		}
	}
	if len(remove) == 0 {
		return text
	}
	result := make([]glyph, 0, len(text))
	for i, g := range text {
		if !remove[i] {
			result = append(result, g)
		}
	}
	return result
}

// splitSentences cuts a text after each sentence. A period after a digit does
// not end one: it is a list marker or a version.
func splitSentences(text []glyph) [][]glyph {
	sentences := [][]glyph{}
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i].literal {
			continue
		}
		end := i + 1
		switch text[i].r {
		case '。', '！', '？', '।', '॥', '؟', '۔':
		case '.', '!', '?':
			for end < len(text) && strings.ContainsRune("\"')]*_”’", text[end].r) {
				end++
			}
			if i == 0 || unicode.IsDigit(text[i-1].r) || end < len(text) && !unicode.IsSpace(text[end].r) {
				continue
			}
		default:
			continue
		}
		sentences = append(sentences, text[start:end])
		start, i = end, end-1
	}
	return append(sentences, text[start:])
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
