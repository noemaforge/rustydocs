package parser

import (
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
// (maskImports, LeadLines) and review's import lines (PageLead) all read its
// answer, so the lines a page's imports occupy and the names they bind cannot
// disagree: a line is either a declaration everywhere or nowhere.
//
// A declaration starts at the beginning of a line, after optional spaces or
// tabs, with the keyword "import" followed by whitespace, and must parse as an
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
// example, not an import) or when its statement overlaps Markdown inline code
// or an MDX {/* comment */}. Indentation before the keyword is tolerated as it
// always was, although MDX itself starts ESM only at column one.
func importDeclarations(src string) []importDeclaration {
	fences := fencedSpans(src)
	frontmatterEnd := frontmatterByteEnd(src)
	inlineCode := markdownInlineCodeSpans(src, fences, frontmatterEnd)
	comments := mdxCommentSpans(src, fences, inlineCode, frontmatterEnd)
	var out []importDeclaration
	line := 1
	for pos := 0; pos < len(src); {
		next := lineEndAfter(src, pos)
		start := pos
		for start < len(src) && (src[start] == ' ' || src[start] == '\t') {
			start++
		}
		if decls, ok := importLine(src, start); ok && !inSpans(fences, start) && !chainHidden(decls, inlineCode, comments) {
			for i := range decls {
				d := &decls[i]
				d.startLine = line + strings.Count(src[pos:d.start], "\n")
				d.endLine = d.startLine + strings.Count(src[d.start:d.end], "\n")
			}
			out = append(out, decls...)
			next = lineEndAfter(src, decls[len(decls)-1].end)
		}
		line += strings.Count(src[pos:next], "\n")
		pos = next
	}
	return out
}

// lineEndAfter returns the offset of the line following the one at i.
func lineEndAfter(src string, i int) int {
	if nl := strings.IndexByte(src[i:], '\n'); nl >= 0 {
		return i + nl + 1
	}
	return len(src)
}

// chainHidden reports whether any statement of a chain lies in inline code or
// an MDX comment, in which case none of it is a declaration.
func chainHidden(decls []importDeclaration, inlineCode, comments [][2]int) bool {
	for _, d := range decls {
		if overlapsSpans(inlineCode, d.start, d.coreEnd) || overlapsSpans(comments, d.start, d.coreEnd) {
			return true
		}
	}
	return false
}

// importLine recognizes the declarations starting at i under the trailing-text
// rule importDeclarations documents.
func importLine(src string, i int) ([]importDeclaration, bool) {
	var decls []importDeclaration
	for {
		d, ok := parseImportStatement(src, i)
		if !ok {
			return nil, false
		}
		p, ok := skipJSSpace(src, d.coreEnd, false)
		if !ok {
			return nil, false
		}
		terminated := p < len(src) && src[p] == ';'
		if terminated {
			if p, ok = skipJSSpace(src, p+1, false); !ok {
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
func parseImportStatement(src string, i int) (importDeclaration, bool) {
	d := importDeclaration{start: i}
	if !hasJSWord(src, i, "import") {
		return d, false
	}
	l := jsLexer{src: src, pos: i + len("import")}
	if l.pos >= len(src) || !isJSSpace(src[l.pos]) {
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
	src string
	pos int
}

// peek returns the next significant byte without consuming it; false at the
// end of input or in an unterminated block comment.
func (l *jsLexer) peek() (byte, bool) {
	p, ok := skipJSSpace(l.src, l.pos, true)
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
	p, ok := skipJSSpace(l.src, l.pos, false)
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

// skipJSSpace skips whitespace and comments from i. A line comment runs to the
// line end, a block comment may span lines; other newlines are crossed only
// when multiline is set. It reports false for an unterminated block comment.
func skipJSSpace(src string, i int, multiline bool) (int, bool) {
	for i < len(src) {
		switch c := src[i]; {
		case c == '\n' && !multiline:
			return i, true
		case isJSSpace(c):
			i++
		case strings.HasPrefix(src[i:], "//"):
			nl := strings.IndexByte(src[i:], '\n')
			if nl < 0 {
				return len(src), true
			}
			i += nl
		case strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return i, false
			}
			i += 2 + end + 2
		default:
			return i, true
		}
	}
	return i, true
}

func isJSSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\v' || c == '\f'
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
