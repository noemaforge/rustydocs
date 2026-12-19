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
	// flowESM: an ESM block, which runs to the next blank line.
	flowESM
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

// classifyFlowLine returns the state a line leaves, its text starting at its
// first non-blank byte i and ending at eol, after a line that left state;
// indented tells whether blanks came before i. It reads the line alone: a JSX
// tag or expression running past eol is taken for text. The caller handles
// fences, blank lines and ESM.
func classifyFlowLine(src string, i, eol int, state flowState, indented bool) flowState {
	if i == eol {
		return flowStart // an empty block quote or list item
	}
	paragraph := flowParagraph
	if state == flowContainerParagraph {
		paragraph = flowContainerParagraph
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
		return inContainer(classifyFlowLine(src, text, eol, inner, text > i+2))
	case c == '<' || c == '{':
		if _, flow := mdxFlowEnd(src, i, eol); flow {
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
			return listItemState(src, i+1, eol, state, true)
		}
	case c >= '0' && c <= '9':
		n := 0
		for n < len(s) && n < 10 && s[n] >= '0' && s[n] <= '9' {
			n++
		}
		if n <= 9 && n < len(s) && (s[n] == '.' || s[n] == ')') {
			// Only an item numbered 1 may interrupt a paragraph.
			return listItemState(src, i+n+1, eol, state, strings.TrimLeft(s[:n], "0") == "1")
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
// own.
func listItemState(src string, i, eol int, state flowState, mayInterrupt bool) flowState {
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
	return inContainer(classifyFlowLine(src, text, eol, flowStart, false))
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
// expression may run over several lines. It returns where the reading
// stopped — the line end when flow is true — and never reads past lim.
func mdxFlowEnd(src string, i, lim int) (end int, flow bool) {
	p := i
	afterExpression := false
	for {
		var ok bool
		switch {
		case src[p] == '<':
			p, ok = jsxTagEnd(src, p, lim)
			afterExpression = false
		case src[p] == '{' && !afterExpression:
			p, ok = mdxExpressionEnd(src, p, lim)
			afterExpression = true
		}
		if !ok {
			return p, false
		}
		p = skipMarkdownSpace(src, p, lim)
		if p == lim || src[p] == '\n' {
			return p, true
		}
		if src[p] != '<' && src[p] != '{' {
			return p, false
		}
	}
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
			if p, ok = mdxExpressionEnd(src, p, lim); !ok {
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
				if p, ok = mdxExpressionEnd(src, p, lim); !ok {
					return p, false
				}
			default:
				return p, false
			}
		}
	}
}

// mdxExpressionEnd returns the offset after the "}" closing the MDX expression
// whose "{" is at i. The JavaScript inside is read as its tokens are, so a
// brace in a string, a template literal or a comment does not count: an MDX
// comment, {/* … */}, ends at the first "}" after its comment closes. ok is
// false when the expression does not close before lim. A string ends at its
// line, as it must in JavaScript, so a stray quote cannot hide the page.
func mdxExpressionEnd(src string, i, lim int) (int, bool) {
	depth := 0
	var templates []int // the brace depth each open "${" returns to
	inTemplate := false
	for p := i; p < lim; p++ {
		c := src[p]
		if inTemplate {
			switch {
			case c == '\\':
				p++
			case c == '`':
				inTemplate = false
			case c == '$' && p+1 < lim && src[p+1] == '{':
				templates = append(templates, depth)
				depth++
				inTemplate = false
				p++
			}
			continue
		}
		switch c {
		case '{':
			depth++
		case '}':
			depth--
			if n := len(templates); n > 0 && depth == templates[n-1] {
				templates = templates[:n-1]
				inTemplate = true
			} else if depth == 0 {
				return p + 1, true
			}
		case '`':
			inTemplate = true
		case '"', '\'':
			for p++; p < lim && src[p] != c && src[p] != '\n'; p++ {
				if src[p] == '\\' {
					p++
				}
			}
		case '/':
			if p+1 < lim && src[p+1] == '/' {
				p = lineEnd(src[:lim], p)
			} else if p+1 < lim && src[p+1] == '*' {
				end := strings.Index(src[p+2:lim], "*/")
				if end < 0 {
					return lim, false
				}
				p += end + 3
			}
		}
	}
	return lim, false
}

// esmLexer reads the JavaScript of an ESM block that no import declaration
// accounts for — an export, or a line that continues one — to tell whether it
// is still open at a blank line (an unclosed bracket, block comment, template
// literal or JSX element), where MDX reads the block on past that line, and
// whether a line starts anywhere but at the top level of the code, where an
// import-looking line is not a declaration: in a comment, a template literal
// (export const code = `…` holding an example import) or JSX.
//
// It reads each byte once and knows JSX, so a backtick in an element's text,
// as in export const Key = () => <kbd>`</kbd>, opens no template literal. A
// "<" starts JSX, and a "/" a regular expression, where an expression may
// start (after an operator, an opening bracket or a keyword such as return),
// not after an operand. A quoted string ends at its line, as it must in
// JavaScript; a JSX attribute string may span lines.
type esmLexer struct {
	depth     int          // open "(" and "[" outside JSX text
	contexts  []esmContext // open "{", template literals and JSX, innermost last
	inComment bool         // in a /* block comment */
	quote     byte         // the quote of an open JSX attribute string
	operand   bool         // the last token was an operand: "<" and "/" are operators
}

// esmContext is a construct the esmLexer is inside.
type esmContext uint8

const (
	esmBrace      esmContext = iota // after a "{" in code, a "${" or a JSX "{"
	esmTemplate                     // a template literal's text
	esmTag                          // a JSX opening tag, between "<" and ">"
	esmClosingTag                   // a JSX closing tag
	esmChildren                     // a JSX element's children
)

// operatorWords are the keywords after which an expression starts.
var operatorWords = map[string]bool{
	"return": true, "typeof": true, "case": true, "do": true, "else": true, "in": true, "of": true,
	"new": true, "delete": true, "void": true, "yield": true, "await": true, "instanceof": true,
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

// scan reads src[i:j], which ends at a line end.
func (l *esmLexer) scan(src string, i, j int) {
	for p := i; p < j; p++ {
		if l.inComment {
			end := strings.Index(src[p:j], "*/")
			if end < 0 {
				return
			}
			p += end + 1
			l.inComment = false
			continue
		}
		if l.quote != 0 {
			end := strings.IndexByte(src[p:j], l.quote)
			if end < 0 {
				return
			}
			p += end
			l.quote = 0
			continue
		}
		c := src[p]
		switch ctx, _ := l.top(); ctx {
		case esmTemplate:
			if len(l.contexts) == 0 {
				break // the top level: code
			}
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
		case esmTag, esmClosingTag:
			if len(l.contexts) == 0 {
				break
			}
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
		case esmChildren:
			if len(l.contexts) == 0 {
				break
			}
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
		case c == '(' || c == '[':
			l.depth++
			l.operand = false
		case c == ')' || c == ']':
			if l.depth > 0 {
				l.depth--
			}
			l.operand = true
		case c == '{':
			l.push(esmBrace)
			l.operand = false
		case c == '}':
			if ctx, ok := l.top(); ok && ctx == esmBrace {
				l.pop()
			}
			// Back in a template literal or JSX, or after a block or an
			// object literal: "<" after "}" is taken for an operator.
			l.operand = true
		case c == '"' || c == '\'':
			for p++; p < j && src[p] != c && src[p] != '\n'; p++ {
				if src[p] == '\\' {
					p++
				}
			}
			l.operand = true
		case c == '`':
			l.push(esmTemplate)
		case c == '/' && p+1 < j && src[p+1] == '/':
			return
		case c == '/' && p+1 < j && src[p+1] == '*':
			l.inComment = true
			p++
		case c == '/' && !l.operand:
			p = regexpLiteralEnd(src, p, j) - 1
			l.operand = true
		case c == '<' && !l.operand && p+1 < j && src[p+1] == '>':
			l.push(esmChildren) // a fragment
			p++
		case c == '<' && !l.operand && p+1 < j && jsxNameEnd(src, p+1, j) > p+1:
			l.push(esmTag)
		case c == '_' || c == '$' || c >= utf8.RuneSelf || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9':
			end := identifierEnd(src, p)
			if end == p {
				end = p + 1 // a digit, or a byte no identifier starts with
			}
			for end < j && (src[end] == '.' && end > p && '0' <= src[p] && src[p] <= '9' || '0' <= src[end] && src[end] <= '9') {
				end++
			}
			l.operand = !operatorWords[src[p:end]]
			p = end - 1
		default:
			l.operand = false // an operator or other punctuator
		}
	}
}

// regexpLiteralEnd returns the offset after the regular expression literal
// whose "/" is at i, or j when it does not close on its line.
func regexpLiteralEnd(src string, i, j int) int {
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
				return p
			}
		case '\n':
			return p
		}
	}
	return j
}

// open reports whether the block's JavaScript reads on past a blank line.
func (l *esmLexer) open() bool {
	return l.depth > 0 || len(l.contexts) > 0 || l.inComment || l.quote != 0
}

// atTop reports whether the next byte is at the top level of the code, where
// a declaration may start.
func (l *esmLexer) atTop() bool { return !l.open() }
