package report

import (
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
}

func newPageText(sections []parser.Section) *pageText {
	p := &pageText{}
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
	directive   = regexp.MustCompile(`^:::+ *\w*`)
	// ruler matches thematic breaks and the underlines of headings.
	ruler = regexp.MustCompile(`^(?:(?:[-*_]\s*){3,}|=+|-+)$`)
	// tableRuler is the line below the header of a table.
	tableRuler = regexp.MustCompile(`^\|?\s*:?-+:?\s*(?:\|\s*:?-+:?\s*)*\|?$`)
)

// addSection splits a section into units and returns its source.
func (p *pageText) addSection(index int, s parser.Section) string {
	add := func(text []glyph, prose bool) {
		first, last := 0, 0
		var sb strings.Builder
		for _, g := range text {
			sb.WriteRune(g.r)
			if !unicode.IsSpace(g.r) {
				if last = g.line; first == 0 {
					first = g.line
				}
			}
		}
		if last == 0 {
			return
		}
		key := textKey(sb.String())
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
	for i, line := range strings.Split(s.Text, "\n") {
		if i == 0 && s.IsHeader {
			continue
		}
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
		marker := quoteMarker.FindString(text)
		if depth := strings.Count(marker, ">"); depth != quote {
			flush()
			quote, rows = depth, 0
		}
		text = strings.TrimSpace(text[len(marker):])
		isTable := strings.Contains(text, "|")
		if !isTable {
			rows = 0
		}
		if !ruler.MatchString(text) {
			if item := listMarker.FindString(text); item != "" {
				flush()
				text = text[len(item):]
			}
		}
		if fence = fenceMarker(text); fence != "" {
			flush()
			continue
		}
		source.WriteString(raw + "\n")
		switch {
		case text == "" || ruler.MatchString(text):
			flush()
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
			content := glyphs(text, number)
			if strings.ContainsAny(text[:1], "<{") && isBlank(withoutFormatting(content)) {
				flush() // A line with only tags or comments is between paragraphs.
				continue
			}
			if len(paragraph) > 0 {
				paragraph = append(paragraph, glyph{r: '\n', line: number})
			}
			paragraph = append(paragraph, content...)
			inTag = opensTag(text, false)
		}
	}
	flush()
	return textKey(source.String())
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
		names := map[string]bool{}
		for _, name := range strings.Fields(`a abbr article aside audio b blockquote br button caption center cite
			code col colgroup dd del details dfn div dl dt em figcaption figure font footer h1 h2 h3 h4 h5 h6 header hr i
			iframe img input ins kbd label li main mark nav ol p picture pre q s samp script section small source span
			strike strong style sub summary sup svg table tbody td tfoot th thead tr tt u ul var video`) {
			names[name] = true
		}
		return names
	}()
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
				attributes := strings.TrimSpace(strings.TrimSuffix(m[2], "/"))
				switch {
				case !isTag(m[1]) && !strings.Contains(attributes, "="):
				case attributes == "" && (!strings.HasSuffix(m[2], "/") || htmlTags[strings.ToLower(m[1])]):
					length = len(m[0])
					space(i)
				default:
					length = len(m[0])
					space(i)
					keep(i+1, i+len([]rune(m[0]))-1)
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
