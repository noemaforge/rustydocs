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
// proper ends: after the module specifier or its import attributes.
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
// A declaration starts at the beginning of a line, after optional spaces or
// tabs, with the keyword "import" followed by whitespace (ECMAScript's
// WhiteSpace or a newline, see skipSpace), and must parse as an
// ECMAScript import declaration: a side-effect import (import "x"), or an
// import clause — a default binding, a namespace import (* as NS), named
// imports ({ A, B as C, "d-e" as D }), or a default binding followed by one of
// the latter two — then "from" and a quoted module specifier, optionally
// followed by import attributes (with { type: "json" }) starting on the
// specifier's line. Whitespace, newlines and JavaScript comments may appear
// between tokens, so a statement may span lines.
//
// The text after the statement on its last line is held to what MDX itself
// accepts there (micromark-extension-mdxjs-esm): a line that starts with
// "import " opens an ESM block that acorn parses, and the page fails to compile
// unless every statement in it is an import or export declaration. Allowed, in
// this order: spaces, tabs and /* block */ comments (which may continue onto
// later lines; the declaration then ends on the comment's closing line), at
// most one ";" terminating the statement, more blanks and block comments, then
// either the line end, a // line comment running to the line end, or — after
// the ";" only, since without one two statements on a line are a syntax error
// — another import declaration held to the same rule, or an export
// declaration. Every declaration of such a chain is recognized, or none is. An
// export is not parsed: the rest of its line is masked with the import, and
// any later line it continues onto stays text, as a standalone export always
// does. Everything else — prose, JSX, a second ";" (an empty statement, which
// MDX rejects) — leaves the line unrecognized: it stays visible section text
// and binds nothing, rather than a line MDX would not compile, or a plain
// Markdown page's prose, swallowing rendered content or binding names.
//
// A declaration is also not recognized when it starts inside fenced code (an
// example, not an import) or inside Markdown inline code or an MDX
// {/* comment */} that opened before it. Text inside a recognized declaration,
// its comments included, is code rather than Markdown, so a backtick or "{/*"
// there opens nothing that could hide a later declaration (proseScanner).
// Indentation before the keyword is tolerated as it always was, although MDX
// itself starts ESM only at column one.
//
// The scan starts after the frontmatter, by the rule section parsing uses
// (frontmatterLines), so an indented YAML block scalar that reads like an
// import binds nothing; and a byte order mark at offset 0 is not part of the
// first line, so a page saved with one keeps its first-line import.
//
// The cost is linear in the page: the spans are read once, in step with the
// lines, and block-comment ends are indexed once (jsText).
func importDeclarations(src string) []importDeclaration {
	fences := fencedSpans(src)
	body := frontmatterByteEnd(src)
	text := &jsText{src: src}
	prose := newProseScanner(src, fences, body)
	var out []importDeclaration
	line := 1 + strings.Count(src[:body], "\n")
	for pos := body; pos < len(src); {
		next := lineEndAfter(src, pos)
		start := pos
		if start == 0 {
			start = len(byteOrderMark(src))
		}
		for start < len(src) && (src[start] == ' ' || src[start] == '\t') {
			start++
		}
		if hasJSWord(src, start, "import") && !inSpans(fences, start) && !prose.hidden(start) {
			if decls, ok := importLine(text, start); ok {
				for i := range decls {
					d := &decls[i]
					d.startLine = line + strings.Count(src[pos:d.start], "\n")
					d.endLine = d.startLine + strings.Count(src[d.start:d.end], "\n")
				}
				out = append(out, decls...)
				last := decls[len(decls)-1].end
				prose.skip(start, last)
				next = lineEndAfter(src, last)
			}
		}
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
		p, ok := t.skipSpace(d.coreEnd, false)
		if !ok {
			return nil, false
		}
		terminated := p < len(src) && src[p] == ';'
		if terminated {
			if p, ok = t.skipSpace(p+1, false); !ok {
				return nil, false
			}
		}
		if p == len(src) || src[p] == '\n' {
			d.end = p
			return append(decls, d), true
		}
		if terminated && hasJSWord(src, p, "export") {
			// An export declaration is ESM too and renders nothing; it is not
			// parsed, so the rest of the line is taken as its text.
			d.end = p + strings.IndexByte(src[p:]+"\n", '\n')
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

// parseImportStatement parses one import declaration starting at the keyword
// at i, up to its specifier or import attributes; d.end is left for the caller.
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
	if !l.importAttributes() {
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

// importAttributes consumes import attributes, with { type: "json" }, when
// their keyword is on the specifier's line. It reports false only for a
// malformed attribute list. The older assert form is not accepted: MDX's
// parser, acorn, does not accept it either.
func (l *jsLexer) importAttributes() bool {
	p, ok := l.text.skipSpace(l.pos, false)
	if !ok || !hasJSWord(l.src, p, "with") {
		return true
	}
	l.pos = p
	l.identifier()
	if !l.punct('{') {
		return false
	}
	for !l.punct('}') {
		if c, _ := l.peek(); c == '"' || c == '\'' {
			if _, ok := l.stringLiteral(); !ok {
				return false
			}
		} else if _, ok := l.identifier(); !ok {
			return false
		}
		if !l.punct(':') {
			return false
		}
		if _, ok := l.stringLiteral(); !ok {
			return false
		}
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
// Markdown, which splits lines on "\n" only, so they are read conservatively:
// between the tokens of a statement (multiline) they separate tokens as
// JavaScript says; after the statement, where the declaration must end with
// its Markdown line, one stops the skip there, so the text after it cannot be
// masked as part of the declaration and the line is left unrecognized. A lone
// "\r" is skipped as before: the callers normalize CRLF first.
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
