package parser

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/config"
)

// TestImportDeclarations_AgreeWithMDX checks the recognizer against MDX
// itself. testdata/mdx-esm-oracle/pages.json holds pages @mdx-js/mdx 3.1.1
// compiles, each with the import declarations MDX read (line, specifier,
// bindings): hand-written probes of where MDX starts ESM, random pages from
// gen.py (seed 1000, 1600 pages, the first 450 that compile) — paragraph
// continuation, indentation, containers, JSX and expression lines, MDX
// comments holding backticks and fences, frontmatter, tabs and other
// whitespace after the keyword, exports, and multi-line declarations — and
// from gen-blocks.py (seed 7, 1500 pages): ESM blocks running into Markdown,
// JSX or code, statement sequences, duplicate and undeclared names, and CRLF
// pages; esm-shapes (mkc5.py) and review4 hold exports a token lexer easily
// misreads: keywords as property names (x.default, obj?.from === true) and
// declared names (export const from), "export * as ns" taking "from" on the
// next line, backslash-continued strings, a regular expression after
// "if (…)", JSX text with quotes, async, class and function bodies, and blank
// lines inside an export; jsx-text holds JSX whose text and attributes
// hold URLs, "//", "/*", quotes, backticks and "}", in expressions over
// lines and blank lines, before fenced lines ending in "}" (the review's
// repros, and the gen-jsx.py pages, seeds 1 to 3, on which f56608c lost an
// import or a heading), with the lines of the ATX headings MDX read, each of
// which must start a section. It also holds pages whose ESM MDX rejects, or that export two
// defaults ("compiles": false; from gen.py seed 1001, gen-blocks.py and the
// review's repros), on which nothing may be bound. oracle.mjs produced the
// answers, with frontmatter blanked as remark-frontmatter consumes it;
// mkfixture.py chose the pages. review6 holds JSX tags and expressions that
// run past a blank line holding imports, exports and fence lines, ones the
// lexer reads an uncertain close of, and a page before and after a blank line
// is added in its body (round 6's repros, answered by the same oracle).
// review7 holds tags and expressions whose "}" a "/" follows, before and past
// a blank line, with imports, duplicates, prose and fence lines in and after
// them (round 7's repros on which rustydocs reads what MDX reads; those where
// a tentative import binds as v0.9.0 bound it are pinned in mdxread_test.go).
func TestImportDeclarations_AgreeWithMDX(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "mdx-esm-oracle", "pages.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pages []struct {
		Name     string `json:"name"`
		Page     string `json:"page"`
		Compiles *bool  `json:"compiles"`
		Headings []int  `json:"headings"`
		Imports  []struct {
			Line      int      `json:"line"`
			EndLine   int      `json:"end_line"`
			Specifier string   `json:"specifier"`
			Bindings  []string `json:"bindings"`
		} `json:"imports"`
	}
	if err := json.Unmarshal(data, &pages); err != nil {
		t.Fatal(err)
	}
	if len(pages) < 1000 {
		t.Fatalf("oracle holds %d pages, want at least 1000", len(pages))
	}
	rp := mustImportMapRP(t)
	rejected, crlf, headed := 0, 0, 0
	for _, p := range pages {
		// Every caller reads a page with "\n" line endings, as MDX does.
		page := strings.ReplaceAll(p.Page, "\r\n", "\n")
		if page != p.Page {
			crlf++
		}
		if p.Compiles != nil && !*p.Compiles {
			// MDX rejects the page's ESM: nothing on it may be bound.
			rejected++
			if got := importDeclarations(page); len(got) != 0 {
				t.Errorf("%s: importDeclarations(%q) = %+v, want none: MDX does not compile the page", p.Name, p.Page, viewDecls(got))
			}
			continue
		}
		// MDX's declaration ends at its semicolon or specifier; the lines of
		// a comment after it are still ESM, which rustydocs masks as the
		// declaration's, so its end is compared as at least MDX's.
		var want []declView
		for _, d := range p.Imports {
			bindings := d.Bindings
			if len(bindings) == 0 {
				bindings = nil
			}
			want = append(want, declView{d.Line, d.Line, bindings, d.Specifier})
		}
		got := viewDecls(importDeclarations(page))
		var short []int
		for i := range got {
			if i < len(p.Imports) && got[i].endLine < p.Imports[i].EndLine {
				short = append(short, got[i].startLine)
			}
			got[i].endLine = got[i].startLine
		}
		if !reflect.DeepEqual(got, want) || short != nil {
			t.Errorf("%s: importDeclarations(%q)\n got %+v\nwant %+v (MDX; ending early at %v)", p.Name, p.Page, got, want, short)
		}
		if p.Headings == nil {
			continue
		}
		headed++
		var heads []int
		for _, c := range ParseChunks(page, nil, false, rp) {
			if c.IsHeader {
				heads = append(heads, c.StartLine)
			}
		}
		if !slices.Equal(heads, p.Headings) {
			t.Errorf("%s: sections start at %v, want MDX's headings %v: %q", p.Name, heads, p.Headings, p.Page)
		}
	}
	if headed < 100 {
		t.Errorf("oracle holds %d pages with headings, want at least 100", headed)
	}
	if rejected < 100 || crlf < 100 {
		t.Errorf("oracle holds %d pages MDX rejects and %d CRLF pages, want at least 100 of each", rejected, crlf)
	}
}

// TestImportDeclarations_WhereMDXReadsESM pins, case by case, where MDX
// starts an ESM block: at column one with "import " (a space), where the line
// before leaves nothing to continue. Each answer is @mdx-js/mdx 3.1.1's. An
// import line MDX reads as text binds nothing, so it cannot fold a snippet's
// date into a section.
func TestImportDeclarations_WhereMDXReadsESM(t *testing.T) {
	const imp = "import A from './a.mdx'\n"
	for _, tc := range []struct {
		name   string
		before string
		want   bool
	}{
		{"page start", "", true},
		{"after a blank line", "Text.\n\n", true},
		{"after a heading", "# Title\n", true},
		{"after a setext heading", "Title\n---\n", true},
		{"after a thematic break", "***\n", true},
		{"after a fence", "```\nx\n```\n", true},
		{"after an MDX comment line", "{/* note */}\n", true},
		{"after a multi-line MDX comment", "{/*\nnote\n*/}\n", true},
		{"after a JSX line", "<Note>\ntext\n</Note>\n", true},
		{"after a multi-line JSX tag", "<Card\n  title=\"x\"\n/>\n", true},
		{"after tags and an expression", "<A />{1}\n", true},
		{"after an empty block quote line", "> quote\n>\n", true},
		{"after an empty list item", "- item\n-\n", true},
		{"after a list item's heading", "- # Heading\n", true},
		{"after a list", "- item\n\n", true},

		{"continuing a paragraph", "Some text\n", false},
		{"continuing a paragraph with inline JSX", "<A /> text\n", false},
		{"continuing a paragraph after a comment", "{/* a */} text\n", false},
		{"two expressions are text", "{/* a */}{/* b */}\n", false},
		{"lazily continuing a block quote", "> quote\n", false},
		{"lazily continuing a list item", "- item\n", false},
		{"after a link reference definition", "[x]: /url\n", false},
		{"after a lazy underline", "> quote\n===\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := len(importDeclarations(tc.before+imp)) == 1
			if got != tc.want {
				t.Errorf("importDeclarations(%q) recognized %v, want %v", tc.before+imp, got, tc.want)
			}
		})
	}
	for _, tc := range []struct{ name, content string }{
		{"indented", "  import A from './a.mdx'\n"},
		{"indented four spaces", "    import A from './a.mdx'\n"},
		{"tab-indented", "\timport A from './a.mdx'\n"},
		{"tab after the keyword", "import\tA from './a.mdx'\n"},
		{"newline after the keyword", "import\nA from './a.mdx'\n"},
		{"in a block quote", "> import A from './a.mdx'\n"},
		{"in a list item", "- import A from './a.mdx'\n"},
		{"indented in a list item", "- item\n\n  import A from './a.mdx'\n"},
		{"indented in JSX", "<Note>\n  import A from './a.mdx'\n</Note>\n"},
		{"in a fence indented four spaces", "    ```\nimport A from './a.mdx'\n    ```\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := importDeclarations(tc.content); len(got) != 0 {
				t.Errorf("importDeclarations(%q) = %+v, want none", tc.content, viewDecls(got))
			}
		})
	}
	// Within a block, JavaScript reads the lines: any indent and whitespace.
	for _, content := range []string{
		"import B from './b.mdx'\n  import A from './a.mdx'\n",
		"import B from './b.mdx'\nimport\tA from './a.mdx'\n",
		"import B from './b.mdx'\nimport\nA from './a.mdx'\n",
		"export const x = 1\n  import A from './a.mdx'\n",
		"export const meta = {\n  a: 1,\n\n  b: 2,\n}\nimport A from './a.mdx'\n",
		"export const Kbd = () => <kbd>`</kbd>\nimport A from './a.mdx'\n",
		"export const re = /`/g\nimport A from './a.mdx'\n",
		"export const n = 1 < 2 ? 3 : 4\nimport A from './a.mdx'\n",
		"export const t = `${`x`}` + '`'\nimport A from './a.mdx'\n",
		"export const L = () => <>\n  <b title=\"`\">{`${1}`}</b>\n</>\nimport A from './a.mdx'\n",
		// A fence-like line in JavaScript or a JSX tag opens no fence.
		"export const code = `\n~~~js\nx\n~~~\n`\nimport A from './a.mdx'\n",
		"export const open = `\n~~~\n`\n\nimport A from './a.mdx'\n",
		"<Card code=\"\n```\n\" />\n\nimport A from './a.mdx'\n",
		"<Card x={`\n~~~\n`} />\nimport A from './a.mdx'\n",
	} {
		if got := importDeclarations(content); len(got) == 0 || !reflect.DeepEqual(got[len(got)-1].bindings, []string{"A"}) {
			t.Errorf("importDeclarations(%q) = %+v, want A last", content, viewDecls(got))
		}
	}
	// A comment, a template literal or JSX in the block is not code; a
	// backtick in JSX text or a regular expression opens no template.
	for _, content := range []string{
		"import B from './b.mdx'\n/*\nimport A from './a.mdx'\n*/\n",
		"import B from './b.mdx'\n// import A from './a.mdx'\n",
		"import B from './b.mdx'\nexport const code = `\nimport A from './a.mdx'\n`\n",
		"import B from './b.mdx'\nexport const code = `\n<Note>\n\nimport A from './a.mdx'\n`\n",
		"import B from './b.mdx'\nexport const y = 2 > quote `\nmore text\n\nimport A from './a.mdx' // `\n",
		"import B from './b.mdx'\nexport const C = () => (\n  <div>\n\nimport A from './a.mdx'\n  </div>\n)\n",
	} {
		if got := viewDecls(importDeclarations(content)); len(got) != 1 {
			t.Errorf("importDeclarations(%q) = %+v, want B alone", content, got)
		}
	}
}

// TestImportMap_BacktickInMDXComment is the regression test for a backtick in
// an MDX comment pairing, as inline code, with one in the next import's line
// comment: the import was hidden, so <A /> was skipped and a missing target
// was never counted unresolved (#68). MDX reads the comment line, then the
// import.
func TestImportMap_BacktickInMDXComment(t *testing.T) {
	ir := newImportRepo(t)
	page := ir.page("guides/backtick-comment.mdx", "{/* the ` key */}\n"+
		"import A from \"/snippets/missing.mdx\"\n"+
		"import B from \"/snippets/shared.mdx\" // `\n\n# Title\n\n<A /> <B />")
	if _, res := ResolveReusable("A", page, ir.rp); res != ResolutionUnresolved {
		t.Errorf("A = %v, want unresolved: a content import naming no file is a broken include", res)
	}
	if info, res := ResolveReusable("B", page, ir.rp); res != ResolutionResolved || !info.LastModified.Equal(ir.snippetDate) {
		t.Errorf("B = %v (%+v), want resolved to the shared snippet", res, info)
	}

	content := "{/* TODO: the ` key */}\nimport A from \"/snippets/a.mdx\" // or `\n\n# Title\n\n<A />"
	if got, want := viewChunks(ParseChunks(content, blameEveryLine(content, time.Now(), nil), false, mustImportMapRP(t))), []chunkView{{"(preamble)", 1, 3}, {"Title", 4, 6}}; !reflect.DeepEqual(got, want) {
		t.Errorf("sections = %+v, want %+v: the import is masked, the comment stays preamble text", got, want)
	}
}

// TestFencedSpans_FrontmatterAndMDXComments is the regression test for fences
// read where none can open. A fence-like line in a YAML block scalar opened a
// fence that masked the closing delimiter and every heading after it, so the
// page became one "(no header)" section; under an import map it also hid the
// imports. In an MDX comment, an unclosed fence masked the rest of the page.
func TestFencedSpans_FrontmatterAndMDXComments(t *testing.T) {
	frontmatter := "---\ntitle: Setup\ndescription: |\n  Run this:\n  ```bash\n  make\n---\n"
	page := frontmatter + "\n# Install\n\nText.\n\n## Configure\n\nMore."
	want := []chunkView{{"Install", 9, 12}, {"Configure", 13, 15}}
	for _, rp := range []*ReusablePatterns{nil, mustImportMapRP(t)} {
		if got := viewChunks(ParseChunks(page, blameEveryLine(page, time.Now(), nil), false, rp)); !reflect.DeepEqual(got, want) {
			t.Errorf("import map %v: sections = %+v, want %+v", rp != nil, got, want)
		}
		if got := LeadLines(page, rp != nil); got != 8 {
			t.Errorf("import map %v: LeadLines = %d, want 8", rp != nil, got)
		}
	}
	if got := fencedSpans(page); len(got) != 0 {
		t.Errorf("fencedSpans = %v, want none", got)
	}

	for _, content := range []string{
		frontmatter + "\nimport A from '/snippets/a.mdx'\n\n# Install\n\n<A />\n",
		"{/*\n  ```js\n  old example\n*/}\n\nimport A from '/snippets/a.mdx'\n\n# Install\n\n<A />\n",
		"{/* ```\n*/ }\nimport A from '/snippets/a.mdx'\n",
	} {
		if got := importDeclarations(content); len(got) != 1 || !reflect.DeepEqual(got[0].bindings, []string{"A"}) {
			t.Errorf("importDeclarations(%q) = %+v, want A", content, viewDecls(got))
		}
	}

	// Only where MDX comments are read: a CommonMark page keeps its fence.
	comment := "{/*\n```js\n*/}\n\n# Install\n"
	if got := fencedSpans(comment); len(got) != 1 {
		t.Errorf("fencedSpans(%q) = %v, want the fence", comment, got)
	}
	if got := fencedSpansFor(comment, fenceRules{mdxComments: true}); len(got) != 0 {
		t.Errorf("fencedSpansFor(%q, MDX) = %v, want none", comment, got)
	}
	want = []chunkView{{"(preamble)", 1, 4}, {"Install", 5, 6}}
	if got := viewChunks(ParseChunks(comment, blameEveryLine(comment, time.Now(), nil), false, mustImportMapRP(t))); !reflect.DeepEqual(got, want) {
		t.Errorf("sections = %+v, want %+v", got, want)
	}
	// A reference after the comment is captured.
	rp := mustImportMapRP(t)
	rp.capabilities.SkipFencedCaptures = true
	if got := FindReusables("{/*\n```js\n*/}\n<Shared />\n", rp); !reflect.DeepEqual(got, []string{"Shared"}) {
		t.Errorf("FindReusables = %v, want [Shared]", got)
	}
}

// TestFrontmatterAgreement checks that frontmatterByteEnd and section
// parsing read the same block, and that fence and import masking never touch
// it, so frontmatterLines reads the same count on the masked text.
func TestFrontmatterAgreement(t *testing.T) {
	r := rand.New(rand.NewSource(103))
	pieces := []string{"---", "+++", "--- ", "\ufeff---", "```", "  ```bash", "~~~", "{/*", "*/}", "import A from './a.mdx'",
		"# H", "title: x", "", "\r", " \t"}
	for i := 0; i < 20000; i++ {
		var lines []string
		for n := r.Intn(10); n >= 0; n-- {
			lines = append(lines, pieces[r.Intn(len(pieces))])
		}
		src := strings.Join(lines, "\n")
		normalized := strings.ReplaceAll(src, "\r\n", "\n")
		count := frontmatterLines(pageLines(normalized))
		wantEnd := 0
		if count > 0 {
			wantEnd = len(strings.Join(strings.SplitAfter(normalized, "\n")[:count], ""))
		}
		if got := frontmatterByteEnd(normalized); got != wantEnd {
			t.Fatalf("frontmatterByteEnd(%q) = %d, want %d (%d lines)", normalized, got, wantEnd, count)
		}
		if got := frontmatterByteEnd(src); count > 0 && got != len(strings.Join(strings.SplitAfter(src, "\n")[:count], "")) {
			t.Fatalf("frontmatterByteEnd(%q) = %d on CRLF text, want the end of line %d", src, got, count)
		}
		for _, mdx := range []bool{false, true} {
			masked, _ := maskImportDeclarations(maskFencedLines(normalized, fenceRules{mdxComments: mdx}), importDeclarations(normalized))
			if got := frontmatterLines(pageLines(masked)); got != count {
				t.Fatalf("masked %q: frontmatterLines = %d, want %d", normalized, got, count)
			}
		}
	}
}

// TestImportDeclarations_LinearAllocation is the regression test for an
// import line ending in an export, which copied the rest of the page for each
// declaration: time and memory quadratic in the page. Allocation is measured,
// not time, so the test is deterministic: four times the lines must cost
// about four times the bytes.
func TestImportDeclarations_LinearAllocation(t *testing.T) {
	for _, line := range []string{
		"import A from './a.mdx'; export const x = 1\n",
		"import A from './a.mdx'\n",
		"<Card title=\"x\" />\nimport A from './a.mdx'\n",
		"{/* a ` b */}\nimport A from './a.mdx' // `\n",
		"export const C = () => <p title=\"`\">`{`${1}`}</p>\nimport A from './a.mdx'\n",
		"export const code = `\n~~~\n`\n",
	} {
		allocated := func(n int) uint64 {
			src := strings.Repeat(line, n)
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			importDeclarations(src)
			runtime.ReadMemStats(&after)
			return after.TotalAlloc - before.TotalAlloc
		}
		small, large := allocated(4000), allocated(16000)
		if large > 8*small {
			t.Errorf("%q: %d lines allocate %d bytes, %d lines %d bytes: not linear", line, 4000, small, 16000, large)
		}
	}
}

func mustImportMapRP(t *testing.T) *ReusablePatterns {
	t.Helper()
	rp, err := NewReusablePatternsFor(ReusableConfig{Patterns: mintlifyPatternStrings, Resolver: config.ResolverPath, ImportMap: true})
	if err != nil {
		t.Fatal(err)
	}
	return rp
}

// TestMDXFlowEnd pins how a line of JSX tags and expressions is read: a flow
// line leaves the next line free to start ESM, and what a multi-line tag or
// expression holds is never read as a line of its own.
func TestMDXFlowEnd(t *testing.T) {
	for _, tc := range []struct {
		src  string
		flow bool
		end  int // -1: the source's length
	}{
		{"<A.b.c />", true, -1},
		{"<svg:rect />", true, -1},
		{"</A>", true, -1},
		{"<></>", true, -1},
		{"<A {...props} />", true, -1},
		{"<A b={1} c='x' d e:f=\"g\" />", true, -1},
		{"<A\n  b=\"x\ny\"\n/>", true, -1},
		{"<A b={{ c: '}' }} /> {/* note */}", true, -1},
		{"{`${'}'}`} <A />", true, -1},
		{"<A /> text", false, 6},
		{"{1}{2}", false, 3},
		{"<A b=c />", false, 5},
		{"< A />", false, 1},
		{"</A b>", false, 4},
		{"<A / x>", false, 5},
		{"<A b: />", false, 6},
		{"<A b=", false, 5},
		{"<A b=\"x", false, 7},
		{"<A b={1", false, 7},
		{"{/* open", false, 8},
		{"{ a", false, 3},
		// JSX in an expression is read as JSX: "//", "/*", quotes and
		// backticks in its text are text, so they hide no "}".
		{"{true && <a href=\"https://x\">https://x</a>}", true, -1},
		{"{<kbd>`</kbd>}", true, -1},
		{"{a && <p>it's /* not \"a comment</p>}", true, -1},
		{"{<>see https://x</>}", true, -1},
		{"<A b={<>see https://x</>} />", true, -1},
		{"{cond && (\n  <p>a // b</p>\n)}", true, -1},
		{"{a // c\n}", true, -1},
		{"{/* a */ x}", true, -1},
		// What the lexer cannot read for sure ends no expression: an
		// unclosed string, a "/" after a "}".
		{"{\"it's}", false, 7},
		{"{ {} / 2 }", false, 10},
		// Nothing but whitespace may follow on the line.
		{"<A />\ntext", true, 5},
	} {
		_, end, flow := mdxFlowEnd(tc.src, 0, len(tc.src), nil)
		want := tc.end
		if want < 0 {
			want = len(tc.src)
		}
		if flow != tc.flow || end != want {
			t.Errorf("mdxFlowEnd(%q) = %d, %v; want %d, %v", tc.src, end, flow, want, tc.flow)
		}
	}
}

// flowScalingCases are adversarial pages for reading MDX: deeply nested
// containers, which once cost time quadratic in the nesting, long setext and
// definition runs, long JSX attribute lists and template literals, unclosed
// expressions and tags, and many short lines. page returns one about n bytes
// or lines long.
var flowScalingCases = []struct {
	name string
	page func(n int) string
}{
	{"nested list", func(n int) string { return strings.Repeat("- ", n) + "x\n" }},
	{"nested star list", func(n int) string { return strings.Repeat("* ", n) + "x\n" }},
	{"nested ordered list", func(n int) string { return strings.Repeat("1. ", n) + "x\n" }},
	{"nested quote", func(n int) string { return strings.Repeat("> ", n) + "x\n" }},
	{"quotes in lists", func(n int) string { return strings.Repeat("> - ", n/2) + "x\n" }},
	{"nested list then import", func(n int) string { return strings.Repeat("- ", n) + "x\n\nimport A from './a.mdx'\n" }},
	{"many nested lists", func(n int) string { return strings.Repeat("- a\n  - b\n    > c\n", n/8) }},
	{"setext", func(n int) string { return strings.Repeat("text\n---\n", n/8) }},
	{"long setext paragraph", func(n int) string { return strings.Repeat("text\n", n/5) + "===\n" }},
	{"definitions", func(n int) string { return strings.Repeat("[a]: /u\n", n/8) }},
	{"long JSX attributes", func(n int) string {
		return "<A " + strings.Repeat("b=\"c\" ", n/6) + "/>\nimport A from './a.mdx'\n"
	}},
	{"unclosed JSX strings", func(n int) string { return strings.Repeat("<A b=\"x />\n", n/10) }},
	{"open braces", func(n int) string { return strings.Repeat("{\n", n/2) }},
	{"open braces with text", func(n int) string { return strings.Repeat("{ a\n\nb }\n", n/8) }},
	{"escaped quotes in an expression", func(n int) string { return "{" + strings.Repeat("\\'", n/2) + "\n" }},
	{"strings in an expression", func(n int) string { return "{" + strings.Repeat("'a' ", n/4) + "\n" }},
	{"keyword properties in an export", func(n int) string {
		return "export const a = x" + strings.Repeat(".default", n/8) + "\n\nimport A from './a.mdx'\n"
	}},
	{"deep braces in an export", func(n int) string {
		return "export const a = " + strings.Repeat("{", n) + "\n\nimport A from './a.mdx'\n"
	}},
	{"long template literal", func(n int) string {
		return "export const a = `" + strings.Repeat("x\n", n/2) + "`\nimport A from './a.mdx'\n"
	}},
	{"JSX children in an export", func(n int) string { return "export const X = () => " + strings.Repeat("<a>", n/3) + "\n" }},
	{"tags on a line", func(n int) string { return strings.Repeat("<a>", n/3) + "\n" }},
	{"comments", func(n int) string { return strings.Repeat("{/* a */ x\n", n/11) }},
	{"fences in comments", func(n int) string { return strings.Repeat("{/*\n```\n*/}\n", n/11) }},
	{"open import comments", func(n int) string { return strings.Repeat("import A from './a.mdx' /*\n", n/27) }},
	{"imports", func(n int) string { return strings.Repeat("import A from './a.mdx'\n", n/24) }},
	{"headings and imports", func(n int) string { return strings.Repeat("# h\nimport A from './a.mdx'\n", n/28) }},
	// An export of a name nothing declares reads the block on past each
	// blank line; judging its names once rebuilt them at every one.
	{"undeclared export then imports", func(n int) string {
		var b strings.Builder
		b.WriteString("export { zz }\n")
		for i := range n / 24 {
			fmt.Fprintf(&b, "\nimport a%d from 'x'\n", i)
		}
		return b.String()
	}},
	{"undeclared export then exports", func(n int) string {
		var b strings.Builder
		b.WriteString("export { zz }\n")
		for i := range n / 24 {
			fmt.Fprintf(&b, "\nexport const a%d = 1\n", i)
		}
		return b.String()
	}},
	{"re-exports read on", func(n int) string { return strings.Repeat("export { a }\n\nfrom './m.js'\n\n", n/28) }},
	{"JSX URLs in expressions", func(n int) string {
		return strings.Repeat("{true && <a href=\"https://x\">https://x</a>}\n\n", n/48)
	}},
	{"open braces over blank lines", func(n int) string { return strings.Repeat("{\n\n", n/3) }},
	{"nested braces over blank lines", func(n int) string { return strings.Repeat("{\n\n", n/5) + strings.Repeat("}\n", n/5) }},
	{"tags over blank lines", func(n int) string { return strings.Repeat("<a\n\n", n/4) }},
	{"open attribute expressions", func(n int) string { return strings.Repeat("<a b={\n", n/7) }},
	{"deep attribute expressions", func(n int) string {
		return strings.Repeat("<a b={\n\n", n/10) + strings.Repeat("}\n", n/10) + "/>\n"
	}},
	{"comments over blank lines", func(n int) string { return strings.Repeat("{/*\n\n*/}\n", n/9) }},
	{"open comments after tags", func(n int) string { return strings.Repeat("<A /> {/*\n\n", n/11) }},
	{"expressions after comments", func(n int) string { return strings.Repeat("{/* a */\n\n", n/10) }},
	{"expressions in one comment", func(n int) string {
		return strings.Repeat("{/*\n\n", n/10) + "*/" + strings.Repeat("\n", n/2) + "x\n"
	}},
	// Imports in expressions read on past a blank line to an uncertain
	// close are each read on their own (tentativeImports).
	{"imports in uncertain expressions", func(n int) string {
		return strings.Repeat("{[{}\n/ 1,\n\nimport A from './a.mdx'\n]}\nimport B from './b.mdx'\n", n/60)
	}},
	{"long import in an uncertain expression", func(n int) string {
		return "{[{}\n/ 1,\n\nimport {\n" + strings.Repeat("  a,\n", n/5) + "]}\nimport B from './b.mdx'\n"
	}},
	{"fences in tags over blank lines", func(n int) string { return strings.Repeat("<A b=\"\n\n```\n\" />\n", n/16) }},
	// Tentative imports bind what v0.9.0 bound (legacyImports): its fences,
	// inline code and MDX comments are each read once.
	{"tentative imports among backticks", func(n int) string {
		return "{[{}\n/ 1,\n\n" + strings.Repeat("a `b\nimport A from './a.mdx'\n", n/30) + "]}\n"
	}},
	{"tentative imports among comments and fences", func(n int) string {
		return "{[{}\n/ 1,\n\n" + strings.Repeat("{/*\n\nimport A from './a.mdx'\n\n~~~\n\n", n/40) + "]}\n"
	}},
	{"many uncertain expressions", func(n int) string {
		return strings.Repeat("{[{}\n/ 1,\n\nimport A from './a.mdx'\n]}\n`\n", n/40)
	}},
}

// TestReadMDX_LinearTime guards against reading a page in time quadratic in
// its size: four times the page must take well under sixteen times as long,
// in reading its declarations and in parsing its sections. Each size is
// timed best of three, so a slow run does not fail the test.
func TestReadMDX_LinearTime(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test")
	}
	rp := mustImportMapRP(t)
	for _, tc := range flowScalingCases {
		elapsed := func(n int) time.Duration {
			src := tc.page(n)
			best := time.Duration(1 << 62)
			for range 3 {
				start := time.Now()
				readMDX(src)
				parseChunks(src, nil, false, false, rp)
				best = min(best, time.Since(start))
			}
			return best
		}
		// 8x the input: linear costs about 8x, quadratic about 64x. A shared
		// CI runner can stall one measurement, so only a ratio that holds
		// on every one of three attempts fails.
		var small, large time.Duration
		for range 3 {
			small, large = elapsed(20000), elapsed(160000)
			if large <= 24*small+20*time.Millisecond {
				break
			}
		}
		if large > 24*small+20*time.Millisecond {
			t.Errorf("%s: %v for 20000, %v for 160000: not linear", tc.name, small, large)
		}
	}
}

// TestClassifyFlowLine_DepthCap pins the cap on container nesting: past
// maxFlowDepth markers a line is read as a paragraph, failing closed, since
// a paragraph never starts ESM.
func TestClassifyFlowLine_DepthCap(t *testing.T) {
	for _, prefix := range []string{"- ", "> ", "1. ", "> - "} {
		deep := strings.Repeat(prefix, maxFlowDepth+1) + "x"
		if got := classifyFlowLine(deep, 0, len(deep), flowStart, false); got != flowParagraph && got != flowContainerParagraph {
			t.Errorf("%q x %d: state %v, want a paragraph", prefix, maxFlowDepth+1, got)
		}
		// Nested deeper than the cap, the import below a blank line is
		// still read.
		page := deep + "\n\nimport A from './a.mdx'\n"
		if got := importDeclarations(page); len(got) != 1 {
			t.Errorf("%q x %d then an import: %d declarations, want 1", prefix, maxFlowDepth+1, len(got))
		}
	}
}
