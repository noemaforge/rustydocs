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
