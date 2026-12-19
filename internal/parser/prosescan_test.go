package parser

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

// referenceInlineCodeSpans and referenceMDXCommentSpans are the span readers
// proseScanner replaced, kept as the specification of its pairing: they
// computed every span of the page up front, rescanning the span lists at
// every byte.
func referenceInlineCodeSpans(content string, fences [][2]int, start int) [][2]int {
	var spans [][2]int
	cursor := start
	pair := func(start, end int) {
		paragraphStart := start
		for pos := start; pos < end; {
			lineEnd, nextLine := end, end
			if newline := strings.IndexByte(content[pos:end], '\n'); newline >= 0 {
				lineEnd = pos + newline
				nextLine = lineEnd + 1
			}
			if strings.Trim(content[pos:lineEnd], " \t\r") == "" {
				spans = append(spans, referencePairParagraph(content, paragraphStart, pos)...)
				paragraphStart = nextLine
			}
			pos = nextLine
		}
		spans = append(spans, referencePairParagraph(content, paragraphStart, end)...)
	}
	for _, fence := range fences {
		if fence[1] <= cursor {
			continue
		}
		if fence[0] > cursor {
			pair(cursor, fence[0])
		}
		cursor = fence[1]
	}
	if cursor < len(content) {
		pair(cursor, len(content))
	}
	return spans
}

func referencePairParagraph(content string, start, end int) [][2]int {
	var runs []backtickRun
	for pos := start; pos < end; {
		if content[pos] != '`' {
			pos++
			continue
		}
		runEnd := pos + 1
		for runEnd < end && content[runEnd] == '`' {
			runEnd++
		}
		backslashes := 0
		for i := pos - 1; i >= start && content[i] == '\\'; i-- {
			backslashes++
		}
		runs = append(runs, backtickRun{start: pos, end: runEnd, escapedFirst: backslashes%2 == 1})
		pos = runEnd
	}
	next := make([]int, len(runs))
	lastByLength := map[int]int{}
	for i := len(runs) - 1; i >= 0; i-- {
		opening := runs[i].end - runs[i].start
		if runs[i].escapedFirst {
			opening--
		}
		next[i] = -1
		if opening > 0 {
			if n, ok := lastByLength[opening]; ok {
				next[i] = n
			}
		}
		lastByLength[runs[i].end-runs[i].start] = i
	}
	var spans [][2]int
	for i := 0; i < len(runs); {
		if next[i] < 0 {
			i++
			continue
		}
		s := runs[i].start
		if runs[i].escapedFirst {
			s++
		}
		spans = append(spans, [2]int{s, runs[next[i]].end})
		i = next[i] + 1
	}
	return spans
}

func referenceMDXCommentSpans(content string, fences, inlineCode [][2]int, start int) [][2]int {
	endOf := func(spans [][2]int, offset int) (int, bool) {
		for _, s := range spans {
			if offset >= s[0] && offset < s[1] {
				return s[1], true
			}
		}
		return 0, false
	}
	var spans [][2]int
	for pos := start; pos < len(content); {
		if end, ok := endOf(fences, pos); ok {
			pos = end
			continue
		}
		if end, ok := endOf(inlineCode, pos); ok {
			pos = end
			continue
		}
		if !strings.HasPrefix(content[pos:], "{/*") {
			pos++
			continue
		}
		end := len(content)
		if i := strings.Index(content[pos+3:], "*/}"); i >= 0 {
			end = pos + 3 + i + 3
		}
		spans = append(spans, [2]int{pos, end})
		pos = end
	}
	return spans
}

// randomProsePage builds a page from the pieces span pairing and import
// recognition are sensitive to. Import lines carry no backtick or "{/*", so
// a recognized declaration opens no span and the reference's answers apply.
func randomProsePage(r *rand.Rand) string {
	pieces := []string{
		"`", "``", "\\`", "\\\\`", "{/*", "*/}", "*/", "\n", "\n\n", " \t\n", "text ", "é ",
		"\n```mdx\n", "\n~~~\n", "\n```\n", "---\n", "+++\n", "\n> ```\n", "\n- ```\n",
		"\nimport A from '/snippets/a.mdx'\n", "\nimport '/snippets/s.css'; import B from './b.mdx'\n",
		"\nimport {\n  C,\n} from './c.mdx' /* c\n */\n", "\n  import D from \"./d.mdx\" // d\n",
	}
	var b strings.Builder
	for n := r.Intn(40); n >= 0; n-- {
		b.WriteString(pieces[r.Intn(len(pieces))])
	}
	return b.String()
}

// TestProseScanner_MatchesReferencePairing checks the linear scanner against
// the reference readers on random pages: the same inline code and MDX comment
// spans, and, where no declaration holds a delimiter, the same declarations
// as hiding every one whose statement overlaps a span.
func TestProseScanner_MatchesReferencePairing(t *testing.T) {
	r := rand.New(rand.NewSource(68))
	for i := 0; i < 5000; i++ {
		src := randomProsePage(r)
		fences := fencedSpans(src)
		body := frontmatterByteEnd(src)
		wantCode := referenceInlineCodeSpans(src, fences, body)
		wantComments := referenceMDXCommentSpans(src, fences, wantCode, body)
		gotCode, gotComments := proseSpans(src)
		if !reflect.DeepEqual(gotCode, wantCode) || !reflect.DeepEqual(gotComments, wantComments) {
			t.Fatalf("page %q:\n code %v, want %v\n comments %v, want %v", src, gotCode, wantCode, gotComments, wantComments)
		}

		var want []declView
		text := &jsText{src: src}
		for pos := body; pos < len(src); {
			next := lineEndAfter(src, pos)
			start := pos
			for start < len(src) && (src[start] == ' ' || src[start] == '\t') {
				start++
			}
			if decls, ok := importLine(text, start); ok && !inSpans(fences, start) {
				hidden := false
				for _, spans := range [][][2]int{wantCode, wantComments} {
					for _, s := range spans {
						hidden = hidden || s[0] < decls[0].coreEnd && decls[0].start < s[1]
					}
				}
				if !hidden {
					line := 1 + strings.Count(src[:start], "\n")
					for _, d := range decls {
						want = append(want, declView{line, line + strings.Count(src[d.start:d.end], "\n"), d.bindings, d.specifier})
					}
					next = lineEndAfter(src, decls[len(decls)-1].end)
				}
			}
			pos = next
		}
		if got := viewDecls(importDeclarations(src)); !reflect.DeepEqual(got, want) {
			t.Fatalf("page %q:\n declarations %+v\n want %+v", src, got, want)
		}
	}
}
