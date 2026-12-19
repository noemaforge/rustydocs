package parser

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// importDeclaration is one MDX import declaration: its byte span, without the
// line terminator, its one-based, inclusive line span, the local names it
// binds (none for a side-effect import) and its module specifier, as written
// between the quotes.
//
// The span runs from the "import" keyword through the trailing text its line
// may carry (see importDeclarations); a declaration followed on the same line
// by another one ends where that one starts. coreEnd is where the statement
// proper ends: after the module specifier.
type importDeclaration struct {
	start, end, coreEnd int
	startLine, endLine  int
	bindings            []string
	specifier           string
}

// importDeclarations is the one recognizer of MDX import declarations. The
// import map (buildImportMap), import masking for section parsing
// (parseChunks, enrichChunks, LeadLines) and review's import lines (PageLead)
// all read its answer, so the lines a page's imports occupy and the names they
// bind cannot disagree: a line is either a declaration everywhere or nowhere.
// Each of those reads a page's declarations once.
//
// A declaration is recognized where MDX (micromark-extension-mdxjs-esm, as in
// @mdx-js/mdx 3.1.1) reads ESM. An ESM block starts with a line that begins
// at column one with "import " or "export " — the keyword and a space — and
// runs to the next blank line, or past it while its JavaScript is still open
// (esmLexer). It starts only where the line before leaves nothing to continue
// (flowState): ESM cannot interrupt a paragraph, so an import line after a
// paragraph line is text, as is one inside a block quote or list item (not at
// column one, or continuing the item's paragraph), inside a JSX tag or an MDX
// expression such as a {/* comment */}, inside fenced code, or indented. A
// heading, fence, thematic break, empty block quote or list item, or a line
// holding only JSX tags and expressions leaves the next line free to start
// one. Within a block, a later line that begins, after whitespace, with
// "import" and any ECMAScript whitespace or a newline is a declaration as
// well, as JavaScript reads it.
//
// The declaration must parse as an ECMAScript import declaration: a
// side-effect import (import "x"), or an import clause — a default binding, a
// namespace import (* as NS), named imports ({ A, B as C, "d-e" as D }), or a
// default binding followed by one of the latter two — then "from" and a quoted
// module specifier. Whitespace, newlines and JavaScript comments may appear
// between tokens, so a statement may span lines. Import attributes
// (with { type: "json" }) are not accepted: MDX's parser, acorn at ecmaVersion
// 2024, rejects them.
//
// The text after the statement on its last line is held to what MDX accepts
// there, since every statement of an ESM block must be an import or export
// declaration. Allowed, in this order: spaces, tabs and /* block */ comments
// (which may continue onto later lines; the declaration then ends on the
// comment's closing line), at most one ";" terminating the statement, more
// blanks and block comments, then either the line end, a // line comment
// running to the line end, or — after the ";", or after a U+2028 or U+2029
// that ends the statement as a JavaScript line terminator — another import
// declaration held to the same rule, or an export declaration. Every
// declaration of such a chain is recognized, or none is. An export is not
// parsed: the rest of its line is masked with the import, and any later line
// it continues onto stays text, as a standalone export always does.
// Everything else — prose, JSX, a second ";" (an empty statement, which MDX
// rejects) — leaves the line unrecognized: it stays visible section text and
// binds nothing, rather than a line MDX would not compile swallowing rendered
// content or binding names.
//
// The scan starts after the frontmatter, by the rule section parsing uses
// (frontmatterLines), so an indented YAML block scalar that reads like an
// import binds nothing; and a byte order mark at offset 0 is not part of the
// first line, so a page saved with one keeps its first-line import. Fences are
// read as MDX reads them (fenceRules): a fence line may be indented any
// amount, and none opens inside an MDX comment, an ESM block or a JSX tag
// spanning lines, whose lines are never given to the fenceTracker.
//
// The cost is linear in the page: each line is read once, a construct that
// spans lines is read once and skipped, and block-comment ends are indexed
// once (jsText).
func importDeclarations(src string) []importDeclaration {
	fences := newFenceTracker(fenceRules{mdxComments: true, anyIndent: true})
	body := frontmatterByteEnd(src)
	text := &jsText{src: src}
	var (
		out   []importDeclaration
		state = flowStart
		esm   esmLexer
	)
	line := 1 + strings.Count(src[:body], "\n")
	// record adds a recognized chain and returns the offset of the line after it.
	record := func(decls []importDeclaration, pos int) int {
		for i := range decls {
			d := &decls[i]
			d.startLine = line + strings.Count(src[pos:d.start], "\n")
			d.endLine = d.startLine + strings.Count(src[d.start:d.end], "\n")
		}
		out = append(out, decls...)
		last := decls[len(decls)-1]
		// An export ending the chain may open a bracket the block reads on.
		esm.operand = false // a statement starts
		esm.scan(src, last.coreEnd, last.end)
		return lineEndAfter(src, last.end)
	}
	for pos := body; pos < len(src); {
		next := lineEndAfter(src, pos)
		start := pos
		if start == 0 {
			start = len(byteOrderMark(src))
		}
		eol := lineEnd(src, pos)
		// A line of an ESM block is JavaScript, never a fence; every other
		// line MDX reads as Markdown goes to the fence tracker.
		resume := next
		if state != flowESM {
			var fenced bool
			if resume, fenced = fences.line(src, pos, eol, next); fenced {
				state = flowStart
				line++
				pos = next
				continue
			}
		}
		switch {
		case isMarkdownBlank(src[start:eol]):
			if state != flowESM || !esm.open() {
				state, esm = flowStart, esmLexer{}
			}
		case state == flowESM:
			// A line of the block: an import here is JavaScript's to read.
			if p, ok := text.skipSpace(start, false); ok && esm.atTop() && hasJSWord(src, p, "import") {
				if decls, ok := importLine(text, p); ok {
					next = record(decls, pos)
					break
				}
			}
			esm.scan(src, start, eol)
		case !state.inParagraph() && strings.HasPrefix(src[start:], "import "):
			if decls, ok := importLine(text, start); ok {
				state, esm = flowESM, esmLexer{}
				next = record(decls, pos)
			} else {
				// Not a declaration this recognizer reads: MDX could not
				// compile the line, and it is kept as text.
				state = flowParagraph
			}
		case !state.inParagraph() && strings.HasPrefix(src[start:], "export "):
			state, esm = flowESM, esmLexer{}
			esm.scan(src, start, eol)
		default:
			i := skipMarkdownSpace(src, start, eol)
			if c := src[i]; c == '<' || c == '{' {
				// JSX and expressions may span lines; what they hold is
				// never a declaration. Either way the reading resumes after
				// them, so no byte is read twice.
				end, flow := mdxFlowEnd(src, i, len(src))
				state = flowParagraph
				if flow {
					state = flowStart
				}
				if end > eol {
					next = lineEndAfter(src, min(end, len(src)-1))
				}
			} else {
				state = classifyFlowLine(src, i, eol, state, i > start)
			}
		}
		// An MDX comment the fence tracker skipped is read past too.
		next = max(next, resume)
		line += strings.Count(src[pos:next], "\n")
		pos = next
	}
	return out
}

// byteOrderMark returns the UTF-8 byte order mark s starts with, or "". Editors
// on Windows save one; it is not part of the first line's text.
func byteOrderMark(s string) string {
	if strings.HasPrefix(s, "\ufeff") {
		return "\ufeff"
	}
	return ""
}

// lineEndAfter returns the offset of the line following the one at i.
func lineEndAfter(src string, i int) int {
	if nl := strings.IndexByte(src[i:], '\n'); nl >= 0 {
		return i + nl + 1
	}
	return len(src)
}

// jsText is the page as JavaScript tokens read it, with the offsets of every
// "*/" indexed on first use: finding a block comment's end is then a binary
// search, not a scan to the end of the page — a page of unterminated "/*" on
// import-looking lines would otherwise cost time quadratic in its length.
type jsText struct {
	src     string
	closes  []int
	indexed bool
}

// blockCommentEnd returns the offset after the "*/" closing the block comment
// opened at i, or false when it is never closed.
func (t *jsText) blockCommentEnd(i int) (int, bool) {
	if !t.indexed {
		t.indexed = true
		for j := 0; ; {
			k := strings.Index(t.src[j:], "*/")
			if k < 0 {
				break
			}
			t.closes = append(t.closes, j+k)
			j += k + 1
		}
	}
	n := sort.SearchInts(t.closes, i+2)
	if n == len(t.closes) {
		return i, false
	}
	return t.closes[n] + 2, true
}

// importLine recognizes the declarations starting at i under the trailing-text
// rule importDeclarations documents.
func importLine(t *jsText, i int) ([]importDeclaration, bool) {
	src := t.src
	var decls []importDeclaration
	for {
		d, ok := parseImportStatement(t, i)
		if !ok {
			return nil, false
		}
		p, ended, ok := t.skipStatementSpace(d.coreEnd)
		if !ok {
			return nil, false
		}
		terminated := p < len(src) && src[p] == ';'
		if terminated {
			if p, _, ok = t.skipStatementSpace(p + 1); !ok {
				return nil, false
			}
		}
		if p == len(src) || src[p] == '\n' {
			d.end = p
			return append(decls, d), true
		}
		terminated = terminated || ended
		if terminated && hasJSWord(src, p, "export") {
			// An export declaration is ESM too and renders nothing; it is not
			// parsed, so the rest of the line is taken as its text.
			d.end = lineEnd(src, p)
			return append(decls, d), true
		}
		if !terminated || !hasJSWord(src, p, "import") {
			return nil, false
		}
		d.end = p
		decls = append(decls, d)
		i = p
	}
}

// skipStatementSpace skips what may follow a statement on its line: blanks,
// comments, and the line terminators U+2028 and U+2029, which end the line for
// JavaScript (ended) but not for Markdown. It reports false for an
// unterminated block comment.
func (t *jsText) skipStatementSpace(i int) (p int, ended, ok bool) {
	p, ok = t.skipSpace(i, false)
	for ok && p < len(t.src) && jsUnicodeLineTerminator(t.src, p) {
		ended = true
		p, ok = t.skipSpace(p+len("\u2028"), false)
	}
	return p, ended, ok
}

// parseImportStatement parses one import declaration starting at the keyword
// at i, up to its specifier; d.end is left for the caller.
func parseImportStatement(t *jsText, i int) (importDeclaration, bool) {
	d := importDeclaration{start: i}
	if !hasJSWord(t.src, i, "import") {
		return d, false
	}
	l := jsLexer{text: t, src: t.src, pos: i + len("import")}
	if l.pos >= len(l.src) || jsWhiteSpaceLen(l.src, l.pos) == 0 && l.src[l.pos] != '\n' && l.src[l.pos] != '\r' {
		return d, false
	}
	c, ok := l.peek()
	if !ok {
		return d, false
	}
	if c != '"' && c != '\'' {
		switch {
		case c == '{':
			ok = l.namedImports(&d.bindings)
		case c == '*':
			ok = l.namespaceImport(&d.bindings)
		default:
			var name string
			if name, ok = l.identifier(); ok {
				d.bindings = append(d.bindings, name)
				if c, _ := l.peek(); c == ',' {
					l.pos++
					switch c, _ := l.peek(); c {
					case '{':
						ok = l.namedImports(&d.bindings)
					case '*':
						ok = l.namespaceImport(&d.bindings)
					default:
						ok = false
					}
				}
			}
		}
		if !ok || !l.keyword("from") {
			return d, false
		}
	}
	if d.specifier, ok = l.stringLiteral(); !ok || d.specifier == "" {
		return d, false
	}
	d.coreEnd = l.pos
	return d, true
}

// jsLexer reads the few JavaScript tokens an import declaration is made of.
// Every read skips whitespace, newlines and comments first.
type jsLexer struct {
	text *jsText
	src  string
	pos  int
}

// peek returns the next significant byte without consuming it; false at the
// end of input or in an unterminated block comment.
func (l *jsLexer) peek() (byte, bool) {
	p, ok := l.text.skipSpace(l.pos, true)
	if !ok || p >= len(l.src) {
		return 0, false
	}
	l.pos = p
	return l.src[p], true
}

// punct consumes c if it is the next significant byte.
func (l *jsLexer) punct(c byte) bool {
	if got, ok := l.peek(); ok && got == c {
		l.pos++
		return true
	}
	return false
}

// identifier consumes an IdentifierName.
func (l *jsLexer) identifier() (string, bool) {
	if _, ok := l.peek(); !ok {
		return "", false
	}
	end := identifierEnd(l.src, l.pos)
	if end == l.pos {
		return "", false
	}
	name := l.src[l.pos:end]
	l.pos = end
	return name, true
}

// keyword consumes the identifier word if it is next.
func (l *jsLexer) keyword(word string) bool {
	save := l.pos
	if name, ok := l.identifier(); ok && name == word {
		return true
	}
	l.pos = save
	return false
}

// stringLiteral consumes a single- or double-quoted string on one line and
// returns its contents as written, escapes included.
func (l *jsLexer) stringLiteral() (string, bool) {
	q, ok := l.peek()
	if !ok || (q != '"' && q != '\'') {
		return "", false
	}
	for i := l.pos + 1; i < len(l.src); i++ {
		switch l.src[i] {
		case q:
			s := l.src[l.pos+1 : i]
			l.pos = i + 1
			return s, true
		case '\\':
			i++
		case '\n', '\r':
			return "", false
		}
	}
	return "", false
}

// namespaceImport consumes "* as NS".
func (l *jsLexer) namespaceImport(bindings *[]string) bool {
	if !l.punct('*') || !l.keyword("as") {
		return false
	}
	name, ok := l.identifier()
	if ok {
		*bindings = append(*bindings, name)
	}
	return ok
}

// namedImports consumes "{ A, B as C, "d-e" as D, }". A string import name
// must be renamed, since a string is no binding.
func (l *jsLexer) namedImports(bindings *[]string) bool {
	if !l.punct('{') {
		return false
	}
	for !l.punct('}') {
		if c, _ := l.peek(); c == '"' || c == '\'' {
			if _, ok := l.stringLiteral(); !ok || !l.keyword("as") {
				return false
			}
		} else {
			name, ok := l.identifier()
			if !ok {
				return false
			}
			if !l.keyword("as") {
				*bindings = append(*bindings, name)
				if !l.punct(',') {
					return l.punct('}')
				}
				continue
			}
		}
		local, ok := l.identifier()
		if !ok {
			return false
		}
		*bindings = append(*bindings, local)
		if !l.punct(',') {
			return l.punct('}')
		}
	}
	return true
}

// skipSpace skips whitespace, line terminators and comments from i. A line
// comment runs to the next line terminator, a block comment may span lines;
// a newline is crossed only when multiline is set. It reports false for an
// unterminated block comment.
//
// Whitespace is exactly ECMAScript's WhiteSpace (jsWhiteSpaceLen). Its
// LineTerminators U+2028 and U+2029 end a line for JavaScript but not for
// Markdown, which splits lines on "\n" only: between the tokens of a statement
// (multiline) they separate tokens as JavaScript says; otherwise one stops the
// skip there, and skipStatementSpace reads it as the end of the statement. A
// lone "\r" is skipped: the callers normalize CRLF first.
func (t *jsText) skipSpace(i int, multiline bool) (int, bool) {
	src := t.src
	for i < len(src) {
		if n := jsWhiteSpaceLen(src, i); n > 0 {
			i += n
			continue
		}
		switch {
		case src[i] == '\n' && !multiline:
			return i, true
		case src[i] == '\n' || src[i] == '\r':
			i++
		case jsUnicodeLineTerminator(src, i):
			if !multiline {
				return i, true
			}
			i += len("\u2028")
		case strings.HasPrefix(src[i:], "//"):
			i += 2
			for i < len(src) && src[i] != '\n' && !jsUnicodeLineTerminator(src, i) {
				i++
			}
		case strings.HasPrefix(src[i:], "/*"):
			end, ok := t.blockCommentEnd(i)
			if !ok {
				return i, false
			}
			i = end
		default:
			return i, true
		}
	}
	return i, true
}

// jsWhiteSpaceLen returns the byte length of the ECMAScript WhiteSpace code
// point at i — tab, vertical tab, form feed, U+FEFF or any Unicode Space_Separator
// (Zs: the space, U+00A0, U+3000, …) — or 0.
func jsWhiteSpaceLen(src string, i int) int {
	switch c := src[i]; {
	case c == ' ' || c == '\t' || c == '\v' || c == '\f':
		return 1
	case c < utf8.RuneSelf:
		return 0
	}
	r, size := utf8.DecodeRuneInString(src[i:])
	if r == '\ufeff' || unicode.Is(unicode.Zs, r) {
		return size
	}
	return 0
}

// jsUnicodeLineTerminator reports whether U+2028 or U+2029 starts at i.
func jsUnicodeLineTerminator(src string, i int) bool {
	return strings.HasPrefix(src[i:], "\u2028") || strings.HasPrefix(src[i:], "\u2029")
}

// hasJSWord reports whether the identifier word starts at i and ends there.
func hasJSWord(src string, i int, word string) bool {
	return strings.HasPrefix(src[i:], word) && identifierEnd(src, i) == i+len(word)
}

// identifierEnd returns the end of the IdentifierName starting at i, or i.
func identifierEnd(src string, i int) int {
	j := i
	for j < len(src) {
		r, size := utf8.DecodeRuneInString(src[j:])
		if j == i && !isIdentifierStart(r) || j > i && !isIdentifierPart(r) {
			break
		}
		j += size
	}
	return j
}

func isIdentifierStart(r rune) bool {
	return r == '$' || r == '_' || unicode.IsLetter(r) || unicode.Is(unicode.Nl, r)
}

func isIdentifierPart(r rune) bool {
	return isIdentifierStart(r) || unicode.IsDigit(r) || unicode.In(r, unicode.Mn, unicode.Mc, unicode.Pc) ||
		r == '\u200c' || r == '\u200d'
}
