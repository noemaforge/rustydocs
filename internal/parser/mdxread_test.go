package parser

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/config"
)

// sectionDeps returns each chunk's title and the references its
// dependencies name.
func sectionDeps(chunks []Chunk) map[string][]string {
	out := map[string][]string{}
	for _, c := range chunks {
		refs := []string{}
		for _, d := range c.Dependencies {
			refs = append(refs, d.Reference)
		}
		out[c.Title] = refs
	}
	return out
}

// A chunk's references are read with the page's fences, not the chunk's: on
// its own, a chunk loses the MDX comment, the frontmatter or the code lines
// around it, and a fence it seems to open hides what follows.
func TestEnrichChunks_ReadsFencesOnThePage(t *testing.T) {
	rp := mustImportMapRP(t)
	rp.capabilities.SkipFencedCaptures = true
	// The comment holds a heading and an unclosed fence: MDX renders
	// neither, so <Foo /> is in Guide.
	comment := "import Foo from './_foo.mdx'\n\n## Guide\n\n{/*\n## Old section\n```js\n*/}\n\n<Foo />\n\n## Next\n\ntext\n"
	got := sectionDeps(ParseChunks(comment, blameEveryLine(comment, time.Now(), nil), false, rp))
	want := map[string][]string{"Guide": {"Foo"}, "Next": {}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("comment: dependencies %v, want %v", got, want)
	}
	// A frontmatter value split by a blank line: the paragraph after it
	// starts with a fence line that is frontmatter, not a fence.
	frontmatter := "---\ntitle: T\ndescription: |\n  a\n\n  ```js\n---\nIntro <Foo /> here.\n\nimport Foo from './snippets/foo.mdx'\n"
	chunks := ParseChunks(frontmatter, blameEveryLine(frontmatter, time.Now(), nil), true, rp)
	found := false
	for _, c := range chunks {
		for _, d := range c.Dependencies {
			found = found || d.Reference == "Foo" && d.Line == 8
		}
		if c.StartLine <= 8 && 8 <= c.EndLine && !slices.Contains(c.Reusables, "Foo") {
			t.Errorf("frontmatter: paragraph %s reusables %v, want Foo", c.Title, c.Reusables)
		}
	}
	if !found {
		t.Errorf("frontmatter: no dependency on Foo at line 8 in %+v", sectionDeps(chunks))
	}
	// FindReusables still reads the text it is given on its own.
	if got := FindReusables("```js\n<Foo />\n", rp); len(got) != 0 {
		t.Errorf("FindReusables in a fence = %v, want none", got)
	}
}

// A byte order mark is no part of the first line: a reference on it is in
// the column it would be in without one.
func TestFindDependencies_ByteOrderMarkColumn(t *testing.T) {
	rp := mustImportMapRP(t)
	for _, content := range []string{"<Snippet file=\"a.mdx\" />", "\ufeff<Snippet file=\"a.mdx\" />"} {
		for _, d := range FindDependencies(content, 1, rp) {
			want := strings.Index(strings.TrimPrefix(content, "\ufeff"), d.Reference) + 1
			if d.Line != 1 || d.Column != want {
				t.Errorf("%q: %s at %d:%d, want 1:%d", content, d.Reference, d.Line, d.Column, want)
			}
		}
	}
	// A later line's columns are unaffected, as is a chunk that starts
	// below line 1.
	for _, d := range FindDependencies("\ufeffx\n<Note />", 1, rp) {
		if d.Line != 2 || d.Column != 2 {
			t.Errorf("second line: %s at %d:%d, want 2:2", d.Reference, d.Line, d.Column)
		}
	}
}

// MDX rejects an ESM block whose lines are not all JavaScript it accepts:
// an import followed, with no blank line, by a fence, JSX or prose. The page
// does not compile, so nothing on it is bound — not even the declarations
// above the line that breaks it. Each page here fails to compile in MDX
// 3.1.1 (testdata/mdx-esm-oracle holds more).
func TestImportDeclarations_RejectedBlockBindsNothing(t *testing.T) {
	for _, page := range []string{
		"import A from '/snippets/a.mdx'\n~~~mdx\nimport Ex from '/snippets/a.mdx'\n~~~\n\n## One\n\n<Ex />\n",
		"<Card>\nimport In from '/snippets/a.mdx'\n</Card>\n\n<In />\n",
		"import A from '/snippets/a.mdx'\n<Card>\nimport In from '/snippets/b.mdx'\n</Card>\n\n<In /> <A />\n",
		"import A from '/snippets/a.mdx'\n## One\n<A />\n",
		"import A from '/snippets/a.mdx'; <A />\nimport B from '/snippets/b.mdx'\n",
		"import A from '/snippets/a.mdx'\n\nimport B from '/snippets/b.mdx'\nSome text.\n",
		"import A from '/snippets/a.mdx'\nexport class K {};\n",
		"import A from '/snippets/a.mdx'\nexport { Missing }\n",
		"import A from '/snippets/a.mdx'\n<!-- note -->\n",
	} {
		if got := importDeclarations(page); len(got) != 0 {
			t.Errorf("%q: %d declarations, want none", page, len(got))
		}
	}
}

// An import after other statements on its line is bound: the line is a
// sequence of ";"-separated import and export statements. An export clause
// may name a local a later block of the same run declares.
func TestImportDeclarations_StatementSequences(t *testing.T) {
	for _, tc := range []struct {
		page string
		want []string
	}{
		{"export const meta = 1; import B from '/snippets/missing.mdx'\n\n<B />\n", []string{"B"}},
		{"export const meta = 1; export const x = 2; import B from '/snippets/b.mdx'; import C from './c.mdx'\n", []string{"B", "C"}},
		{"export let a = 1, b = 2; import D from './d.mdx'\n", []string{"D"}},
		{"export function f() {} import E from './e.mdx'\n", []string{"E"}},
		{"export { A }\n\nimport A from './a.mdx'\n", []string{"A"}},
	} {
		var got []string
		for _, d := range importDeclarations(tc.page) {
			got = append(got, d.bindings...)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q: bound %v, want %v", tc.page, got, tc.want)
		}
	}
	// End to end, the missing snippet is an unresolved include, not a
	// skipped component.
	ir := newImportRepo(t)
	page := ir.page("guides/seq.mdx", "export const meta = 1; import B from '/snippets/missing.mdx'\n\n<B />\n")
	if _, res := ResolveReusable("B", page, ir.rp); res != ResolutionUnresolved {
		t.Errorf("ResolveReusable(B) = %v, want unresolved", res)
	}
}

// Under an import map, lines MDX reads as code — an ESM block, or JSX or an
// expression spanning lines — start no heading and open no fence, though
// they stay their section's lines. Other profiles read them as Markdown.
func TestParseChunks_CodeLinesAreNoMarkdown(t *testing.T) {
	page := "---\ntitle: T\n---\n\nimport A from '/snippets/a.mdx'\n\nexport const example = `\n# Not a heading\n~~~\n`\n\n## Real heading\n\n<A />\n\n{/*\n## Commented\n*/}\n\n<Card\n  title=\"x\n# not a heading either\n\"\n/>\n\n## Second\n\ntext\n"
	blame := blameEveryLine(page, time.Now(), nil)
	want := []chunkView{{"(preamble)", 4, 11}, {"Real heading", 12, 25}, {"Second", 26, 29}}
	if got := viewChunks(ParseChunks(page, blame, false, mustImportMapRP(t))); !reflect.DeepEqual(got, want) {
		t.Errorf("import map: sections %+v, want %+v", got, want)
	}
	deps := sectionDeps(ParseChunks(page, blame, false, mustImportMapRP(t)))
	if !slices.Contains(deps["Real heading"], "A") {
		t.Errorf("import map: Real heading dependencies %v, want A", deps["Real heading"])
	}
	// Without an import map the template literal's heading is a heading and
	// its "~~~" a fence, as before.
	rp, err := NewReusablePatternsFor(ReusableConfig{Patterns: mintlifyPatternStrings, Resolver: config.ResolverPath})
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, c := range ParseChunks(page, blame, false, rp) {
		titles = append(titles, c.Title)
	}
	if !slices.Equal(titles, []string{"(preamble)", "Not a heading"}) {
		t.Errorf("no import map: sections %v", titles)
	}
}

// A block MDX compiles binds what it declares, whatever words its JavaScript
// uses: a keyword is a property name after "." or "?.", any word an export
// declares is a name, and "from", "as", "of" and "async" are keywords only
// where they act as one. A string may continue onto the next line after a
// backslash, "export * as ns" may take its "from" on the next line, and a
// "/" after "if (…)" opens a regular expression. The lexer once read each of
// these as an error, so the page bound nothing and its headings went missing.
// Each page here compiles in MDX 3.1.1 (testdata/mdx-esm-oracle holds more).
func TestImportDeclarations_ValidBlocksBind(t *testing.T) {
	for _, stmt := range []string{
		"export const Comp = (await import('./c.js')).default",
		"export const X = mod.default\nexport const Y = 2",
		"export const a = x.from", "export const a = obj?.default", "export const a = x.in",
		"export const a = x.new", "export const a = x.class", "export const a = b.delete",
		"export const a = x.async\nexport const b = 1", "export const a = x.let", "export const a = x.return",
		"export const a = x.typeof", "export const kk = o.import + o.export",
		"export const isDefault = variant.default === true", "export const items = data.from || []",
		"export const v = cfg.default ? 1 : 2", "export const o = { from: 1 }.from",
		"export const from = 1", "export const as = 1", "export const of = 2", "export const async = 3",
		"export let from = 1, b = from", "export const x = 1\nexport { x as as }",
		"export const f = async x => await x",
		"export * as ns\n  from './x.js'", "export *\n  from './x.js'",
		"export const s = 'a\\\n b'", "export const s = \"a\\\r\n b\"",
		"export function t(x) {\n  if (x) /'/.test(x)\n  return 1\n}",
		"export function t(x) {\n  if (x) /`/.test(x)\n  return 1\n}",
		"export const r = (a + b) / 2", "export const A = () => <p>Don't stop</p>",
		"export function f()\n{\n  return 1\n}",
		"export const e = obj.return\n\n\n",
	} {
		page := "import Note from '/snippets/note.mdx'\n" + stmt + "\n\n# H\n\n<Note />\n"
		got := viewDecls(importDeclarations(page))
		if len(got) != 1 || !slices.Equal(got[0].bindings, []string{"Note"}) {
			t.Errorf("%q: declarations %+v, want Note", page, got)
		}
		blame := blameEveryLine(page, time.Now(), nil)
		if chunks := ParseChunks(page, blame, false, mustImportMapRP(t)); len(chunks) != 2 || chunks[1].Title != "H" {
			t.Errorf("%q: sections %+v, want the preamble and H", page, viewChunks(chunks))
		}
	}
}

// What the lexer cannot read for sure never rejects a page, and never hides
// the Markdown after it: an MDX expression whose quote does not close on its
// line, a block still open at the end of the page, and a block read on past
// a blank line into Markdown all bind what the page's imports declare, as
// v0.9.0 did. MDX does not compile the last three; the first compiles.
func TestImportDeclarations_UnsureFailsOpen(t *testing.T) {
	for _, tc := range []struct {
		page    string
		want    []string
		heading string
	}{
		{"{a && <p>it's</p>}\n\nimport A from '/snippets/a.mdx'\n\n# H\n\n<A />\n", []string{"A"}, "H"},
		{"import A from '/snippets/a.mdx'\nexport const x = {\n", []string{"A"}, ""},
		{"import A from '/snippets/a.mdx'\nexport const o = {\n\n# H\n\n<A />\n", []string{"A"}, "H"},
		{"import A from '/snippets/a.mdx'\nexport const t = `\n\n# H\n\n<A />\n", []string{"A"}, "H"},
		{"import A from '/snippets/a.mdx'\nexport function f() {\n  if (a) {}\n  /x'/.test(b)\n}\nSome text.\n\n# H\n", []string{"A"}, "H"},
	} {
		var got []string
		for _, d := range importDeclarations(tc.page) {
			got = append(got, d.bindings...)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q: bound %v, want %v", tc.page, got, tc.want)
		}
		if tc.heading == "" {
			continue
		}
		var titles []string
		for _, c := range ParseChunks(tc.page, blameEveryLine(tc.page, time.Now(), nil), false, mustImportMapRP(t)) {
			titles = append(titles, c.Title)
		}
		if !slices.Contains(titles, tc.heading) {
			t.Errorf("%q: sections %v, want %q", tc.page, titles, tc.heading)
		}
	}
}

// An MDX expression's JSX is read as JSX: in an element's text and tags,
// "//", "/*", quotes and backticks are text. Reading them as JavaScript once
// made "//" in a link's text a comment that hid the expression's "}", so the
// expression ran on, past blank lines, to a fenced line ending in "}": the
// headings and imports between went missing and the fence's closing line
// opened a fence to the end of the page. Each page compiles in MDX 3.1.1,
// which reads the bindings, headings and code lines given here.
func TestReadMDX_JSXTextInExpressions(t *testing.T) {
	for _, tc := range []struct {
		name     string
		page     string
		bindings []string
		sections []string
		code     [][2]int
	}{
		{"URL in an element's text", "import A from './a.mdx'\n\n{true && <a href=\"https://example.com\">https://example.com</a>}\n\nimport C from './c.mdx'\n\n## Install\n\n<C />\n\n````js\n  return result;\n}\n````\n",
			[]string{"A", "C"}, []string{"(preamble)", "Install"}, [][2]int{{1, 1}, {5, 5}}},
		{"backtick in an element's text", "import A from './a.mdx'\n\n{true && <kbd>`</kbd>}\n\n# Real heading\n\nType `` ` `` to start.\n\n{1}\n\n## Second\n\n<A />\n\n{2}}\n",
			[]string{"A"}, []string{"(preamble)", "Real heading", "Second"}, [][2]int{{1, 1}}},
		{"fragment in an attribute", "import A from './a.mdx'\n\n<Tag x={<>see https://x</>} />\n\nimport C from './c.mdx'\n\n## Install\n\n```js\n  return 1;\n}\n```\n\n## After\n",
			[]string{"A", "C"}, []string{"(preamble)", "Install", "After"}, [][2]int{{1, 1}, {5, 5}}},
		{"apostrophe, comment and quote over lines", "import A from './a.mdx'\n\n{cond && (\n  <p title=\"a // b\">it's /* not a comment</p>\n)}\n\n# H\n\n```\n}\n```\n\nimport B from './b.mdx'\n",
			[]string{"A", "B"}, []string{"(preamble)", "H"}, [][2]int{{1, 1}, {3, 5}, {13, 13}}},
	} {
		r := readMDX(tc.page)
		var bound []string
		for _, d := range r.decls {
			bound = append(bound, d.bindings...)
		}
		if !slices.Equal(bound, tc.bindings) {
			t.Errorf("%s: bound %v, want %v", tc.name, bound, tc.bindings)
		}
		if !reflect.DeepEqual(r.code, tc.code) {
			t.Errorf("%s: code lines %v, want %v", tc.name, r.code, tc.code)
		}
		var titles []string
		for _, c := range ParseChunks(tc.page, blameEveryLine(tc.page, time.Now(), nil), false, mustImportMapRP(t)) {
			titles = append(titles, c.Title)
		}
		if !slices.Equal(titles, tc.sections) {
			t.Errorf("%s: sections %v, want %v", tc.name, titles, tc.sections)
		}
	}
}

// A JSX tag or expression hides the Markdown in it only when the reading is
// certain: it closes before the next blank line, or it is an MDX comment,
// which may hold blank lines. MDX may read one on past a blank line, but one
// misread so would hide what follows, so its lines are read as Markdown;
// the line after its end still starts fresh, as after any flow line, so an
// import there binds. An ESM block starting inside one binds what it
// declares, but never makes the page fail, never reads on past a blank line,
// and never shadows another block's names. Each page compiles in MDX 3.1.1;
// the last binds X too, as MDX does not, failing open.
func TestReadMDX_BlankLinesInFlow(t *testing.T) {
	for _, tc := range []struct {
		name     string
		page     string
		bindings []string
		sections []string
		code     [][2]int
	}{
		{"expression", "import A from './a.mdx'\n\n{x &&\n\n  <a href=\"https://x\">y</a>}\nimport B from './b.mdx'\n\n# H\n\n```\n}\n```\n\n# H2\n",
			[]string{"A", "B"}, []string{"(preamble)", "H", "H2"}, [][2]int{{1, 1}, {6, 6}}},
		{"tag", "import A from './a.mdx'\n\n<Card\n  title=\"x\"\n\n  icon=\"y\"\n/>\nimport B from './b.mdx'\n\n# H\n",
			[]string{"A", "B"}, []string{"(preamble)", "H"}, [][2]int{{1, 1}, {8, 8}}},
		{"MDX comment", "import A from './a.mdx'\n\nText {a && <a href=\"https://x\">y</a>} more.\n\n{/* a\n\n# not a heading\n\n*/}\nimport B from './b.mdx'\n\n# Real\n",
			[]string{"A", "B"}, []string{"(preamble)", "Real"}, [][2]int{{1, 1}, {5, 9}, {10, 10}}},
		// An import in a tag or expression read for sure on past a blank
		// line is its text, whatever follows it.
		{"import in a template literal", "import A from './a.mdx'\n\n{`\n\nimport X from './x.mdx'\n`}\n\n## H\n",
			[]string{"A"}, []string{"(preamble)", "H"}, [][2]int{{1, 1}}},
		{"default export in a template literal", "import A from './a.mdx'\n\n{`\n\nexport default 1\n`}\n\nexport default function L() {}\n\n## H\n",
			[]string{"A"}, []string{"(preamble)", "H"}, [][2]int{{1, 1}, {8, 8}}},
		{"name imported again", "import A from './a.mdx'\n\n{`\n\nimport X from './x.mdx'\n\n`}\n\nimport X from './x2.mdx'\n\n## H\n",
			[]string{"A", "X"}, []string{"(preamble)", "H"}, [][2]int{{1, 1}, {9, 9}}},
		{"import and blank in a template literal", "import A from './a.mdx'\n\n{`\n\nimport X from './x.mdx'\n\n`}\n\n## H\n",
			[]string{"A"}, []string{"(preamble)", "H"}, [][2]int{{1, 1}}},
	} {
		r := readMDX(tc.page)
		var bound []string
		for _, d := range r.decls {
			bound = append(bound, d.bindings...)
		}
		if !slices.Equal(bound, tc.bindings) {
			t.Errorf("%s: bound %v, want %v", tc.name, bound, tc.bindings)
		}
		if tc.name == "name imported again" && r.decls[1].specifier != "./x2.mdx" {
			t.Errorf("%s: X imported from %q, want ./x2.mdx", tc.name, r.decls[1].specifier)
		}
		if !reflect.DeepEqual(r.code, tc.code) {
			t.Errorf("%s: code lines %v, want %v", tc.name, r.code, tc.code)
		}
		var titles []string
		for _, c := range ParseChunks(tc.page, blameEveryLine(tc.page, time.Now(), nil), false, mustImportMapRP(t)) {
			titles = append(titles, c.Title)
		}
		if !slices.Equal(titles, tc.sections) {
			t.Errorf("%s: sections %v, want %v", tc.name, titles, tc.sections)
		}
	}
}

// An expression that never closes does not stop the expressions after it
// from being read: it once made every later one text for the rest of the
// page, so their lines were read as Markdown. MDX does not compile the page.
func TestReadMDX_UnclosedExpressionKeepsMasking(t *testing.T) {
	page := "import A from './a.mdx'\n\n{a\n\n{\n# not a heading\n}\n\n# H\n"
	if r := readMDX(page); !reflect.DeepEqual(r.code, [][2]int{{1, 1}, {5, 7}}) {
		t.Errorf("code lines %v, want [[1 1] [5 7]]", r.code)
	}
	var titles []string
	for _, c := range ParseChunks(page, blameEveryLine(page, time.Now(), nil), false, mustImportMapRP(t)) {
		titles = append(titles, c.Title)
	}
	if !slices.Equal(titles, []string{"(preamble)", "H"}) {
		t.Errorf("sections %v, want the preamble and H", titles)
	}
}

// A tag or expression MDX reads on past a blank line holds no ESM block: an
// import or export line in it once started one that read on through the
// tag's last line and the lines after it, so the imports below it were lost
// (round 6, finding 1), and one read at all bound a name MDX reads none of.
// The line after it starts fresh.
func TestReadMDX_NoBlockInsideConstruct(t *testing.T) {
	for _, tc := range []struct {
		name, page string
		bindings   []string
		sections   []string
	}{
		{"attribute template", "<Foo x={`\n\nimport A from './a.mdx'\n`} />\nimport B from './b.mdx'\n\n## Heading\n\n<B />\n",
			[]string{"B"}, []string{"(preamble)", "Heading"}},
		{"expression template", "{`\n\nimport A from './a.mdx'\n`}\nimport B from './b.mdx'\n\n## Heading\n",
			[]string{"B"}, []string{"(preamble)", "Heading"}},
		{"export in a template", "import A from './a.mdx'\n\n<Code code={`\nconst a = 1;\n\nexport default a;\n`} />\nimport B from './b.mdx'\n\n## H\n",
			[]string{"A", "B"}, []string{"(preamble)", "H"}},
		// Starlight's <Code>: two of them, each with a blank line and an
		// export, between the imports and the snippet that uses one.
		{"adjacent code blocks", "---\ntitle: Example\n---\nimport { Code } from '@astrojs/starlight/components';\nimport Snip from './_snip.mdx';\n\n## Usage\n\n<Code lang=\"js\" code={`\nconst a = 1;\n\nexport default a;\n`} />\n<Code lang=\"js\" code={`\nconst b = 2;\n\nexport const c = b;\n`} />\n\n<Snip />\n\n## More\n",
			[]string{"Code", "Snip"}, []string{"Usage", "More"}},
		// A tag or expression read for sure binds nothing inside it, with
		// or without a blank line after the import (round 6, finding 3).
		{"import, then text", "<Code code={`\n${'{'}\n\nimport Ee from './ee.mdx'\n`} />\n\n## H\n",
			nil, []string{"(preamble)", "H"}},
		{"import, then a blank line", "<Code code={`\n${'{'}\n\nimport Ee from './ee.mdx'\n\n`} />\n\n## H\n",
			nil, []string{"(preamble)", "H"}},
		{"import right after the tag's line", "{`\nimport Ee from './ee.mdx'\n${<b>x</b>}\n\n`}\n\n## H\n",
			nil, []string{"(preamble)", "H"}},
		{"blank, then the import", "{`\n\nimport Ee from './ee.mdx'\n${<b>x</b>}\n\n`}\n\n## H\n",
			nil, []string{"(preamble)", "H"}},
	} {
		r := readMDX(tc.page)
		var bound []string
		for _, d := range r.decls {
			bound = append(bound, d.bindings...)
		}
		if !slices.Equal(bound, tc.bindings) {
			t.Errorf("%s: bound %v, want %v", tc.name, bound, tc.bindings)
		}
		var titles []string
		for _, c := range ParseChunks(tc.page, blameEveryLine(tc.page, time.Now(), nil), false, mustImportMapRP(t)) {
			titles = append(titles, c.Title)
		}
		if !slices.Equal(titles, tc.sections) {
			t.Errorf("%s: sections %v, want %v", tc.name, titles, tc.sections)
		}
	}
}

// A tag or expression read on past a blank line whose close the lexer reads
// on a token it cannot classify for sure ("/" after "}") still ends where it
// closes: the import on the line after it is read (round 6, finding 2). An
// import inside it binds on its own, tentatively, as v0.9.0 bound it: it
// ends with its statement, reads nothing after it, never runs past the
// expression's last line, rejects nothing and is shadowed by any other
// block's import of its name. (MDX compiles none of the pages with an
// import or export inside: in an array literal it is no JavaScript. They
// pin how a misread expression fails open.)
func TestReadMDX_UncertainCloseStartsFresh(t *testing.T) {
	for _, tc := range []struct {
		name, page string
		bindings   []string
		tentative  []bool
	}{
		{"expression", "{[{}\n\n/ 1]}\nimport B from \"./b.mdx\"\n\n## H\n\n<B />\n", []string{"B"}, []bool{false}},
		{"blank after the operand", "{[{}\n/ 1,\n\n2]}\nimport B from \"./b.mdx\"\n\n## H\n", []string{"B"}, []bool{false}},
		{"attribute", "<A b={[{}\n\n/ 1]} />\nimport B from \"./b.mdx\"\n\n## H\n", []string{"B"}, []bool{false}},
		{"element", "<A b={[{}\n\n/ 1]}>\n\n</A>\nimport B from \"./b.mdx\"\n\n## H\n", []string{"B"}, []bool{false}},
		{"template in an attribute", "<A b={`\n\n${[{}\n/ 1]}`} />\nimport B from \"./b.mdx\"\n\n## H\n", []string{"B"}, []bool{false}},
		{"import inside", "{[{}\n/ 1,\n\nimport A from './a.mdx'\n]}\nimport B from './b.mdx'\n\n## H\n", []string{"A", "B"}, []bool{true, false}},
		{"import inside, blank after", "{[{}\n/ 1,\n\nimport A from './a.mdx'\n\n]}\nimport B from './b.mdx'\n\n## H\n", []string{"A", "B"}, []bool{true, false}},
		// The declaration's comment would run past the expression's last
		// line: it is not read (MDX compiles this page, binding B only).
		{"import running out", "{`${[{}\n/ 1]}\n\nimport A from './a.mdx' /*\n`}\n*/\n\nimport B from './b.mdx'\n\n## H\n", []string{"B"}, []bool{false}},
		// A name imported there neither shadows nor rejects another
		// block's, and a default export there is text.
		{"name imported again", "{[{}\n/ 1,\n\nimport A from './x.mdx'\n]}\n\nimport A from './a.mdx'\n\n## H\n", []string{"A"}, []bool{false}},
		{"default exported twice", "{[{}\n/ 1,\n\nexport default 1\n]}\n\nexport default function L() {}\nimport B from './b.mdx'\n\n## H\n", []string{"B"}, []bool{false}},
	} {
		r := readMDX(tc.page)
		var bound []string
		var tentative []bool
		for _, d := range r.decls {
			bound = append(bound, d.bindings...)
			tentative = append(tentative, d.tentative)
		}
		if !slices.Equal(bound, tc.bindings) || !slices.Equal(tentative, tc.tentative) {
			t.Errorf("%s: bound %v (tentative %v), want %v (%v)", tc.name, bound, tentative, tc.bindings, tc.tentative)
		}
		if tc.name == "name imported again" && len(r.decls) == 1 && r.decls[0].specifier != "./a.mdx" {
			t.Errorf("%s: A imported from %q, want ./a.mdx", tc.name, r.decls[0].specifier)
		}
		var titles []string
		for _, c := range ParseChunks(tc.page, blameEveryLine(tc.page, time.Now(), nil), false, mustImportMapRP(t)) {
			titles = append(titles, c.Title)
		}
		if !slices.Equal(titles, []string{"(preamble)", "H"}) {
			t.Errorf("%s: sections %v, want the preamble and H", tc.name, titles)
		}
	}
}

// A fence opener in a tag or expression MDX reads on past a blank line is
// its text: it once opened a fence that hid every heading after it (round 6,
// finding 4). Headings in it still start sections.
func TestReadMDX_NoFenceInsideConstruct(t *testing.T) {
	for _, tc := range []struct {
		name, page string
		sections   []string
	}{
		{"attribute string", "<Foo a=\"\n\n```\n\" />\n\n## Heading\n", []string{"(preamble)", "Heading"}},
		{"template", "{`\n\n~~~\n`}\n\n## Heading\n", []string{"(preamble)", "Heading"}},
		{"uncertain close", "<A b={[{}\n\n/ 1]} c=\"\n\n```\n\" />\n\n## H\n", []string{"(preamble)", "H"}},
		{"heading inside", "<Foo a=\"\n\n## Inside\n```\n\" />\n\n## After\n", []string{"(preamble)", "Inside", "After"}},
		{"fence after it", "<Foo a=\"\n\n\" />\n\n```\n## Hidden\n```\n\n## After\n", []string{"(preamble)", "After"}},
	} {
		var titles []string
		for _, c := range ParseChunks(tc.page, blameEveryLine(tc.page, time.Now(), nil), false, mustImportMapRP(t)) {
			titles = append(titles, c.Title)
		}
		if !slices.Equal(titles, tc.sections) {
			t.Errorf("%s: sections %v, want %v", tc.name, titles, tc.sections)
		}
	}
}

// A tag or expression whose "}" a "/" follows closes on a token the lexer
// cannot classify for sure. Read strictly before the next blank line, it was
// once text: its import lines started ESM blocks, the import after it was
// lost, a duplicate name or prose inside it rejected the page, and a fence
// line inside it hid the headings after it (round 7, finding 1). It is now
// read leniently: certain readings are code, an uncertain one that closes
// before the blank line is read past with no fence opening in it, and one
// running past the blank line is read on to its close, tentatively.
func TestReadMDX_UncertainCloseBeforeBlankLine(t *testing.T) {
	for _, tc := range []struct {
		name, page string
		bindings   []string
		tentative  []bool
		sections   []string
	}{
		{"tag on one line", "<Card a={ {x: 1}/2 } />\nimport Alpha from './alpha.mdx'\n\n## H\n",
			[]string{"Alpha"}, []bool{false}, []string{"(preamble)", "H"}},
		{"tag over two lines", "<Card a={ {x: 1}/2 }\n  b=\"1\" />\nimport Alpha from './alpha.mdx'\n\n## H\n",
			[]string{"Alpha"}, []bool{false}, []string{"(preamble)", "H"}},
		{"expression", "{(() => { const o = {a: 1}/2; return o })()}\nimport Alpha from './alpha.mdx'\n\n## H\n",
			[]string{"Alpha"}, []bool{false}, []string{"(preamble)", "H"}},
		// Read on past the blank line: the import inside binds on its own,
		// as v0.9.0 bound it, and the one after it is read.
		{"import inside, import after", "<Card a={ {x: 1}/2 } b={`\n\nimport Gam from './gam.mdx'\n\n`} />\nimport Alpha from './alpha.mdx'\n\n## H\n",
			[]string{"Gam", "Alpha"}, []bool{true, false}, []string{"(preamble)", "H"}},
		// A name imported again inside it rejects nothing.
		{"duplicate inside", "import Alpha from './alpha.mdx'\n\n<Card a={ {x: 1}/2 } b={`\n\nimport Alpha from './alpha.mdx'\n\n`} />\n\n## H\n",
			[]string{"Alpha"}, []bool{false}, []string{"(preamble)", "H"}},
		// Nor does prose after an import inside it.
		{"prose inside", "import Alpha from './alpha.mdx'\n\n<Card a={ {x: 1}/2 } b={`\n\nimport Beta from './beta.mdx'\nSome words.\n\n`} />\n\n## H\n",
			[]string{"Alpha", "Beta"}, []bool{false, true}, []string{"(preamble)", "H"}},
		// A fence line in it opens nothing, before or past a blank line
		// (the second shared with v0.9.0).
		{"fence before the blank line", "<Card a={ {x: 1}/2 } b=\"\n```\n\" />\n\n## H\n",
			nil, nil, []string{"(preamble)", "H"}},
		{"fence past the blank line", "<Card a={ {x: 1}/2 } title=\"x\n\n```\n\n\" />\n\n## Real heading\n\ntext\n",
			nil, nil, []string{"(preamble)", "Real heading"}},
	} {
		r := readMDX(tc.page)
		var bound []string
		var tentative []bool
		for _, d := range r.decls {
			bound = append(bound, d.bindings...)
			tentative = append(tentative, d.tentative)
		}
		if !slices.Equal(bound, tc.bindings) || !slices.Equal(tentative, tc.tentative) {
			t.Errorf("%s: bound %v (tentative %v), want %v (%v)", tc.name, bound, tentative, tc.bindings, tc.tentative)
		}
		var titles []string
		for _, c := range ParseChunks(tc.page, blameEveryLine(tc.page, time.Now(), nil), false, mustImportMapRP(t)) {
			titles = append(titles, c.Title)
		}
		if !slices.Equal(titles, tc.sections) {
			t.Errorf("%s: sections %v, want %v", tc.name, titles, tc.sections)
		}
	}
}

// A tentative import binds whether or not a blank line comes before it: it
// once bound only after one, so deleting the blank line flipped it (round 7,
// finding 2). It binds what v0.9.0 bound there and nothing more (round 7,
// finding 3): MDX reads no import in a tag's text, so an import v0.9.0 read
// none of — in a fence opened inside the construct or before it, in an MDX
// comment or inline code span, after another import on its line, or not
// spelled as v0.9.0's pattern reads one — binds nothing. Section parsing is
// unchanged: no fence opens in the construct.
func TestReadMDX_TentativeImportsAsV090(t *testing.T) {
	const open, close = "{(() => {\n\n  const o = {a: 1}/2\n  return `\n", "\n`\n})()}\n\n## After\n"
	for _, tc := range []struct {
		name, text string
		bindings   []string
	}{
		{"blank line before", "\nimport Gam from './gam.mdx'\n", []string{"Gam"}},
		{"no blank line before", "import Gam from './gam.mdx'\n", []string{"Gam"}},
		{"text line before", "words\nimport Gam from './gam.mdx'\n", []string{"Gam"}},
		{"tilde fence opened inside", "~~~\n\nimport Beta from './beta.mdx'\n", nil},
		{"backtick fence opened inside", "\n````\n\nimport Beta from './beta.mdx'\n", nil},
		{"fence closed inside", "~~~\nx\n~~~\nimport Beta from './beta.mdx'\n", []string{"Beta"}},
		{"MDX comment", "\n{/*\n\nimport Beta from './beta.mdx'\n\n*/}\n", nil},
		{"inline code", "\na `b\nimport Beta from './beta.mdx'\nc` d\n", nil},
		{"second on its line", "\nimport Beta from './beta.mdx'; import Gam from './gam.mdx'\n", []string{"Beta"}},
		{"no space after import", "\nimport{Beta}from'./beta.mdx'\n", nil},
		{"named and default", "\nimport Gam, { Beta as B } from './beta.mdx'\n", []string{"Gam", "B"}},
	} {
		page := open + tc.text + close
		r := readMDX(page)
		var bound []string
		for _, d := range r.decls {
			if !d.tentative {
				t.Errorf("%s: %v bound for sure, want tentatively", tc.name, d.bindings)
			}
			bound = append(bound, d.bindings...)
		}
		if !slices.Equal(bound, tc.bindings) {
			t.Errorf("%s: bound %v, want %v", tc.name, bound, tc.bindings)
		}
		var titles []string
		for _, c := range ParseChunks(page, blameEveryLine(page, time.Now(), nil), false, mustImportMapRP(t)) {
			titles = append(titles, c.Title)
		}
		if !slices.Equal(titles, []string{"(preamble)", "After"}) {
			t.Errorf("%s: sections %v, want the preamble and After", tc.name, titles)
		}
	}
	// A fence a construct read for sure opens nothing for MDX, but v0.9.0
	// read it open to the end of the page: the tentative import after it
	// binds nothing.
	page := "{<div>\n\n```\n</div>}\n\n<Card a={ {x: 1}/2 } b={`\n\nimport Beta from './beta.mdx'\n\n`} />\n\n## After\n"
	if decls := readMDX(page).decls; len(decls) != 0 {
		t.Errorf("fence in an earlier construct: bound %+v, want none", viewDecls(decls))
	}
}

// legacyImports reads imports as v0.9.0 did, byte for byte: its pattern at
// a line start, outside CommonMark fences read from the first byte (a byte
// order mark makes the first line no fence and no frontmatter), inline code
// paired within a paragraph and "{/*" to "*/}".
func TestLegacyImports_AsV090(t *testing.T) {
	for _, tc := range []struct {
		name, page string
		names      []string
	}{
		{"fence", "```\nimport A from './a.mdx'\n```\nimport B from './b.mdx'\n", []string{"B"}},
		{"fence after a byte order mark", "\ufeff```\nimport A from './a.mdx'\n", []string{"A"}},
		{"frontmatter after a byte order mark", "\ufeff---\nx: `\n---\nimport A from './a.mdx'\n`\n", nil},
		{"inline code", "a `x\nimport A from './a.mdx'\ny` b\n\nimport B from './b.mdx'\n", []string{"B"}},
		{"escaped backtick", "a \\`x\nimport A from './a.mdx'\n`\n", []string{"A"}},
		{"comment", "{/* c\nimport A from './a.mdx'\n*/}\nimport B, { C as D } from './b.mdx'\n", []string{"D", "B"}},
		{"unclosed comment", "{/* c\nimport A from './a.mdx'\n", nil},
		{"spelling", "import{A}from'./a.mdx'\nimport A from './a.mdx'; import E from './e.mdx'\n  import * as N from './n.mdx'\n", []string{"A", "N"}},
	} {
		var names []string
		for _, m := range legacyImports(tc.page) {
			names = append(names, m.names...)
		}
		if !slices.Equal(names, tc.names) {
			t.Errorf("%s: %v, want %v", tc.name, names, tc.names)
		}
	}
}
