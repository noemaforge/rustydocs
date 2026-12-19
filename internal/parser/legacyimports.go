package parser

import (
	"regexp"
	"slices"
	"sort"
	"strings"
)

// legacyImportPattern is the expression v0.9.0 recognized an import with: a
// line that starts, after spaces or tabs, with "import", then a clause, "from"
// and a quoted specifier.
var legacyImportPattern = regexp.MustCompile(
	`(?m)^[ \t]*import[ \t\r\n]+([^;<>]*?)[ \t\r\n]+from[ \t\r\n]*["']([^"']+)["']`)

// legacyIdentifierPattern is the binding name v0.9.0 accepted.
var legacyIdentifierPattern = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

// legacyImport is one import v0.9.0 read: the byte span legacyImportPattern
// matched and the names v0.9.0 bound from it.
type legacyImport struct {
	start, end int
	names      []string
}

// legacyImports returns, in page order, the imports v0.9.0 read on src: every
// match of legacyImportPattern that does not start in a fenced code block and
// does not overlap a Markdown inline code span or an MDX comment, each read
// as v0.9.0 read them (CommonMark fences from the first byte of the page, a
// byte order mark included; backtick runs paired within a paragraph between
// fences, after any frontmatter; "{/*" to "*/}", or to the end of the page,
// outside both). It agrees with v0.9.0's import map on every page of the
// review corpora.
//
// It exists for one reading only: an import line in a JSX tag or expression
// MDX reads on past a blank line, whose close the lexer is unsure of, binds
// what v0.9.0 bound there and nothing more (legacyBound). MDX itself reads no
// import in a tag's text, so binding anything v0.9.0 did not would bind what
// neither reads. Each step is linear in the page; it runs only on a page with
// such a line.
func legacyImports(src string) []legacyImport {
	fences := legacyFences(src)
	body := legacyFrontmatterEnd(src)
	inline := legacyInlineCode(src, fences, body)
	comments := legacyComments(src, fences, inline, body)
	var out []legacyImport
	for _, m := range legacyImportPattern.FindAllStringSubmatchIndex(src, -1) {
		if inSpans(fences, m[0]) || overlapsSorted(inline, m[0], m[1]) || overlapsSorted(comments, m[0], m[1]) {
			continue
		}
		out = append(out, legacyImport{start: m[0], end: m[1], names: legacySymbols(src[m[2]:m[3]])})
	}
	return out
}

// legacyBound keeps of decls, tentative declarations read on lines of src,
// the names v0.9.0 bound from the same import (legacyImports): a declaration
// keeps those of its bindings v0.9.0's match on its line bound, and is
// dropped, read as text, when that leaves none.
func legacyBound(src string, decls []importDeclaration, legacy []legacyImport) []importDeclaration {
	kept := decls[:0]
	for _, d := range decls {
		i := sort.Search(len(legacy), func(i int) bool { return legacy[i].end > d.start })
		if i == len(legacy) || legacy[i].start > d.start || strings.Trim(src[legacy[i].start:d.start], " \t") != "" {
			continue
		}
		var names []string
		for _, name := range d.bindings {
			if slices.Contains(legacy[i].names, name) {
				names = append(names, name)
			}
		}
		if len(names) > 0 {
			d.bindings = names
			kept = append(kept, d)
		}
	}
	return kept
}

// legacyFences returns the fenced code blocks of src, fence lines included,
// as v0.9.0 read them: by CommonMark's rules, from the first byte of the
// page, a byte order mark included.
func legacyFences(src string) [][2]int {
	var (
		spans      [][2]int
		open       bool
		fenceChar  byte
		fenceLen   int
		spanStart  int
		containers []fenceContainer
	)
	for pos := 0; pos < len(src); {
		eol := lineEnd(src, pos)
		next := min(eol+1, len(src))
		line := expandFenceTabs(src[pos:eol])
		if open || len(containers) > 0 {
			var matched int
			line, matched = continuedFenceLine(line, containers)
			if matched < len(containers) {
				if open {
					spans = append(spans, [2]int{spanStart, pos})
				}
				open = false
				containers = containers[:matched]
			}
		}
		if !open {
			var added []fenceContainer
			line, added = openingFenceLine(line)
			containers = append(containers, added...)
		}
		if m := fenceLinePattern.FindStringSubmatch(line); m != nil {
			char, length := m[1][0], len(m[1])
			info := strings.TrimSpace(m[2])
			switch {
			case open:
				if char == fenceChar && length >= fenceLen && info == "" {
					spans = append(spans, [2]int{spanStart, next})
					open = false
				}
			case char == '`' && strings.Contains(info, "`"):
				// Not an opening fence: "`` `x` ``" and friends.
			default:
				open, fenceChar, fenceLen, spanStart = true, char, length, pos
			}
		}
		pos = next
	}
	if open {
		spans = append(spans, [2]int{spanStart, len(src)})
	}
	return spans
}

// legacyFrontmatterEnd is frontmatterByteEnd as v0.9.0 read it: a byte order
// mark before the opening delimiter opened none.
func legacyFrontmatterEnd(src string) int {
	if byteOrderMark(src) != "" {
		return 0
	}
	return frontmatterByteEnd(src)
}

// overlapsSorted reports whether [start, end) overlaps any of the ascending,
// disjoint spans.
func overlapsSorted(spans [][2]int, start, end int) bool {
	i := sort.Search(len(spans), func(i int) bool { return spans[i][1] > start })
	return i < len(spans) && spans[i][0] < end
}

// spanEnd returns the end of the span of the ascending, disjoint spans that
// holds offset, if one does.
func spanEnd(spans [][2]int, offset int) (int, bool) {
	i := sort.Search(len(spans), func(i int) bool { return spans[i][1] > offset })
	if i < len(spans) && spans[i][0] <= offset {
		return spans[i][1], true
	}
	return 0, false
}

// legacyComments returns the MDX comments of src from offset from, as v0.9.0
// read them: each "{/*" outside a fence and an inline code span runs to the
// next "*/}", or to the end of the page.
func legacyComments(src string, fences, inline [][2]int, from int) [][2]int {
	var spans [][2]int
	for pos := from; pos < len(src); {
		k := strings.Index(src[pos:], "{/*")
		if k < 0 {
			break
		}
		k += pos
		if end, ok := spanEnd(fences, k); ok {
			pos = end
			continue
		}
		if end, ok := spanEnd(inline, k); ok {
			pos = end
			continue
		}
		end := len(src)
		if c := strings.Index(src[k+len("{/*"):], "*/}"); c >= 0 {
			end = k + len("{/*") + c + len("*/}")
		}
		spans = append(spans, [2]int{k, end})
		pos = end
	}
	return spans
}

// legacyInlineCode returns the Markdown inline code spans of src from offset
// from, as v0.9.0 read them: backtick runs are paired within each paragraph
// of each stretch between fences.
func legacyInlineCode(src string, fences [][2]int, from int) [][2]int {
	var spans [][2]int
	cursor := from
	for _, fence := range fences {
		if fence[1] <= cursor {
			continue
		}
		if fence[0] > cursor {
			spans = append(spans, legacyBacktickSpans(src, cursor, fence[0])...)
		}
		cursor = fence[1]
	}
	if cursor < len(src) {
		spans = append(spans, legacyBacktickSpans(src, cursor, len(src))...)
	}
	return spans
}

// legacyBacktickSpans pairs the backtick runs of src[start:end] paragraph by
// paragraph; a line of spaces, tabs and carriage returns ends a paragraph.
func legacyBacktickSpans(src string, start, end int) [][2]int {
	var spans [][2]int
	paragraph := start
	for pos := start; pos < end; {
		eol, next := end, end
		if nl := strings.IndexByte(src[pos:end], '\n'); nl >= 0 {
			eol, next = pos+nl, pos+nl+1
		}
		if strings.Trim(src[pos:eol], " \t\r") == "" {
			spans = append(spans, legacyParagraphSpans(src, paragraph, pos)...)
			paragraph = next
		}
		pos = next
	}
	return append(spans, legacyParagraphSpans(src, paragraph, end)...)
}

// legacyParagraphSpans pairs the backtick runs of one paragraph: a run opens
// a span closed by the next run of the same length; a backslash before a run
// escapes its first backtick outside a span.
func legacyParagraphSpans(src string, start, end int) [][2]int {
	type run struct {
		start, end int
		escaped    bool
	}
	var runs []run
	for pos := start; pos < end; {
		if src[pos] != '`' {
			pos++
			continue
		}
		e := pos + 1
		for e < end && src[e] == '`' {
			e++
		}
		backslashes := 0
		for i := pos - 1; i >= start && src[i] == '\\'; i-- {
			backslashes++
		}
		runs = append(runs, run{start: pos, end: e, escaped: backslashes%2 == 1})
		pos = e
	}
	closing := make([]int, len(runs))
	lastByLength := make(map[int]int, len(runs))
	for i := len(runs) - 1; i >= 0; i-- {
		length := runs[i].end - runs[i].start
		if runs[i].escaped {
			length--
		}
		closing[i] = -1
		if length > 0 {
			if next, ok := lastByLength[length]; ok {
				closing[i] = next
			}
		}
		lastByLength[runs[i].end-runs[i].start] = i
	}
	var spans [][2]int
	for i := 0; i < len(runs); {
		c := closing[i]
		if c < 0 {
			i++
			continue
		}
		s := runs[i].start
		if runs[i].escaped {
			s++
		}
		spans = append(spans, [2]int{s, runs[c].end})
		i = c + 1
	}
	return spans
}

// legacySymbols returns the names v0.9.0 read from an import clause: the
// named specifiers between its braces, then the default or namespace binding
// outside them, each "Name", "A as B" or "* as NS" with an ASCII identifier.
func legacySymbols(clause string) []string {
	var names []string
	rest := clause
	if i := strings.Index(clause, "{"); i >= 0 {
		if j := strings.LastIndex(clause, "}"); j > i {
			for _, spec := range strings.Split(clause[i+1:j], ",") {
				if s := legacyBinding(spec); s != "" {
					names = append(names, s)
				}
			}
			rest = clause[:i] + clause[j+1:]
		}
	}
	for _, spec := range strings.Split(rest, ",") {
		if s := legacyBinding(spec); s != "" {
			names = append(names, s)
		}
	}
	return names
}

// legacyBinding returns the name one specifier binds, as v0.9.0 read it, or
// "".
func legacyBinding(spec string) string {
	fields := strings.Fields(spec)
	switch {
	case len(fields) == 1:
	case len(fields) == 3 && fields[1] == "as":
	default:
		return ""
	}
	name := fields[len(fields)-1]
	if !legacyIdentifierPattern.MatchString(name) {
		return ""
	}
	return name
}
