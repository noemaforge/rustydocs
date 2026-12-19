package parser

import (
	"slices"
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
// Each of those reads a page once (readMDX).
//
// It follows how MDX (micromark-extension-mdxjs-esm with acorn, as in
// @mdx-js/mdx 3.1.1) reads ESM, approximately. An ESM block
// starts with a line that begins at column one with "import " or "export "
// where the line before leaves nothing to continue (flowState): not inside a
// paragraph, block quote or list item, fenced code, a JSX tag or expression
// spanning lines, or an MDX comment. It runs to the next blank line, or past
// it while its JavaScript is left unclosed (esmLexer) or exports a name
// nothing declared yet. Every statement in the block must be an import or export
// declaration; a declaration must parse as an ECMAScript import (a
// side-effect import, or a default, namespace or named import clause, then
// "from" and a quoted specifier; whitespace, newlines and comments may sit
// between tokens; import attributes are rejected, as acorn at ecmaVersion
// 2024 rejects them), and an import may follow other statements on its line.
//
// The block is read by a token-level JavaScript lexer, not a parser, so the
// page is rejected only on evidence the lexer reads for sure. When it finds
// what acorn would reject — prose, a fence or JSX after a declaration, a
// statement that is neither import nor export, an empty statement, a
// duplicate binding, an exported name nothing declares — MDX would not
// compile the page, so the page binds nothing at all and none of its lines
// is read as code: a declaration above the line that breaks the block is not
// trusted either. What depends on reading a token it cannot classify for sure
// (esmLexer.uncertain) never rejects, and a block still open at the end of
// the page binds what it declares: a page MDX compiles must never lose its
// imports, which would hide broken includes (#68) and make its sections look
// staler. A block read on past a blank line that then fails is read again
// ending at that line (readMDXBlocks), so a misread line never hides the
// Markdown after it. Where the lexer misses an error, or fails open, the page
// binds what it declares, as v0.9.0 did. Errors outside ESM (a malformed JSX
// tag or expression) are not detected and do not change what is bound.
//
// The scan starts after the frontmatter, by the rule section parsing uses
// (frontmatterLines), and a byte order mark at offset 0 is not part of the
// first line. Fences are read as MDX reads them (fenceRules): a fence line
// may be indented any amount, and none opens on a line MDX reads as code.
//
// The cost is linear in the page: each line is read once, a construct that
// spans lines is read once and skipped, container nesting is read to at most
// maxFlowDepth levels, and block-comment ends are indexed once (jsText).
func importDeclarations(src string) []importDeclaration {
	return readMDX(src).decls
}

// mdxReading is what readMDX reads of a page.
type mdxReading struct {
	decls []importDeclaration
	// code holds the one-based, inclusive line ranges, ascending and
	// disjoint, that MDX reads as JavaScript or JSX rather than Markdown:
	// each ESM block it accepts, and each line of JSX tags and expressions
	// (an MDX comment included) that runs over several lines.
	code [][2]int
}

// isCode reports whether the one-based line is one MDX reads as code: a line
// of an ESM block, or of JSX or an expression spanning lines.
func (r mdxReading) isCode(line int) bool {
	i := sort.Search(len(r.code), func(i int) bool { return r.code[i][1] >= line })
	return i < len(r.code) && r.code[i][0] <= line
}

// fenceRules returns the rules section parsing reads fences by: under an
// import map, none opens inside an MDX comment or on a line MDX reads as
// code.
func (r mdxReading) fenceRules(importMap bool) fenceRules {
	return fenceRules{mdxComments: importMap, code: r.code}
}

// readMDX reads src's import declarations and code lines; see
// importDeclarations.
func readMDX(src string) mdxReading {
	r, retry := readMDXBlocks(src, true)
	if retry {
		// A block read on past a blank line was rejected or never closed:
		// perhaps the lexer misread it. Read the page again with every
		// block ending at its first blank line, so the Markdown after it
		// is read as Markdown.
		r, _ = readMDXBlocks(src, false)
	}
	return r
}

// readMDXBlocks is readMDX, reading a block on past a blank line while its
// JavaScript is open only when readOn is set. It reports retry when a block
// it read on never closed, or the lexer then found in it what acorn rejects:
// either may come of misreading the line before the blank one.
func readMDXBlocks(src string, readOn bool) (_ mdxReading, retry bool) {
	fences := newFenceTracker(fenceRules{mdxComments: true, anyIndent: true})
	body := frontmatterByteEnd(src)
	text := &jsText{src: src}
	var (
		out        mdxReading
		state      = flowStart
		block      *esmBlock
		rejected   bool                // an ESM block MDX's parser rejects
		imported   = map[string]bool{} // the names accepted blocks import
		hasDefault bool                // an accepted block exports a default
		exprBroken bool                // an expression MDX cannot read was met
	)
	line := 1 + strings.Count(src[:body], "\n")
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
		if block == nil {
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
			if block != nil && readOn && block.lex.open() && !block.lex.uncertain {
				// MDX reads on while the JavaScript is unclosed.
				block.readOn = true
			} else if block != nil {
				switch block.verdict(imported, false) {
				case blockUndeclaredExport:
					if readOn {
						block.readOn = true
						break
					}
					fallthrough
				case blockAccepted:
					// One default export per page: MDX takes it for the
					// page's layout.
					rejected = rejected || hasDefault && block.exportsDefault()
					hasDefault = hasDefault || block.exportsDefault()
					block.accept(&out, imported)
					block = nil
				case blockRejected:
					rejected = true
					retry = retry || block.retry(imported)
					block = nil
				}
			}
			if block == nil {
				state = flowStart
			}
		case block != nil:
			next = block.read(text, pos, start, eol, line)
		case !state.inParagraph() && (strings.HasPrefix(src[start:], "import ") || strings.HasPrefix(src[start:], "export ")):
			block = &esmBlock{startLine: line}
			next = block.read(text, pos, start, eol, line)
		default:
			i := skipMarkdownSpace(src, start, eol)
			if c := src[i]; c == '<' || c == '{' && !exprBroken {
				// JSX and expressions may span lines; what they hold is
				// never a declaration. Either way the reading resumes after
				// them, so no byte is read twice. An expression that never
				// closes, or one a paragraph's blank line cuts off, fails
				// MDX's compile; it is read as text here, binding what the
				// page declares, since a misread quote can cause either.
				// Later expressions are text too, so none is read to the
				// end of the page again.
				end, flow := mdxFlowEnd(src, i, len(src))
				if c == '{' && !flow {
					if exprEnd, closed := mdxExpressionEnd(src, i, len(src)); !closed || hasBlankLine(src[i:exprEnd]) {
						end, exprBroken = eol, true
					}
				}
				switch {
				case flow:
					state = flowStart
				case state != flowContainerParagraph:
					// Text: a paragraph, or a lazy line of one in a
					// block quote or list item.
					state = flowParagraph
				}
				if end > eol {
					next = lineEndAfter(src, min(end, len(src)-1))
					if flow {
						out.code = append(out.code, [2]int{line, line + strings.Count(src[pos:end], "\n")})
					}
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
	if block != nil {
		// A block still open at the end of the page fails MDX's compile,
		// but the lexer may have misread it: it binds what it declares.
		if block.verdict(imported, true) == blockAccepted && !(hasDefault && block.exportsDefault()) {
			block.accept(&out, imported)
		} else {
			rejected = true
		}
		retry = retry || rejected && block.retry(imported) || block.readOn && block.lex.open()
	}
	if rejected {
		// MDX does not compile the page: nothing is bound, and every line
		// is read as Markdown.
		return mdxReading{}, retry
	}
	return out, retry
}

// esmBlock is an ESM block being read: its declarations are kept only if MDX
// accepts the whole block.
type esmBlock struct {
	lex                 esmLexer
	decls               []importDeclaration
	startLine, lastLine int
	// readOn: the block was read on past a blank line; suspect, that the
	// lexer then found what acorn rejects, which may be Markdown the block
	// was read on into by mistake.
	readOn, suspect bool
}

// read reads the block's line at pos, on line number line, its text running
// from start to eol, and returns the offset of the line after it — after the
// last line of a declaration that spans lines.
func (b *esmBlock) read(t *jsText, pos, start, eol, line int) int {
	src := t.src
	if b.readOn && !b.lex.invalid {
		defer func() { b.suspect = b.lex.invalid }()
	}
	b.lex.lineStart = true
	for p := start; ; {
		b.lex.semicolon = -1
		at, isImport := b.lex.scan(src, p, eol)
		if b.lex.semicolon >= 0 && len(b.decls) > 0 {
			// "import A from 'a' // note" then ";" on a later line: the
			// ";" ends the declaration, which runs to it.
			if d := &b.decls[len(b.decls)-1]; b.lex.semicolon >= d.end {
				d.end = b.lex.semicolon + 1
				d.endLine = line + strings.Count(src[pos:d.end], "\n")
			}
		}
		if !isImport {
			break
		}
		decls, ok := importLine(t, at)
		if !ok {
			// acorn rejects it: an import call or import.meta as a
			// statement, attributes, or text after the declaration.
			b.lex.reject()
			b.lex.stmt, b.lex.export = stmtIn, exportExpression
			p = at + len("import")
			continue
		}
		for i := range decls {
			d := &decls[i]
			d.startLine = line + strings.Count(src[pos:d.start], "\n")
			d.endLine = d.startLine + strings.Count(src[d.start:d.end], "\n")
		}
		b.decls = append(b.decls, decls...)
		last := decls[len(decls)-1]
		b.lex.endDeclaration()
		b.lex.importEnd = true
		// What follows the declaration on its line — a ";", comments, an
		// export — is read as code; a comment may carry it to a later line.
		p, eol = last.coreEnd, max(eol, lineEnd(src, last.end))
	}
	b.lastLine = line + strings.Count(src[pos:eol], "\n")
	return lineEndAfter(src, eol)
}

// blockVerdict is what acorn makes of an ESM block that ends at a blank line
// or at the end of the page.
type blockVerdict uint8

const (
	blockAccepted blockVerdict = iota
	blockRejected
	// blockUndeclaredExport: acorn fails at the end of the input, on a local
	// an export clause names and nothing declares, so MDX reads on past the
	// blank line, whose later lines may declare it.
	blockUndeclaredExport
)

// verdict judges the block: MDX accepts it if nothing in it is rejected, it
// does not end open, where acorn fails at the end of the input, it declares
// and exports no name twice and every local an export clause names is
// declared. imported
// holds the names the page's earlier blocks imported, which MDX declares to
// acorn as vars.
func (b *esmBlock) verdict(imported map[string]bool, eof bool) blockVerdict {
	if b.lex.invalid {
		return blockRejected
	}
	if b.lex.uncertain {
		return blockAccepted // the names read may be wrong
	}
	return b.namesVerdict(imported, eof)
}

// namesVerdict is verdict's judgement of the names the block declares and
// exports.
func (b *esmBlock) namesVerdict(imported map[string]bool, eof bool) blockVerdict {
	names := append([]esmBinding(nil), b.lex.names...)
	for _, d := range b.decls {
		for _, name := range d.bindings {
			names = append(names, esmBinding{name: name, lexical: true})
		}
	}
	// A name declared lexically may not be declared again, in the block or
	// as an earlier block's import; a var may be redeclared as a var.
	lexical, vars := map[string]bool{}, map[string]bool{}
	for _, n := range names {
		if lexical[n.name] || n.lexical && (vars[n.name] || imported[n.name]) {
			return blockRejected
		}
		if n.lexical {
			lexical[n.name] = true
		} else {
			vars[n.name] = true
		}
	}
	// No name may be exported twice.
	exports := map[string]bool{}
	for _, name := range b.lex.exportNames {
		if exports[name] {
			return blockRejected
		}
		exports[name] = true
	}
	for _, n := range b.lex.names {
		if !n.exported {
			continue
		}
		if exports[n.name] {
			return blockRejected
		}
		exports[n.name] = true
	}
	for _, name := range b.lex.exported {
		if !b.lex.namesUnknown && !lexical[name] && !vars[name] && !imported[name] {
			if eof {
				return blockRejected
			}
			return blockUndeclaredExport
		}
	}
	return blockAccepted
}

// retry reports whether the rejected block should be read again ending at
// its first blank line: the lexer's evidence against it came after it was
// read on, and its names alone do not reject it.
func (b *esmBlock) retry(imported map[string]bool) bool {
	return b.suspect && b.namesVerdict(imported, false) != blockRejected
}

// exportsDefault reports whether the block has a default export.
func (b *esmBlock) exportsDefault() bool {
	return slices.Contains(b.lex.exportNames, "default")
}

// hasBlankLine reports whether s holds a line of only spaces and tabs
// between two line ends.
func hasBlankLine(s string) bool {
	for {
		nl := strings.IndexByte(s, '\n')
		if nl < 0 {
			return false
		}
		s = s[nl+1:]
		next := strings.IndexByte(s, '\n')
		if next >= 0 && strings.Trim(s[:next], " \t\r") == "" {
			return true
		}
	}
}

// accept adds the accepted block's declarations, names and lines to out and
// imported.
func (b *esmBlock) accept(out *mdxReading, imported map[string]bool) {
	for _, d := range b.decls {
		for _, name := range d.bindings {
			imported[name] = true
		}
	}
	out.decls = append(out.decls, b.decls...)
	out.code = append(out.code, [2]int{b.startLine, b.lastLine})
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
