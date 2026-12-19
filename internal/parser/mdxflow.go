package parser

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// This file reads the few MDX block constructs that decide whether a line can
// start an ESM block: MDX (micromark-extension-mdxjs-esm) starts one only at
// column one, never inside a paragraph (ESM cannot interrupt one, so a line
// continuing a paragraph is text), and never inside a JSX tag or an
// expression. Everything here was checked against @mdx-js/mdx 3.1.1, whose
// Markdown has no indented code: headings, lists, block quotes and JSX may be
// indented any amount.

// flowState is what the line before the one being read leaves open.
type flowState int

const (
	// flowStart: nothing a line could continue — the page start, a blank
	// line, the frontmatter, or a construct ending with its line (a heading,
	// a fence, a JSX or expression line).
	flowStart flowState = iota
	// flowParagraph: a paragraph that the next line continues unless that
	// line starts a construct able to interrupt it.
	flowParagraph
	// flowContainerParagraph: a paragraph in a block quote or list item,
	// which an unindented line may continue lazily — a lazy line is never a
	// setext underline.
	flowContainerParagraph
	// flowDefinition: link reference definitions with no paragraph text yet.
	// A line may continue them as it would a paragraph, but an underline
	// after them is text: there is no paragraph to make a heading of.
	flowDefinition
)

// inParagraph reports whether the next line may continue a paragraph.
func (s flowState) inParagraph() bool {
	return s == flowParagraph || s == flowContainerParagraph || s == flowDefinition
}

// definitionPattern matches the start of a link reference definition.
var definitionPattern = regexp.MustCompile(`^\[(?:\\.|[^\\\[\]])+\]:[ \t]*\S`)

// lineEnd returns the offset of the "\n" ending the line holding i, or
// len(src).
func lineEnd(src string, i int) int {
	if nl := strings.IndexByte(src[i:], '\n'); nl >= 0 {
		return i + nl
	}
	return len(src)
}

// isMarkdownBlank reports whether s holds only spaces and tabs.
func isMarkdownBlank(s string) bool {
	return strings.Trim(s, " \t") == ""
}

// skipMarkdownSpace skips spaces and tabs from i, up to lim.
func skipMarkdownSpace(src string, i, lim int) int {
	for i < lim && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	return i
}

// maxFlowDepth bounds the block quotes and list items classifyFlowLine reads
// into on one line. Each level may scan the rest of the line once (a thematic
// break is tested at every list marker), so without a bound a line of n
// nested markers costs time quadratic in n. A line nested deeper is taken for
// paragraph text: no ESM block can start on the line after it, so the bound
// can only make the recognizer bind less, never more.
const maxFlowDepth = 32

// classifyFlowLine returns the state a line leaves, its text starting at its
// first non-blank byte i and ending at eol, after a line that left state;
// indented tells whether blanks came before i. It reads the line alone: a JSX
// tag or expression running past eol is taken for text. The caller handles
// fences, blank lines and ESM.
func classifyFlowLine(src string, i, eol int, state flowState, indented bool) flowState {
	return classifyFlowLineAt(src, i, eol, state, indented, 0)
}

// classifyFlowLineAt is classifyFlowLine for text depth containers deep.
func classifyFlowLineAt(src string, i, eol int, state flowState, indented bool, depth int) flowState {
	if i == eol {
		return flowStart // an empty block quote or list item
	}
	paragraph := flowParagraph
	if state == flowContainerParagraph {
		paragraph = flowContainerParagraph
	}
	if depth > maxFlowDepth {
		return paragraph
	}
	s := src[i:eol]
	switch c := s[0]; {
	case c == '#':
		n := len(s) - len(strings.TrimLeft(s, "#"))
		if n <= 6 && (n == len(s) || s[n] == ' ' || s[n] == '\t') {
			return flowStart // an ATX heading
		}
	case c == '>':
		// A block quote interrupts a paragraph; its text is read as a line
		// of its own, continuing a paragraph of the quote.
		inner := flowStart
		if state == flowContainerParagraph {
			inner = flowParagraph
		}
		text := skipMarkdownSpace(src, i+1, eol)
		return inContainer(classifyFlowLineAt(src, text, eol, inner, text > i+2, depth+1))
	case c == '<' || c == '{':
		if _, _, flow := mdxFlowEnd(src, i, eol, nil); flow {
			return flowStart
		}
	case c == '-' || c == '*' || c == '_' || c == '+' || c == '=':
		if isThematicBreak(s) {
			return flowStart
		}
		if (state == flowParagraph || state == flowContainerParagraph) && (c == '-' || c == '=') && strings.TrimRight(s, string(c)+" \t") == "" {
			if state != flowContainerParagraph || indented {
				return flowStart // a setext heading underline
			}
			if c == '=' {
				return paragraph // lazy text: a lazy line underlines nothing
			}
			// An unindented "-" after a quoted or listed paragraph starts a
			// list item, as any marker would; "--" is lazy text.
		}
		if c == '-' || c == '*' || c == '+' {
			return listItemState(src, i+1, eol, state, true, depth)
		}
	case c >= '0' && c <= '9':
		n := 0
		for n < len(s) && n < 10 && s[n] >= '0' && s[n] <= '9' {
			n++
		}
		if n <= 9 && n < len(s) && (s[n] == '.' || s[n] == ')') {
			// Only an item numbered 1 may interrupt a paragraph.
			return listItemState(src, i+n+1, eol, state, strings.TrimLeft(s[:n], "0") == "1", depth)
		}
	case c == '[':
		if (state == flowStart || state == flowDefinition) && definitionPattern.MatchString(s) {
			return flowDefinition
		}
	}
	return paragraph
}

// inContainer returns the state a container line leaves when its text left
// state.
func inContainer(state flowState) flowState {
	if state.inParagraph() { // a definition included
		return flowContainerParagraph
	}
	return state
}

// listItemState classifies a line whose list marker ends at i. A marker must
// be followed by a blank or the line end. An empty item cannot interrupt a
// paragraph, nor can an ordered item not numbered 1 (mayInterrupt) — but a
// paragraph in a block quote or list item is closed by an item at the outer
// level, not interrupted; a non-empty item's text is read as a line of its
// own. depth is the line's nesting before the marker.
func listItemState(src string, i, eol int, state flowState, mayInterrupt bool, depth int) flowState {
	paragraph := flowParagraph
	if state == flowContainerParagraph {
		paragraph = flowContainerParagraph
	}
	if i < eol && src[i] != ' ' && src[i] != '\t' {
		return paragraph
	}
	text := skipMarkdownSpace(src, i, eol)
	if (state == flowParagraph || state == flowDefinition) && (text == eol || !mayInterrupt) {
		return paragraph
	}
	return inContainer(classifyFlowLineAt(src, text, eol, flowStart, false, depth+1))
}

// isThematicBreak reports whether s, starting at its first non-blank byte, is
// three or more of one of "*", "-", "_" with only blanks between.
func isThematicBreak(s string) bool {
	c, n := s[0], 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case c:
			n++
		case ' ', '\t':
		default:
			return false
		}
	}
	return n >= 3 && (c == '*' || c == '-' || c == '_')
}

// mdxFlowEnd reads the JSX tags and expressions starting at i, as MDX reads a
// line of them: tags and expressions separated by spaces or tabs, never two
// expressions in a row, with nothing else before the line end. A tag or
// expression may run over several lines, but must end before lim, where the
// caller puts the next blank line: whether MDX reads one on past a blank line
// is not certain enough to hide the Markdown after it. The one exception is
// an MDX comment, {/* … */}, holding nothing but block comments, which may
// run on to the end of the page when comments is set (and never past lim
// when it is nil). It returns where the reading stopped — the line end when
// flow is true — and done, the offset after the last tag or expression read
// whole.
func mdxFlowEnd(src string, i, lim int, comments *jsText) (done, end int, flow bool) {
	var r jsxReader
	return r.flowEnd(src, i, lim, comments)
}

// flowRead is what mdxFlowRead reads.
type flowRead struct {
	done, end int
	// closed: the tags and expressions close and end the line; certain: no
	// expression among them closed on a reading the lexer is unsure of.
	closed, certain bool
}

// mdxFlowRead is mdxFlowEnd with no limit, for a tag or expression that runs
// past a blank line: it reports one closed whose expressions close on a
// token the lexer cannot classify for sure (esmLexer.uncertain), but not
// certain, so the caller can fail open — start the line after it fresh —
// without hiding the Markdown in it.
func mdxFlowRead(src string, i int, comments *jsText) flowRead {
	r := jsxReader{lenient: true}
	done, end, flow := r.flowEnd(src, i, len(src), comments)
	return flowRead{done: done, end: end, closed: flow, certain: flow && !r.uncertain}
}

// jsxReader reads JSX tags and expressions. A lenient reader takes an
// expression that closes on an uncertain reading for closed, and records
// that it did in uncertain.
type jsxReader struct {
	lenient, uncertain bool
}

// expressionEnd is mdxExpressionEnd, but lenient as the reader is.
func (r *jsxReader) expressionEnd(src string, i, lim int) (int, bool) {
	end, closed, certain := mdxExpressionRead(src, i, lim)
	if r.lenient && closed && !certain {
		r.uncertain = true
		return end, true
	}
	return end, certain
}

// flowEnd is mdxFlowEnd.
func (r *jsxReader) flowEnd(src string, i, lim int, comments *jsText) (done, end int, flow bool) {
	p := i
	done = i
	afterExpression := false
	for {
		var ok bool
		switch {
		case src[p] == '<':
			p, ok = r.tagEnd(src, p, lim)
			afterExpression = false
		case src[p] == '{' && !afterExpression:
			p, ok = r.flowExpressionEnd(src, p, lim, comments)
			afterExpression = true
		}
		if !ok {
			return done, p, false
		}
		done = p
		p = skipMarkdownSpace(src, p, len(src))
		if p == len(src) || src[p] == '\n' {
			return done, p, true
		}
		if p >= lim || src[p] != '<' && src[p] != '{' {
			return done, p, false
		}
	}
}

// flowExpressionEnd is mdxExpressionEnd for an expression mdxFlowEnd reads:
// one holding only block comments may run past lim (see mdxFlowEnd).
func (r *jsxReader) flowExpressionEnd(src string, i, lim int, comments *jsText) (int, bool) {
	if comments != nil {
		switch end, kind := mdxCommentEnd(src, i, comments); kind {
		case commentClosed:
			return end, true
		case commentUnclosed:
			return i, false
		}
	}
	return r.expressionEnd(src, i, lim)
}

// mdxComment is what mdxCommentEnd finds in an expression.
type mdxComment uint8

const (
	notComment      mdxComment = iota // something but block comments and whitespace
	commentClosed                     // only block comments, then the closing "}"
	commentUnclosed                   // a block comment that never closes
)

// mdxCommentEnd reads the expression whose "{" is at i when it holds only
// whitespace and block comments, an MDX comment: MDX reads it whole,
// whatever its lines look like, blank ones included. It returns the offset
// after its "}" with commentClosed. comments finds each comment's end and
// the whitespace after it, so asking about many comments, or from many lines
// inside one, costs no rescan of the page.
func mdxCommentEnd(src string, i int, comments *jsText) (int, mdxComment) {
	saw := false
	for p := skipJSXSpace(src, i+1, len(src)); ; {
		switch {
		case p < len(src) && src[p] == '}' && saw:
			return p + 1, commentClosed
		case strings.HasPrefix(src[p:], "/*"):
			end, ok := comments.blockCommentEnd(p)
			if !ok {
				return len(src), commentUnclosed
			}
			p, saw = comments.spaceAfter(end), true
		default:
			return i, notComment
		}
	}
}

// blankLines finds, for a line, the first blank line after it: where a
// multi-line JSX tag or expression must end (mdxFlowEnd). Asked about lines
// in ascending order, as readers ask, it reads each line at most once.
type blankLines struct {
	src string
	// from and at: no line after the one ending at from, up to the blank
	// line starting at at, is blank.
	from, at int
}

// after returns the offset of the first blank line (spaces, tabs and a
// carriage return at most) after the line ending at eol, or len(src).
func (b *blankLines) after(eol int) int {
	if b.at > 0 && eol >= b.from && eol < b.at {
		return b.at
	}
	b.from, b.at = eol, len(b.src)
	for p := eol + 1; p < len(b.src); {
		e := lineEnd(b.src, p)
		if strings.Trim(b.src[p:e], " \t\r") == "" {
			b.at = p
			break
		}
		p = e + 1
	}
	return b.at
}

// skipJSXSpace skips the whitespace a JSX tag may hold between its parts,
// line endings included, from i up to lim.
func skipJSXSpace(src string, i, lim int) int {
	for i < lim && (src[i] == ' ' || src[i] == '\t' || src[i] == '\n' || src[i] == '\r') {
		i++
	}
	return i
}

// jsxNameEnd returns the end of the JSX name — an identifier that may hold
// "-" — starting at i, or i. It never reads past lim.
func jsxNameEnd(src string, i, lim int) int {
	j := i
	for j < lim {
		r, size := utf8.DecodeRuneInString(src[j:lim])
		if j == i && !isIdentifierStart(r) || j > i && !isIdentifierPart(r) && r != '-' {
			break
		}
		j += size
	}
	return j
}

// jsxTagEnd reads the JSX tag whose "<" is at i: an opening, closing or
// self-closing tag, or a fragment, with string, expression and spread
// attributes. It returns the offset after the tag's ">", or where reading
// stopped and false. It never reads past lim.
func jsxTagEnd(src string, i, lim int) (int, bool) {
	var r jsxReader
	return r.tagEnd(src, i, lim)
}

// tagEnd is jsxTagEnd, but lenient as the reader is.
func (r *jsxReader) tagEnd(src string, i, lim int) (int, bool) {
	// No whitespace may follow the "<": "a < b" is text.
	p := i + 1
	closing := p < lim && src[p] == '/'
	if closing {
		p = skipJSXSpace(src, p+1, lim)
	}
	if p < lim && src[p] == '>' {
		return p + 1, true // a fragment
	}
	// The name, with its member ("a.b") or local ("a:b") parts.
	for first := true; ; first = false {
		end := jsxNameEnd(src, p, lim)
		if end == p {
			return p, false
		}
		p = skipJSXSpace(src, end, lim)
		if p >= lim || (src[p] != '.' && src[p] != ':') || !first && src[p] == ':' {
			break
		}
		p = skipJSXSpace(src, p+1, lim)
	}
	for {
		p = skipJSXSpace(src, p, lim)
		if p >= lim {
			return p, false
		}
		switch c := src[p]; {
		case c == '>':
			return p + 1, true
		case c == '/' && !closing:
			q := skipJSXSpace(src, p+1, lim)
			if q < lim && src[q] == '>' {
				return q + 1, true
			}
			return q, false
		case closing:
			return p, false
		case c == '{':
			var ok bool
			if p, ok = r.expressionEnd(src, p, lim); !ok {
				return p, false
			}
		default:
			end := jsxNameEnd(src, p, lim)
			if end == p {
				return p, false
			}
			p = skipJSXSpace(src, end, lim)
			if p < lim && src[p] == ':' {
				q := skipJSXSpace(src, p+1, lim)
				if end = jsxNameEnd(src, q, lim); end == q {
					return q, false
				}
				p = skipJSXSpace(src, end, lim)
			}
			if p >= lim || src[p] != '=' {
				continue
			}
			p = skipJSXSpace(src, p+1, lim)
			if p >= lim {
				return p, false
			}
			switch src[p] {
			case '"', '\'':
				// A JSX string has no escapes and may span lines.
				q := strings.IndexByte(src[p+1:lim], src[p])
				if q < 0 {
					return lim, false
				}
				p += q + 2
			case '{':
				var ok bool
				if p, ok = r.expressionEnd(src, p, lim); !ok {
					return p, false
				}
			default:
				return p, false
			}
		}
	}
}

// mdxExpressionEnd returns the offset after the "}" closing the MDX expression
// whose "{" is at i. The JavaScript inside is read by the esmLexer, a line at
// a time, so a brace in a string, a template literal or a comment does not
// count, and JSX is read as JSX: in an element's text and its tags, "//",
// "/*", quotes and backticks are text, and only attribute values and the
// expressions in braces are JavaScript. ok is false when the expression does
// not close before lim, or the lexer met what it cannot read for sure: a
// string left open at its line end, or a token it cannot classify.
func mdxExpressionEnd(src string, i, lim int) (int, bool) {
	end, _, certain := mdxExpressionRead(src, i, lim)
	return end, certain
}

// mdxExpressionRead reads the MDX expression whose "{" is at i as
// mdxExpressionEnd does. closed reports that it closes before lim with
// nothing the lexer is sure acorn rejects; certain, that the lexer also met
// no token it cannot classify (esmLexer.uncertain) on the way.
func mdxExpressionRead(src string, i, lim int) (end int, closed, certain bool) {
	l := esmLexer{expression: true}
	l.push(esmBrace)
	for p := i + 1; p < lim; {
		j := lineEnd(src[:lim], p)
		end, _ := l.scan(src, p, j)
		if l.closed {
			return end, !l.invalid, !l.invalid && !l.uncertain
		}
		p = j + 1
	}
	return lim, false, false
}

// esmLexer reads the JavaScript of an ESM block, a line at a time, to tell
// three things. Whether the block is still open at a blank line — an unclosed
// bracket, block comment, string, template literal or JSX element — where MDX
// reads the block on past that line. (MDX also reads on after a statement
// awaiting its next operand; the lexer does not, as that depends on reading
// every token right.)
// Where a statement starts at the top level of the code, where only an import
// or export declaration may stand: an import there is a declaration for the
// caller to parse, and an import-looking line anywhere else — in a comment, a
// template literal (export const code = `…` holding an example import) or JSX
// — is not. And whether the block holds something MDX's parser, acorn, would
// reject (invalid), at the top level of the code: a statement that is not an
// import or export declaration, an empty statement included; an unbalanced
// closing bracket; a token that cannot follow the one before it, such as two
// words in a row; or a line that cannot continue the statement before it —
// a fence marker, a JSX tag, a heading, a thematic break or prose after a
// complete declaration. MDX does not compile such a page.
//
// It is not a JavaScript parser, and what it cannot tell it accepts: a
// mistake inside brackets, JSX or a template literal goes unseen, and after a
// token it cannot classify (uncertain) it rejects nothing. A new line ends an
// export const, let, var or default expression where JavaScript's automatic
// semicolon insertion would: after a complete expression, when the line's
// first token cannot continue it ("{" is taken to continue it, as a function
// body may start on its own line). A line always ends an import declaration,
// an export clause or an export from a module (export { a }, export * from
// "m"), and an exported function's or class's body.
//
// It reads each byte once and knows JSX, so a backtick in an element's text,
// as in export const Key = () => <kbd>`</kbd>, opens no template literal. A
// "<" starts JSX, and a "/" a regular expression, where an expression may
// start (after an operator, an opening bracket, the ")" of an if, while, for
// or with head, or a keyword such as return), not after an operand. A word
// after "." or "?." is a property name and a word an export declares a name,
// whatever their spelling (x.default, export const from), and "from", "as",
// "of" and "async" are keywords only where they act as one. A quoted string
// or regular expression left open at its line end invalidates the block, as
// acorn rejects it, unless a backslash continues the string; a JSX attribute
// string may span lines.
type esmLexer struct {
	depth int // open "(" and "[" outside JSX text
	// parens holds, for each open "(" and "[", whether it is the head of
	// an if, while, for or with statement: after its ")" an expression
	// starts, so "/" opens a regular expression and "<" JSX.
	parens    []bool
	strQuote  byte         // the quote of a string a backslash continued onto the next line
	contexts  []esmContext // open "{", template literals and JSX, innermost last
	inComment bool         // in a /* block comment */
	quote     byte         // the quote of an open JSX attribute string
	operand   bool         // the last token was an operand: "<" and "/" are operators
	// The last token was "." or "?." (a word after it is a property name),
	// a "}" in code, or this word.
	afterDot   bool
	afterBrace bool
	lastWord   string
	// uncertain: the lexer met a token it cannot classify for sure — a "/"
	// right after a "}", which a block makes a regular expression and an
	// object literal a division. What it reads after that may be wrong, so
	// nothing after it rejects the block, and the block is not read on
	// past a blank line.
	uncertain bool
	stmt      esmStatement // what the top level expects next
	export    exportForm   // the shape of the export being read
	lineStart bool         // no token has been read on the current line
	invalid   bool         // acorn would reject the block
	naming    esmBind      // the next word is the name an export declares
	// importEnd: the declaration just ended is an import, whose ";" may
	// follow on a later line; semicolon is then that ";"'s offset, or -1.
	importEnd bool
	semicolon int
	// namingDefault: that name is a default export's, not exported by it.
	namingDefault bool
	declaring     esmBind      // an exported const, let or var: "," starts a declarator
	names         []esmBinding // the names the block's exports declare
	// namesUnknown: a destructuring pattern declares names not read.
	namesUnknown bool
	// exported holds the local names "export { a, b as c }" exports, which
	// must be declared; clauseMark is where the current clause's locals
	// start, and clauseNext that the next word in it names a local.
	exported   []string
	clauseMark int
	clauseNext bool
	// exportedLow: the fewest entries exported held since esmNames last
	// counted them.
	exportedLow int
	// exportNames holds the names the block exports, by default or by a
	// clause, which may not repeat; clauseName is the one the current
	// clause specifier exports, and clauseAs that "as" renames it next.
	exportNames []string
	clauseName  string
	clauseAs    bool
	// expression: the lexer reads an MDX expression, opened by the "{" it
	// starts in, and stops after the "}" closing it, setting closed.
	expression, closed bool
}

// esmBind is how a declaration binds its name: as a var, or lexically, as
// let, const, a class, a function at a module's top level, or an import
// does.
type esmBind uint8

const (
	bindNone esmBind = iota
	bindVar
	bindLexical
)

// esmBinding is a name an ESM block declares; exported unless it names a
// default export's function or class.
type esmBinding struct {
	name     string
	lexical  bool
	exported bool
}

// esmStatement is where the top level of an ESM block's code stands.
type esmStatement uint8

const (
	// stmtStart: a statement starts at the next token — at the block's
	// start, or after a ";".
	stmtStart esmStatement = iota
	// stmtAfterDecl: a declaration has ended — an import, an export
	// clause, an export from a module, a function or class body. On its
	// line only a ";" or another declaration may follow; a statement
	// starts on a later one.
	stmtAfterDecl
	// stmtIn: inside an export declaration.
	stmtIn
)

// exportForm tells how an export declaration ends.
type exportForm uint8

const (
	exportExpression exportForm = iota // export const, let, var or default with an expression: by its tokens
	exportHead                         // after "export" or "export async"
	exportDefault                      // after "export default"
	exportClause                       // in "export { … }"
	exportClauseEnd                    // after the clause's "}": "from" may follow
	exportFrom                         // "export * …" or "… from": at the module specifier
	exportBody                         // a function or class: at its body's "}"
)

// esmContext is a construct the esmLexer is inside.
type esmContext uint8

const (
	esmBrace      esmContext = iota // after a "{" in code, a "${" or a JSX "{"
	esmTemplate                     // a template literal's text
	esmTag                          // a JSX opening tag, between "<" and ">"
	esmClosingTag                   // a JSX closing tag
	esmChildren                     // a JSX element's children
)

// operatorWords are the keywords after which an expression starts, or the
// declaration goes on: a line ending with one continues on the next, and a
// word may follow one.
var operatorWords = map[string]bool{
	"return": true, "typeof": true, "case": true, "do": true, "else": true, "in": true, "of": true,
	"new": true, "delete": true, "void": true, "yield": true, "await": true, "instanceof": true,
	"export": true, "default": true, "const": true, "let": true, "var": true, "function": true,
	"class": true, "extends": true, "throw": true, "async": true, "as": true, "from": true,
}

// controlWords are the keywords whose parenthesized head a statement
// follows.
var controlWords = map[string]bool{"if": true, "while": true, "for": true, "with": true}

// isKeyword reports whether word, which ends at end on a line ending at j,
// is an operator keyword here — an expression or declaration goes on after
// it. A property name or a declared name (property) never is; "of", "as" and
// "from" are only after an operand ("x of y", "* as ns", "} from"), and
// "async" only before a word ("async function", "async x => x").
func (l *esmLexer) isKeyword(src string, end, j int, word string, property bool) bool {
	if property || !operatorWords[word] {
		return false
	}
	switch word {
	case "of", "as", "from":
		return l.operand
	case "async":
		next := skipMarkdownSpace(src, end, j)
		return next < j && isWordByte(src[next])
	}
	return true
}

// reject records that acorn rejects the block, unless the lexer has met a
// token it cannot classify (uncertain): what it reads after that is not
// evidence.
func (l *esmLexer) reject() {
	if !l.uncertain {
		l.invalid = true
	}
}

// stringDone records that a string literal closed.
func (l *esmLexer) stringDone() {
	l.operand = true
	if l.atTopLevel() && l.stmt == stmtIn && l.export == exportFrom {
		l.endDeclaration() // the module specifier
	}
}

// jsString is how a string literal's line ends.
type jsString uint8

const (
	stringClosed    jsString = iota
	stringContinued          // a backslash continues it on the next line
	stringOpen               // unterminated: acorn rejects it
)

// jsStringEnd reads a string literal quoted by q from p, after its quote or
// at the start of a line it was continued onto, up to the line end j. It
// returns the offset after the closing quote, or j.
func jsStringEnd(src string, p, j int, q byte) (int, jsString) {
	for ; p < j; p++ {
		switch src[p] {
		case q:
			return p + 1, stringClosed
		case '\\':
			if p+1 == j || p+2 == j && src[p+1] == '\r' {
				return j, stringContinued
			}
			p++
		}
	}
	return j, stringOpen
}

// top returns the innermost context, or esmBrace's zero value with ok false
// at the top level.
func (l *esmLexer) top() (esmContext, bool) {
	if n := len(l.contexts); n > 0 {
		return l.contexts[n-1], true
	}
	return 0, false
}

func (l *esmLexer) push(c esmContext) { l.contexts = append(l.contexts, c) }

func (l *esmLexer) pop() {
	if n := len(l.contexts); n > 0 {
		l.contexts = l.contexts[:n-1]
	}
}

// atTopLevel reports whether the next byte is code outside every bracket.
func (l *esmLexer) atTopLevel() bool {
	return l.depth == 0 && len(l.contexts) == 0 && !l.inComment && l.quote == 0 && l.strQuote == 0
}

// endDeclaration records that a declaration ended; an import declaration
// the caller parsed is one.
func (l *esmLexer) endDeclaration() {
	l.stmt, l.export, l.operand, l.importEnd = stmtAfterDecl, exportExpression, false, false
}

// scan reads src[i:j], which ends at a line end, and returns j — or, with
// true, the offset of an "import" keyword starting a statement, which the
// caller parses as a declaration before reading on.
func (l *esmLexer) scan(src string, i, j int) (int, bool) {
	for p := i; p < j; p++ {
		if l.inComment {
			end := strings.Index(src[p:j], "*/")
			if end < 0 {
				return j, false
			}
			p += end + 1
			l.inComment = false
			continue
		}
		if l.strQuote != 0 {
			// A string a backslash continued from the line before.
			end, st := jsStringEnd(src, p, j, l.strQuote)
			if st == stringContinued {
				return j, false
			}
			l.strQuote = 0
			if st == stringOpen {
				l.reject()
			}
			p = end - 1
			l.stringDone()
			continue
		}
		if l.quote != 0 {
			end := strings.IndexByte(src[p:j], l.quote)
			if end < 0 {
				return j, false
			}
			p += end
			l.quote = 0
			continue
		}
		c := src[p]
		switch ctx, ok := l.top(); {
		case ok && ctx == esmTemplate:
			switch {
			case c == '\\':
				p++
			case c == '`':
				l.pop()
				l.operand = true
			case c == '$' && p+1 < j && src[p+1] == '{':
				l.push(esmBrace)
				l.operand = false
				p++
			}
			continue
		case ok && (ctx == esmTag || ctx == esmClosingTag):
			switch {
			case c == '"' || c == '\'':
				l.quote = c
			case c == '{':
				l.push(esmBrace)
				l.operand = false
			case c == '/' && p+1 < j && src[p+1] == '>':
				l.pop() // a self-closing element
				l.operand = true
				p++
			case c == '>':
				l.pop()
				if ctx == esmClosingTag {
					l.pop() // the children the closing tag ends
					l.operand = true
				} else {
					l.push(esmChildren)
				}
			}
			continue
		case ok && ctx == esmChildren:
			switch {
			case c == '{':
				l.push(esmBrace)
				l.operand = false
			case c == '<' && p+1 < j && src[p+1] == '/':
				l.push(esmClosingTag)
				p++
			case c == '<' && p+1 < j && src[p+1] == '>':
				l.push(esmChildren) // a fragment
				p++
			case c == '<':
				l.push(esmTag)
			}
			continue
		}
		// Code.
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			continue
		case c >= utf8.RuneSelf && jsUnicodeLineTerminator(src, p):
			// U+2028 and U+2029 end a line for JavaScript, not for Markdown.
			l.lineStart = true
			p += len("\u2028") - 1
			continue
		case c >= utf8.RuneSelf && jsWhiteSpaceLen(src, p) > 0:
			p += jsWhiteSpaceLen(src, p) - 1
			continue
		case c == '/' && p+1 < j && src[p+1] == '/':
			return j, false
		case c == '/' && p+1 < j && src[p+1] == '*':
			l.inComment = true
			p++
			continue
		}
		if c == '<' && strings.HasPrefix(src[p:j], "<!--") {
			l.reject() // an HTML comment, which module code may not hold
		}
		dot, brace, prevWord := l.afterDot, l.afterBrace, l.lastWord
		l.afterDot, l.afterBrace, l.lastWord = false, false, ""
		word := ""
		if isWordByte(c) {
			word = src[p:identifierEnd(src, p)]
		}
		top := l.atTopLevel()
		// A word an export declares is a name, whatever its spelling, as
		// is one after "." or "?."; "export const from = 1" and "x.default"
		// end with an operand.
		name := top && l.stmt == stmtIn && l.naming != bindNone && word != "" && word != "extends"
		keyword := word != "" && l.isKeyword(src, p+len(word), j, word, dot || name)
		if l.stmt == stmtIn && l.export == exportClause && l.depth == 0 && len(l.contexts) == 1 {
			// In an export clause: "{ a, b as c }" exports locals a and b.
			switch {
			case word != "" && l.clauseNext:
				l.exported = append(l.exported, word)
				l.clauseName, l.clauseAs = word, false
			case word != "" && l.clauseAs:
				l.clauseName, l.clauseAs = word, false // "as" included: { x as as }
			case word == "as":
				l.clauseAs = true
			case c == ',' || c == '}':
				if l.clauseName != "" {
					l.exportNames = append(l.exportNames, l.clauseName)
				}
				l.clauseName, l.clauseAs = "", false
			}
			l.clauseNext = c == ','
		}
		if top {
			if l.lineStart {
				l.lineStart = false
				switch {
				case l.stmt == stmtAfterDecl:
					if c != ';' && !(l.export == exportClauseEnd && word == "from") {
						l.stmt = stmtStart
					}
				case l.stmt == stmtIn && l.export == exportExpression && l.operand && !continuesStatement(src, p, j, word):
					l.stmt = stmtStart // a semicolon is inserted before the line
				}
			}
			switch {
			case l.stmt == stmtIn:
				l.exportToken(c, word)
				if !dot && (word == "export" || word == "import" && !importExpression(src, p)) {
					l.reject()
				}
			case c == ';' && l.stmt == stmtAfterDecl:
				if l.importEnd {
					l.semicolon = p // the import's own, on a later line
				}
				l.stmt, l.operand, l.importEnd = stmtStart, false, false
				continue
			case l.stmt == stmtAfterDecl && l.export == exportClauseEnd && word == "from":
				l.stmt, l.export = stmtIn, exportFrom
				l.exported = l.exported[:l.clauseMark] // re-exported, not local
				l.exportedLow = min(l.exportedLow, l.clauseMark)
			case word == "import":
				return p, true
			case word == "export":
				l.stmt, l.export, l.operand = stmtIn, exportHead, false
				l.declaring, l.naming = bindNone, bindNone
				p += len("export") - 1
				continue
			default:
				// A statement MDX does not allow: anything but an import or
				// export declaration, an empty one included.
				l.reject()
				l.stmt, l.export = stmtIn, exportExpression
			}
			if l.stmt == stmtIn && l.export != exportFrom && l.operand && (word != "" && !keyword || c == '"' || c == '\'' || c >= '0' && c <= '9') {
				l.reject() // an operand after an operand
			}
			if c == '#' || c == '@' {
				l.reject() // a private name or a decorator out of place
			}
		}
		switch {
		case c == '(' || c == '[':
			l.depth++
			l.parens = append(l.parens, c == '(' && !dot && controlWords[prevWord])
			l.operand = false
		case c == ')' || c == ']':
			control := false
			if l.depth > 0 {
				l.depth--
				if n := len(l.parens); n > 0 {
					control, l.parens = l.parens[n-1], l.parens[:n-1]
				}
			} else if len(l.contexts) == 0 {
				l.reject()
			}
			// After "if (…)" a statement starts; after any other ")" or
			// "]", an operand ends.
			l.operand = !control
		case c == '{':
			l.push(esmBrace)
			l.operand = false
		case c == '}':
			if ctx, ok := l.top(); ok && ctx == esmBrace {
				l.pop()
				if l.expression && len(l.contexts) == 0 {
					l.closed = true
					return p + 1, false
				}
				if l.atTopLevel() && l.stmt == stmtIn {
					switch l.export {
					case exportClause:
						l.endDeclaration()
						l.export = exportClauseEnd
						continue
					case exportBody:
						// A function or class declaration takes no ";": one
						// after it would be an empty statement.
						l.stmt, l.export, l.operand = stmtStart, exportExpression, false
						continue
					}
				}
			} else if !ok {
				l.reject()
			}
			// Back in a template literal or JSX, or after a block or an
			// object literal: "<" after "}" is taken for an operator.
			l.operand = true
			if ctx, ok := l.top(); !ok || ctx == esmBrace {
				l.afterBrace = true
			}
		case c == ';':
			if top {
				l.stmt, l.export = stmtStart, exportExpression
			}
			l.operand = false
		case c == '"' || c == '\'':
			end, st := jsStringEnd(src, p+1, j, c)
			if st == stringContinued {
				l.strQuote = c
				return j, false
			}
			// A string literal cannot span lines but by a backslash.
			if st == stringOpen {
				l.reject()
			}
			p = end - 1
			l.stringDone()
		case c == '`':
			l.push(esmTemplate)
		case c == '/' && brace:
			// A regular expression after a block, a division after an
			// object literal: the lexer cannot tell.
			l.uncertain = true
		case c == '/' && !l.operand:
			end, closed := regexpLiteralEnd(src, p, j)
			if top && l.stmt == stmtIn && !closed {
				// A regular expression cannot span lines: "</Note>" after
				// an operand is a closing tag.
				l.reject()
			}
			p = end - 1
			l.operand = true
		case c == '<' && !l.operand && p+1 < j && src[p+1] == '>':
			l.push(esmChildren) // a fragment
			p++
		case c == '<' && !l.operand && p+1 < j && jsxNameEnd(src, p+1, j) > p+1:
			l.push(esmTag)
		case c >= '0' && c <= '9':
			// A number: 1.5, 0x1F, 1_000, 10n.
			end := p + 1
			for end < j && (src[end] == '.' || src[end] == '_' || '0' <= src[end] && src[end] <= '9' ||
				'a' <= src[end] && src[end] <= 'z' || 'A' <= src[end] && src[end] <= 'Z') {
				end++
			}
			l.operand = true
			p = end - 1
		case word != "" || c >= utf8.RuneSelf:
			end := p + max(len(word), 1) // a byte no identifier starts with alone
			l.operand = !keyword
			if !dot {
				l.lastWord = word
			}
			p = end - 1
		default:
			// An operator or other punctuator. One that needs an operand on
			// its left cannot follow another operator, nor "!" or "~" an
			// operand: "> >" is a block quote's second line, "| |" a table's.
			n := punctuatorLen(src, p, j)
			op := src[p : p+n]
			if top && l.stmt == stmtIn && l.export != exportFrom && (!l.operand && binaryOnly(op) || l.operand && (op == "!" || op == "~")) {
				l.reject()
			}
			p += n - 1
			l.operand = l.operand && (op == "++" || op == "--")
			l.afterDot = op == "." || op == "?."
		}
	}
	return j, false
}

// punctuators are JavaScript's punctuators of more than one byte, longest
// first.
var punctuators = []string{">>>=", "...", "===", "!==", "**=", "<<=", ">>=", ">>>", "&&=", "||=", "??=",
	"=>", "==", "!=", "<=", ">=", "&&", "||", "??", "?.", "++", "--", "+=", "-=", "*=", "/=", "%=", "&=",
	"|=", "^=", "<<", ">>", "**"}

// punctuatorLen returns the length of the punctuator at p, at least 1.
func punctuatorLen(src string, p, j int) int {
	for _, op := range punctuators {
		if strings.HasPrefix(src[p:j], op) {
			return len(op)
		}
	}
	return 1
}

// binaryOnly reports whether the punctuator op needs an operand on its left.
// "*" is left out: it follows "export" and "function" too.
func binaryOnly(op string) bool {
	switch op[0] {
	case '>', '|', '&', '%', '^', '?':
		return true
	case '=', '<':
		return len(op) > 1 || op[0] == '='
	case '*':
		return len(op) > 1
	case '!':
		return op != "!"
	}
	return false
}

// exportToken advances the export form over the top-level token c (word,
// when it is one), read inside an export declaration.
func (l *esmLexer) exportToken(c byte, word string) {
	if l.naming != bindNone {
		// The name an exported const, let, var, function or class
		// declares; a destructuring pattern's names are not read.
		switch {
		case word == "extends":
			// export default class extends Base: the class has no name.
		case word != "":
			l.names = append(l.names, esmBinding{word, l.naming == bindLexical, !l.namingDefault})
		case c == '{' || c == '[':
			l.namesUnknown = true
		}
		if word != "" || c != '*' {
			l.naming = bindNone
		}
	}
	if c == ',' && l.declaring != bindNone {
		l.naming = l.declaring // another declarator
	}
	switch l.export {
	case exportHead, exportDefault:
		switch {
		case word == "const" || word == "let" || word == "var":
			l.export = exportExpression
			l.naming = bindLexical
			if word == "var" {
				l.naming = bindVar
			}
			l.declaring = l.naming
			l.namingDefault = false
		case word == "function" || word == "class":
			l.namingDefault = l.export == exportDefault
			l.export = exportBody
			l.naming = bindLexical
		case word == "async":
		case word == "default" && l.export == exportHead:
			l.export = exportDefault
			l.exportNames = append(l.exportNames, "default")
		case c == '{' && l.export == exportHead:
			l.export = exportClause
			l.clauseMark, l.clauseNext = len(l.exported), true
		case c == '*' && l.export == exportHead:
			l.export = exportFrom
		default:
			l.export = exportExpression
		}
	}
}

// isWordByte reports whether an identifier may start with the byte c, or c
// starts a multi-byte rune, which identifierEnd judges.
func isWordByte(c byte) bool {
	return c == '_' || c == '$' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c >= utf8.RuneSelf
}

// continuesStatement reports whether the token at p, first on its line, can
// continue a statement whose last token was an operand. JavaScript inserts no
// semicolon before it then. word is the token when it is a word.
func continuesStatement(src string, p, j int, word string) bool {
	if word != "" {
		return word == "in" || word == "instanceof"
	}
	var next byte
	if p+1 < j {
		next = src[p+1]
	}
	switch c := src[p]; c {
	case '.', ',', '?', ':', '=', '%', '&', '|', '^', '>', '<', '(', '[', '{', '`', ';', '/':
		// "{" too: a function's body may start on its own line.
		return true
	case '*':
		return !isThematicBreak(src[p:lineEnd(src[:j], p)])
	case '+', '-':
		return next != c // "++" and "--" start a statement after a line break
	case '!':
		return next == '='
	}
	return false
}

// importExpression reports whether the "import" at p is an import call or
// import.meta, or a property name, which are expressions, not declarations.
func importExpression(src string, p int) bool {
	if p > 0 && src[p-1] == '.' {
		return true
	}
	q := p + len("import")
	for q < len(src) && (src[q] == ' ' || src[q] == '\t') {
		q++
	}
	return q < len(src) && (src[q] == '(' || src[q] == '.')
}

// regexpLiteralEnd returns the offset after the regular expression literal
// whose "/" is at i, or, with false, the end of its line when it does not
// close there.
func regexpLiteralEnd(src string, i, j int) (int, bool) {
	inClass := false
	for p := i + 1; p < j; p++ {
		switch src[p] {
		case '\\':
			p++
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '/':
			if !inClass {
				p++
				for p < j && identifierEnd(src, p) > p {
					p = identifierEnd(src, p) // the flags
				}
				return p, true
			}
		case '\n':
			return p, false
		}
	}
	return j, false
}

// open reports whether the block's JavaScript is left unclosed: a bracket,
// a comment, a string, a template literal or JSX. A statement awaiting its
// next operand is not open: whether it is depends on reading each token
// right, and a block read on past its blank line by mistake would hide the
// Markdown after it.
func (l *esmLexer) open() bool {
	return !l.atTopLevel()
}
