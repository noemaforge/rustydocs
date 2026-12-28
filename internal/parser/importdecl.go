package parser

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// importDeclaration is one MDX import declaration: its byte span, without the
// line terminator, its one-based, inclusive line span, the local names it
// binds (none for a side-effect import) and its module specifier, the value
// between the quotes with any escapes decoded.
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
	specifierAt         int // offset of the specifier, after its quote
	// tentative: read inside a JSX tag or expression MDX reads on past a
	// blank line, whose close the lexer is unsure of (tentativeImports).
	tentative bool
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
// A JSX tag or expression is read as JSX is (mdxExpressionEnd): in an
// element's text and tags, "//", "/*", quotes and backticks are text. Its
// lines are code, where no heading, fence or import starts, only when the
// reading is certain: it closes before the next blank line, or it is an MDX
// comment, which may hold blank lines. One that closes before the blank line
// on a token the lexer is unsure of ("}" then "/") is still read past, and
// the line after it starts fresh, but its lines are Markdown where no fence
// opens (mdxReading.noFence). MDX reads one on past a blank line, but one
// misread so would hide the Markdown after it, so its lines are read as
// Markdown (a heading there starts a section) and only the line after it
// starts fresh, even when the lexer is unsure of where it closes. No ESM
// block starts and no fence opens inside one (mdxReading.noFence). Where its
// close is read for sure, an import line there is text; where not, each
// import declaration there binds on its own, tentatively (tentativeImports),
// and changes nothing else on the page. It binds only what v0.9.0 bound from
// its line (legacyImports): MDX binds nothing there, so neither may an
// import v0.9.0 skipped, as in a fence opened inside the construct.
//
// The scan starts after the frontmatter, by the rule section parsing uses
// (frontmatterLines), and a byte order mark at offset 0 is not part of the
// first line. Fences are read as MDX reads them (fenceRules): a fence line
// may be indented any amount, and none opens on a line MDX reads as code.
//
// The cost is linear in the page: each line is read once, a construct that
// spans lines is read once and skipped, a tag or expression read on past a
// blank line is not read again from inside it (readMDXBlocks' broken and
// frontier), container nesting is read to at most maxFlowDepth levels,
// block-comment ends are indexed once (jsText), and a block's names are
// counted as they are read (esmNames).
func importDeclarations(src string) []importDeclaration {
	return readMDX(src).decls
}

// mdxReading is what readMDX reads of a page.
type mdxReading struct {
	decls []importDeclaration
	// code holds the one-based, inclusive line ranges, ascending and
	// disjoint, that MDX reads as JavaScript or JSX rather than Markdown:
	// each ESM block it accepts, and each line of JSX tags and expressions
	// that runs over several lines and closes for sure before the next
	// blank line, or is an MDX comment.
	code [][2]int
	// noFence holds the line ranges, ascending and disjoint, of each JSX tag
	// or expression MDX reads on past a blank line to where it closes, and
	// of each running over several lines that closes before the next blank
	// line on a reading the lexer is unsure of: its lines are read as
	// Markdown, so a heading there still starts a section, but no fence
	// opens or closes on a range's later lines.
	noFence [][2]int
}

// isCode reports whether the one-based line is one MDX reads as code: a line
// of an ESM block, or of JSX or an expression spanning lines.
func (r mdxReading) isCode(line int) bool {
	i := sort.Search(len(r.code), func(i int) bool { return r.code[i][1] >= line })
	return i < len(r.code) && r.code[i][0] <= line
}

// fenceRules returns the rules section parsing reads fences by: under an
// import map, none opens inside an MDX comment, on a line MDX reads as code
// or inside a tag or expression read on past a blank line.
func (r mdxReading) fenceRules(importMap bool) fenceRules {
	return fenceRules{mdxComments: importMap, code: r.code, noFence: r.noFence}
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
		// broken: a JSX tag or expression starting before it is read as
		// text, as it lies in one read already, so no byte is read twice.
		// frontier: where the last tag or expression read on past a blank
		// line stopped; none starting before it is read so again.
		broken, frontier int
		// fresh: the offset of the line after a tag or expression that MDX
		// reads on past a blank line, which starts fresh as the line after
		// any flow line does. The lines before it, back to the tag's or
		// expression's first, are its text: no ESM block starts and no
		// fence opens there. When its reading was certain, sealed, an
		// import line there is text too; when not, it is tentative
		// (tentativeImports) and binds what v0.9.0 bound there (legacy).
		fresh      = -1
		sealed     bool
		legacy     []legacyImport
		legacyRead bool
		blanks     = blankLines{src: src}
	)
	line := 1 + strings.Count(src[:body], "\n")
	for pos := body; pos < len(src); {
		next := lineEndAfter(src, pos)
		start := pos
		if start == 0 {
			start = len(byteOrderMark(src))
		}
		eol := lineEnd(src, pos)
		if pos == fresh {
			state = flowStart
		}
		inside := pos < fresh
		// A line of an ESM block is JavaScript, never a fence; every other
		// line MDX reads as Markdown goes to the fence tracker, except in a
		// tag or expression read on past a blank line: the fence openers in
		// its text open nothing.
		resume := next
		if block == nil && !inside {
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
					if hasDefault && block.exportsDefault() {
						rejected = true
					} else {
						hasDefault = hasDefault || block.exportsDefault()
						block.accept(&out, imported)
					}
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
		case inside && !sealed && strings.HasPrefix(src[start:], "import "):
			var decls []importDeclaration
			decls, next = tentativeImports(text, pos, start, eol, line, fresh)
			if !legacyRead {
				legacy, legacyRead = legacyImports(src), true
			}
			out.decls = append(out.decls, legacyBound(src, decls, legacy)...)
			state = flowStart
		case !inside && !state.inParagraph() && (strings.HasPrefix(src[start:], "import ") || strings.HasPrefix(src[start:], "export ")):
			block = &esmBlock{startLine: line}
			next = block.read(text, pos, start, eol, line)
		default:
			i := skipMarkdownSpace(src, start, eol)
			if c := src[i]; (c == '<' || c == '{') && i >= broken {
				// JSX and expressions may span lines; what they hold is
				// never a declaration. Their lines are skipped, as code,
				// only when all of them close for sure before the next
				// blank line, or are MDX comments. Read leniently, one
				// closing there on a token the lexer is unsure of is
				// skipped too, and the line after it starts fresh, but its
				// lines stay Markdown where no fence opens (noFence). MDX
				// reads one on past a blank line, but a tag or expression
				// misread so would hide the Markdown after it: its lines
				// are read as Markdown, and only the line after its end
				// starts fresh, as after any flow line, so an import there
				// is still read, however sure the reading of its start.
				lim := blanks.after(eol)
				rd := jsxReader{lenient: true}
				done, end, flow := rd.flowEnd(src, i, lim, text)
				certain := flow && !rd.uncertain
				if !flow && end >= lim && lim < len(src) && i >= frontier {
					// Read on to where it closes, if it does: when that
					// reading is uncertain (mdxFlowRead), the line after
					// it still starts fresh, failing open.
					if r := mdxFlowRead(src, i, text); r.closed {
						frontier, broken, fresh, sealed = r.done, r.done, lineEndAfter(src, r.done-1), r.certain
						out.noFence = append(out.noFence, [2]int{line, line + strings.Count(src[pos:r.done], "\n")})
					} else {
						frontier = max(r.end, lim)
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
				if !flow {
					broken = max(broken, end)
				}
				if done > eol {
					next = lineEndAfter(src, done-1)
					if r := [2]int{line, line + strings.Count(src[pos:done], "\n")}; certain {
						out.code = append(out.code, r)
					} else if flow {
						out.noFence = append(out.noFence, r)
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
	out.decls = dropShadowed(out.decls, imported)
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
	names           esmNames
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
// exports. It counts only what was read since it was last asked (esmNames),
// so a block MDX reads on past many blank lines is judged in time linear in
// its length.
func (b *esmBlock) namesVerdict(imported map[string]bool, eof bool) blockVerdict {
	n := &b.names
	n.update(b, imported)
	switch {
	case n.duplicate:
		return blockRejected
	case n.undeclared > 0 && !b.lex.namesUnknown:
		if eof {
			return blockRejected
		}
		return blockUndeclaredExport
	}
	return blockAccepted
}

// esmNames is what namesVerdict has counted of a block's names: the names
// declared, lexically or as vars, and exported; whether one was declared or
// exported twice, as acorn rejects; and the locals an export clause names
// that nothing declares yet. imported, the names the page's earlier blocks
// import, does not change while a block is read.
type esmNames struct {
	// How many of the lexer's names and exportNames and of the block's
	// declarations are counted; exported holds the export clause locals
	// counted.
	names, exportNames, decls int
	exported                  []string
	lexical, vars, exports    map[string]bool
	duplicate                 bool
	// pending counts, per name, the exported locals not declared; undeclared
	// is their total.
	pending    map[string]int
	undeclared int
}

// update counts what the block read since the last update.
func (n *esmNames) update(b *esmBlock, imported map[string]bool) {
	if n.lexical == nil {
		n.lexical, n.vars, n.exports, n.pending = map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]int{}
	}
	for _, x := range b.lex.names[n.names:] {
		n.declare(x.name, x.lexical, imported)
		if x.exported {
			n.export(x.name)
		}
	}
	n.names = len(b.lex.names)
	for _, d := range b.decls[n.decls:] {
		for _, name := range d.bindings {
			n.declare(name, true, imported)
		}
	}
	n.decls = len(b.decls)
	for _, name := range b.lex.exportNames[n.exportNames:] {
		n.export(name)
	}
	n.exportNames = len(b.lex.exportNames)
	// "export { a } from 'm'" re-exports a: the lexer drops the clause's
	// locals once it reads "from", perhaps after they were counted.
	low := min(len(n.exported), b.lex.exportedLow)
	for _, name := range n.exported[low:] {
		if n.pending[name] > 0 {
			n.pending[name]--
			n.undeclared--
		}
	}
	n.exported = n.exported[:low]
	for _, name := range b.lex.exported[low:] {
		n.exported = append(n.exported, name)
		if !n.lexical[name] && !n.vars[name] && !imported[name] {
			n.pending[name]++
			n.undeclared++
		}
	}
	b.lex.exportedLow = len(b.lex.exported)
}

// declare counts a declared name. A name declared lexically may not be
// declared again, in the block or as an earlier block's import; a var may be
// redeclared as a var.
func (n *esmNames) declare(name string, lexical bool, imported map[string]bool) {
	if n.lexical[name] || lexical && (n.vars[name] || imported[name]) {
		n.duplicate = true
	}
	if lexical {
		n.lexical[name] = true
	} else {
		n.vars[name] = true
	}
	n.undeclared -= n.pending[name]
	delete(n.pending, name)
}

// export counts an exported name, which may not be exported twice.
func (n *esmNames) export(name string) {
	if n.exports[name] {
		n.duplicate = true
	}
	n.exports[name] = true
}

// retry reports whether the rejected block should be read again ending at
// its first blank line: the lexer's evidence against it came after it was
// read on, and its names alone do not reject it.
func (b *esmBlock) retry(imported map[string]bool) bool {
	return b.suspect && b.namesVerdict(imported, false) != blockRejected
}

// tentativeImports reads the import declarations on the line at pos, on line
// number line, its text running from start to eol, inside a JSX tag or
// expression MDX reads on past a blank line, whose last line ends before
// limit, and whose close the lexer found on a reading it is unsure of
// (mdxFlowRead). If MDX reads that tag or expression as the scan does, the
// line is its text and holds no ESM; if not, it may start an ESM block. So
// the declarations are read as v0.9.0 read them: each on its own, binding
// what it declares if it parses. A tentative declaration ends with its own
// statement and never runs past the tag's or expression's last line; it
// forms no block with the lines after it, so blank lines after it change
// nothing; it rejects nothing else on the page, and another block's import
// of one of its names shadows it (dropShadowed). The caller keeps only the
// names v0.9.0 bound from the line (legacyBound), whatever line precedes it.
// It returns the declarations and the offset of the line after them.
func tentativeImports(t *jsText, pos, start, eol, line, limit int) ([]importDeclaration, int) {
	var b esmBlock
	next := b.read(t, pos, start, eol, line)
	var decls []importDeclaration
	last := eol
	for _, d := range b.decls {
		if d.end < limit {
			d.tentative = true
			decls = append(decls, d)
			last = max(last, d.end)
		}
	}
	if next > limit {
		next = lineEndAfter(t.src, last)
	}
	return decls, next
}

// dropShadowed drops each tentative declaration binding a name imported,
// the names the page's other blocks import: MDX reads only theirs, and the
// first import of a name is the one the import map keeps.
func dropShadowed(decls []importDeclaration, imported map[string]bool) []importDeclaration {
	kept := decls[:0]
	for _, d := range decls {
		if !d.tentative || !slices.ContainsFunc(d.bindings, func(name string) bool { return imported[name] }) {
			kept = append(kept, d)
		}
	}
	return kept
}

// exportsDefault reports whether the block has a default export.
func (b *esmBlock) exportsDefault() bool {
	return slices.Contains(b.lex.exportNames, "default")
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
	// spaceFrom and spaceTo: the whitespace after the comment end last
	// asked about (spaceAfter).
	spaceFrom, spaceTo int
}

// spaceAfter returns the end of the whitespace, line endings included, from
// the comment end p. Readers starting inside one comment all ask about its
// end, which is read once.
func (t *jsText) spaceAfter(p int) int {
	if p != t.spaceFrom || t.spaceTo == 0 {
		t.spaceFrom, t.spaceTo = p, skipJSXSpace(t.src, p, len(t.src))
	}
	return t.spaceTo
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
		switch c {
		case '{':
			ok = l.namedImports(&d.bindings)
		case '*':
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
	if _, ok = l.peek(); ok {
		d.specifierAt = l.pos + 1
	}
	if d.specifier, ok = l.stringLiteral(); !ok || d.specifier == "" {
		return d, false
	}
	d.specifier = unescapeJS(d.specifier)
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

// unescapeJS returns the value of a string literal's contents. Contents with an
// escape JavaScript does not allow are returned as written.
func unescapeJS(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var units []uint16
	for i := 0; i < len(s); {
		if s[i] != '\\' {
			r, size := utf8.DecodeRuneInString(s[i:])
			units = utf16.AppendRune(units, r)
			i += size
			continue
		}
		i++
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		digits := ""
		switch r {
		case '\n': // a continued line
			continue
		case 'x':
			digits = s[i:min(i+2, len(s))]
			i += 2
		case 'u':
			if rest, ok := strings.CutPrefix(s[i:], "{"); ok {
				digits, _, _ = strings.Cut(rest, "}")
				i += len(digits) + 2
			} else {
				digits = s[i:min(i+4, len(s))]
				i += 4
			}
		case 'b', 'f', 'n', 'r', 't', 'v':
			r = map[rune]rune{'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', 'v': '\v'}[r]
		case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			// A module allows no octal escape: "\0" stands alone.
			if r != '0' || i < len(s) && s[i] >= '0' && s[i] <= '9' {
				return s
			}
			r = 0
		}
		if r == 'x' || r == 'u' {
			value, err := strconv.ParseUint(digits, 16, 32)
			if err != nil || value > unicode.MaxRune || i > len(s) {
				return s
			}
			if value <= 0xFFFF {
				units = append(units, uint16(value)) // may be half of a pair
				continue
			}
			r = rune(value)
		}
		units = utf16.AppendRune(units, r)
	}
	return string(utf16.Decode(units))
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
