package parser

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/git"
)

// declView is the part of an importDeclaration a test states.
type declView struct {
	startLine, endLine int
	bindings           []string
	specifier          string
}

func viewDecls(decls []importDeclaration) []declView {
	var out []declView
	for _, d := range decls {
		out = append(out, declView{d.startLine, d.endLine, d.bindings, d.specifier})
	}
	return out
}

// TestImportDeclarations_TrailingText pins the rule for what may follow an
// import declaration on its last line: what MDX accepts there (blanks, one
// ";", comments, a further import declaration after the ";") keeps the line a
// declaration, as does an export declaration after the ";"; anything else
// leaves the whole line unrecognized.
func TestImportDeclarations_TrailingText(t *testing.T) {
	a := func(start, end int) declView { return declView{start, end, []string{"A"}, "/snippets/a.mdx"} }
	for _, tc := range []struct {
		name, content string
		want          []declView
	}{
		{"bare", "import A from '/snippets/a.mdx'\n", []declView{a(1, 1)}},
		{"blanks", "import A from '/snippets/a.mdx' \t\n", []declView{a(1, 1)}},
		{"semicolon", "import A from '/snippets/a.mdx';\n", []declView{a(1, 1)}},
		{"no newline at end of file", "import A from '/snippets/a.mdx'", []declView{a(1, 1)}},
		{"crlf", "import A from '/snippets/a.mdx'\r\n", []declView{a(1, 1)}},
		{"line comment", "import A from '/snippets/a.mdx' // shared note\n", []declView{a(1, 1)}},
		{"semicolon then line comment", "import A from '/snippets/a.mdx'; // shared note\n", []declView{a(1, 1)}},
		{"block comment", "import A from '/snippets/a.mdx' /* shared */\n", []declView{a(1, 1)}},
		{"block comment before semicolon", "import A from '/snippets/a.mdx' /* shared */ ;\n", []declView{a(1, 1)}},
		{"both comment kinds", "import A from '/snippets/a.mdx'; /* a */ // b\n", []declView{a(1, 1)}},
		{"block comment spanning lines", "import A from '/snippets/a.mdx' /* shared\n   note */\n\n# H\n", []declView{a(1, 2)}},
		{"multi-line import with trailing comment", "import {\n  A, // first\n  B as C,\n} from '/snippets/a.mdx' // shared\n",
			[]declView{{1, 4, []string{"A", "C"}, "/snippets/a.mdx"}}},
		{"two statements on one line", "import A from '/snippets/a.mdx'; import B from '/snippets/b.mdx' // both\n",
			[]declView{a(1, 1), {1, 1, []string{"B"}, "/snippets/b.mdx"}}},
		{"side effect then named on one line", "import '/snippets/s.css'; import A from '/snippets/a.mdx';\n",
			[]declView{{1, 1, nil, "/snippets/s.css"}, a(1, 1)}},
		{"escaped quote in specifier", "import A from './a\\'b.mdx'\n", []declView{{1, 1, []string{"A"}, "./a'b.mdx"}}},
		{"line separator ends the statement", "import A from '/snippets/a.mdx'\u2028import B from '/snippets/b.mdx'\n",
			[]declView{a(1, 1), {1, 1, []string{"B"}, "/snippets/b.mdx"}}},
		{"export after semicolon", "import A from '/snippets/a.mdx'; export const meta = { a: 1 } // m\n", []declView{a(1, 1)}},
		{"export after a chain", "import '/s.css'; import A from '/snippets/a.mdx'; export { A }\n",
			[]declView{{1, 1, nil, "/s.css"}, a(1, 1)}},

		{"jsx after semicolon", "import A from '/snippets/a.mdx'; <A />\n", nil},
		{"prose after semicolon", "import A from '/snippets/a.mdx'; then read on\n", nil},
		{"prose without semicolon", "import A from '/snippets/a.mdx' and more\n", nil},
		{"two semicolons", "import A from '/snippets/a.mdx';;\n", nil},
		{"export without a semicolon", "import A from '/snippets/a.mdx' export const x = 1\n", nil},
		{"import attributes", "import data from './d.json' with { type: 'json' } // data\n", nil},
		{"attributes over lines", "import data from './d.json' with {\n  \"type\": 'json',\n};\n", nil},
		{"empty attributes", "import '/s.css' with {}\n", nil},
		{"assert attributes", "import data from './d.json' assert { type: 'json' }\n", nil},
		{"empty statement after a line separator", "import A from '/snippets/a.mdx';\u2028;\n", nil},
		{"two statements without a semicolon", "import A from '/snippets/a.mdx' import B from '/snippets/b.mdx'\n", nil},
		{"incomplete second statement", "import A from '/snippets/a.mdx'; import B\n", nil},
		{"text after a multi-line block comment", "import A from '/snippets/a.mdx' /* a\n b */ text\n", nil},
		{"unterminated block comment", "import A from '/snippets/a.mdx' /* never closed\n", nil},
		{"not the keyword", "imports A from '/snippets/a.mdx'\nimportA from '/snippets/a.mdx'\n", nil},
		{"no whitespace after the keyword", "import{A} from '/snippets/a.mdx'\n", nil},
		{"empty specifier", "import A from ''\n", nil},
		{"specifier across lines", "import A from '/snippets/\na.mdx'\n", nil},
		{"unterminated specifier", "import A from '/snippets/a.mdx\n", nil},
		{"no specifier", "import A from\n\n# H\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := viewDecls(importDeclarations(tc.content)); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("importDeclarations(%q)\n got %+v\nwant %+v", tc.content, got, tc.want)
			}
		})
	}
}

// TestImportDeclarations_SideEffectImports is the regression test for an
// import that follows a side-effect import without a semicolon: the clause of
// the named import used to start at the side-effect import, so its binding was
// never mapped. Each statement is recognized on its own.
func TestImportDeclarations_SideEffectImports(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		want          []declView
	}{
		{"side effect then default", "import '/snippets/s.css'\nimport A from '/snippets/a.mdx'\n",
			[]declView{{1, 1, nil, "/snippets/s.css"}, {2, 2, []string{"A"}, "/snippets/a.mdx"}}},
		{"side effect with semicolon then default", "import \"/snippets/s.css\";\nimport A from \"/snippets/a.mdx\";\n",
			[]declView{{1, 1, nil, "/snippets/s.css"}, {2, 2, []string{"A"}, "/snippets/a.mdx"}}},
		{"every form around side effects", "import '/s1.css'\nimport A from '/a.mdx'\nimport '/s2.css'\nimport * as NS from '/n.mdx'\n" +
			"import '/s3.css'\nimport D, { E as F } from '/e.mdx'\nimport '/s4.css'\nimport G, * as H from '/g.mdx'\nimport '/s5.css'\n" +
			"import {\n  I,\n  J as K,\n} from '/i.mdx'\nimport '/s6.css'\n\n# H\n",
			[]declView{
				{1, 1, nil, "/s1.css"}, {2, 2, []string{"A"}, "/a.mdx"}, {3, 3, nil, "/s2.css"}, {4, 4, []string{"NS"}, "/n.mdx"},
				{5, 5, nil, "/s3.css"}, {6, 6, []string{"D", "F"}, "/e.mdx"}, {7, 7, nil, "/s4.css"}, {8, 8, []string{"G", "H"}, "/g.mdx"},
				{9, 9, nil, "/s5.css"}, {10, 13, []string{"I", "K"}, "/i.mdx"}, {14, 14, nil, "/s6.css"},
			}},
		{"side effect after a multi-line import", "import {\n  A,\n} from '/a.mdx'\nimport '/s.css'\nimport B from '/b.mdx'\n",
			[]declView{{1, 3, []string{"A"}, "/a.mdx"}, {4, 4, nil, "/s.css"}, {5, 5, []string{"B"}, "/b.mdx"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := viewDecls(importDeclarations(tc.content)); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("importDeclarations(%q)\n got %+v\nwant %+v", tc.content, got, tc.want)
			}
		})
	}
}

// TestImportDeclarations_Hidden keeps import-looking lines MDX does not read
// as ESM out: in a fence, continuing a paragraph (here one holding inline
// code), or inside an MDX comment.
func TestImportDeclarations_Hidden(t *testing.T) {
	for _, content := range []string{
		"```mdx\nimport A from '/snippets/a.mdx'\n```\n",
		"Use `\nimport A from '/snippets/a.mdx'\n` here.\n",
		"{/*\nimport A from '/snippets/a.mdx' // note\n*/}\n",
	} {
		if got := importDeclarations(content); len(got) != 0 {
			t.Errorf("importDeclarations(%q) = %+v, want none", content, got)
		}
	}
}

// TestImportRecognizerAgreement is the drift guard: the import map binds
// exactly the names of the declarations section parsing masks and review
// reads, and masks exactly their lines, whatever the page looks like.
func TestImportRecognizerAgreement(t *testing.T) {
	ir := newImportRepo(t)
	rp, err := NewReusablePatternsFor(ReusableConfig{ImportMap: true})
	if err != nil {
		t.Fatal(err)
	}
	pages := []string{
		"import A from '/snippets/shared.mdx' // shared note\n\n## One\n\n<A />\n",
		"import '/snippets/s.css'\nimport A from '/snippets/shared.mdx'\n\n## One\n<A />\n",
		"import A from '/snippets/shared.mdx'; <A />\n\n# H\n",
		"import A from '/snippets/shared.mdx'; import B from '/snippets/other.mdx' /* x\n */\n\n# H\n<A /><B />\n",
		"import A from '/snippets/shared.mdx' and prose\nimport B from '/snippets/other.mdx';;\n\n# H\n",
		"import A from '/snippets/shared.mdx'; export const meta = {\n  title: 'x',\n}\n\n# H\n<A />\n",
		"{/*\nimport C from '/snippets/other.mdx'\n*/}\nimport A from '/snippets/shared.mdx'\n\n# H\n",
		"---\ntitle: x\n---\n\nimport {\n  A, // a\n  B as C,\n} from '/snippets/shared.mdx' // both\n\n# H\n<C />\n",
		"```mdx\nimport D from '/snippets/other.mdx'\n```\n\nimport A from '/snippets/shared.mdx'\n",
		"import '/snippets/s.css' // load `styles\nimport A from '/snippets/shared.mdx' // the ` other\n\n## One\n\n<A />\n",
		"import A from '/snippets/shared.mdx' // {/* oops\nimport B from '/snippets/other.mdx'\n\n# H\n",
		"\ufeffimport A from '/snippets/shared.mdx'\n\n## One\n\n<A />\n",
		"\ufeff---\ndescription: |\n  import B from '/snippets/other.mdx'\n---\nimport A from '/snippets/shared.mdx'\u00a0// a\n\n# H\n",
	}
	for i, content := range pages {
		decls := importDeclarations(content)
		wantNames := map[string]bool{}
		wantLines := map[int]bool{}
		for _, d := range decls {
			for _, b := range d.bindings {
				wantNames[b] = true
			}
			for line := d.startLine; line <= d.endLine; line++ {
				wantLines[line] = true
			}
		}
		page := ir.page(fmt.Sprintf("guides/agree-%d.mdx", i), content)
		gotNames := map[string]bool{}
		for name := range ir.rp.buildImportMap(page) {
			gotNames[name] = true
		}
		if !maps.Equal(gotNames, wantNames) {
			t.Errorf("page %d: import map binds %v, declarations bind %v", i, slices.Sorted(maps.Keys(gotNames)), slices.Sorted(maps.Keys(wantNames)))
		}
		if _, masked := maskImportDeclarations(content, importDeclarations(content)); !maps.Equal(masked, wantLines) {
			t.Errorf("page %d: masked lines %v, declaration lines %v", i, masked, wantLines)
		}
		leadLines := map[int]bool{}
		for _, d := range PageLead(content, true).Imports {
			for line := d.StartLine; line <= d.EndLine; line++ {
				leadLines[line] = true
			}
		}
		if !maps.Equal(leadLines, wantLines) {
			t.Errorf("page %d: review import lines %v, declaration lines %v", i, leadLines, wantLines)
		}
		// No section is dated by a masked line.
		for _, c := range ParseReviewSections(content, blameEveryLine(content, time.Now(), nil), rp) {
			for _, line := range c.Lines {
				if wantLines[line.LineNumber] {
					t.Errorf("page %d: section %s keeps masked line %d", i, c.Title, line.LineNumber)
				}
			}
		}
	}
}

// chunkView is the part of a section a recognizer regression states.
type chunkView struct {
	title      string
	start, end int
}

func viewChunks(chunks []Chunk) []chunkView {
	var out []chunkView
	for _, c := range chunks {
		out = append(out, chunkView{c.Title, c.StartLine, c.EndLine})
	}
	return out
}

// TestImportDeclarations_DeclarationTextOpensNoProseSpan is the regression
// test for Markdown spans opened inside a declaration: a backtick in one
// import's // comment paired with one on the next import line, and a "{/*" in
// a // comment opened an MDX comment to the end of the page, hiding the
// imports after them. A declaration's text is JavaScript and opens nothing;
// inline code and MDX comments in prose still hide, and fences still mask.
func TestImportDeclarations_DeclarationTextOpensNoProseSpan(t *testing.T) {
	se := declView{1, 1, nil, "/snippets/s.css"}
	a := func(line int) declView { return declView{line, line, []string{"A"}, "/snippets/a.mdx"} }
	b := func(line int) declView { return declView{line, line, []string{"B"}, "/snippets/b.mdx"} }
	for _, tc := range []struct {
		name, content string
		want          []declView
	}{
		{"backticks in two line comments", "import '/snippets/s.css' // load `styles\nimport A from '/snippets/a.mdx' // the ` other\n\n## One\n\n<A />\n",
			[]declView{se, a(2)}},
		{"backticks in block comments", "import '/snippets/s.css' /* `x */\nimport A from '/snippets/a.mdx' /* ` */\n",
			[]declView{se, a(2)}},
		{"backtick in a specifier", "import '/snippets/s`.css'\nimport A from '/snippets/a.mdx' // `\n",
			[]declView{{1, 1, nil, "/snippets/s`.css"}, a(2)}},
		{"MDX comment opener in a line comment", "import A from '/snippets/a.mdx' // {/* oops\nimport B from '/snippets/b.mdx'\n\n# H\n",
			[]declView{a(1), b(2)}},
		{"MDX comment opener in a block comment", "import A from '/snippets/a.mdx' /* {/* */\nimport B from '/snippets/b.mdx'\n",
			[]declView{a(1), b(2)}},
		{"MDX comment opener after an export", "import A from '/snippets/a.mdx'; export const x = '{/*'\nimport B from '/snippets/b.mdx'\n",
			[]declView{a(1), b(2)}},
		{"imports continuing a paragraph are text", "Use `x\nimport A from '/snippets/a.mdx' // y\n` here.\nimport B from '/snippets/b.mdx'\n",
			nil},
		{"an import after the paragraph", "Use `x\nimport A from '/snippets/a.mdx' // `\n\nimport B from '/snippets/b.mdx'\n",
			[]declView{b(4)}},
		{"MDX comment line hides", "{/* note\nimport A from '/snippets/a.mdx'\n*/}\nimport B from '/snippets/b.mdx'\n",
			[]declView{b(4)}},
		{"backtick in an MDX comment line", "{/* TODO: the ` key */}\nimport A from '/snippets/a.mdx' // or `\nimport B from '/snippets/b.mdx' // `\n",
			[]declView{a(2), b(3)}},
		{"prose spans after a declaration", "import A from '/snippets/a.mdx' // `\n\nUse `\nimport B from '/snippets/b.mdx'\n` here.\n",
			[]declView{a(1)}},
		{"fence after a declaration with a backtick", "import A from '/snippets/a.mdx' // `\n\n```mdx\nimport B from '/snippets/b.mdx'\n```\n",
			[]declView{a(1)}},
		// With no blank line, the fence is in the ESM block: MDX does not
		// compile the page, and nothing is bound.
		{"fence in a declaration's block", "import A from '/snippets/a.mdx' // `\n```mdx\nimport B from '/snippets/b.mdx'\n```\n",
			nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := viewDecls(importDeclarations(tc.content)); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("importDeclarations(%q)\n got %+v\nwant %+v", tc.content, got, tc.want)
			}
		})
	}

	// In a scan, the second import is masked and binds A: no "(preamble)".
	rp, err := NewReusablePatternsFor(ReusableConfig{ImportMap: true})
	if err != nil {
		t.Fatal(err)
	}
	content := "import '/snippets/s.css' // load `styles\nimport A from '/snippets/a.mdx' // the ` other\n\n## One\n\n<A />\n"
	if got, want := viewChunks(ParseChunks(content, blameEveryLine(content, time.Now(), nil), false, rp)), []chunkView{{"One", 4, 7}}; !reflect.DeepEqual(got, want) {
		t.Errorf("sections = %+v, want %+v", got, want)
	}
}

// TestImportDeclarations_ByteOrderMark is the regression test for a page
// saved with a UTF-8 byte order mark: the mark is not part of line 1, so a
// first-line import, frontmatter delimiter, heading or fence is recognized as
// it is without one.
func TestImportDeclarations_ByteOrderMark(t *testing.T) {
	const bom = "\ufeff"
	a := []declView{{1, 1, []string{"A"}, "/snippets/a.mdx"}}
	for _, tc := range []struct {
		name, content string
		want          []declView
	}{
		{"first-line import", bom + "import A from '/snippets/a.mdx'\n\n## One\n\n<A />\n", a},
		{"indented first-line import", bom + "  import A from '/snippets/a.mdx'\n", nil},
		{"frontmatter", bom + "---\ndescription: |\n  import B from '/snippets/b.mdx'\n---\nimport A from '/snippets/a.mdx'\n",
			[]declView{{5, 5, []string{"A"}, "/snippets/a.mdx"}}},
		{"fence", bom + "```mdx\nimport B from '/snippets/b.mdx'\n```\n", nil},
		{"only at offset 0", "\n" + bom + "import A from '/snippets/a.mdx'\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := viewDecls(importDeclarations(tc.content)); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("importDeclarations(%q)\n got %+v\nwant %+v", tc.content, got, tc.want)
			}
		})
	}

	rp, err := NewReusablePatternsFor(ReusableConfig{ImportMap: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, content string
		importMap     bool
		want          []chunkView
		lead          int
	}{
		{"import", bom + "import A from '/snippets/a.mdx'\n\n## One\n\n<A />\n", true, []chunkView{{"One", 3, 6}}, 0},
		{"imports only", bom + "import A from '/snippets/a.mdx'\n", true, nil, 0},
		{"frontmatter", bom + "---\ntitle: x\n# not a heading\n---\n\n# Title\n\nText.\n", false, []chunkView{{"Title", 6, 9}}, 5},
		{"heading", bom + "# Title\n\nText.\n\n## Two\n", false, []chunkView{{"Title", 1, 4}, {"Two", 5, 6}}, 0},
		{"headerless after frontmatter", bom + "---\ntitle: x\n---\n\nText.\n", false, []chunkView{{noHeaderTitle, 4, 6}}, 4},
	} {
		t.Run("sections/"+tc.name, func(t *testing.T) {
			p := rp
			if !tc.importMap {
				p = nil
			}
			if got := viewChunks(ParseChunks(tc.content, blameEveryLine(tc.content, time.Now(), nil), false, p)); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("sections = %+v, want %+v", got, tc.want)
			}
			if got := LeadLines(tc.content, tc.importMap); got != tc.lead {
				t.Errorf("LeadLines = %d, want %d", got, tc.lead)
			}
		})
	}
	// An imports-only page has no body after its imports: the mark is no text.
	if got := PageLead(bom+"import A from '/snippets/a.mdx'\n", true); !reflect.DeepEqual(got.ImportBlock, git.LineRange{Start: 1, End: 1}) {
		t.Errorf("PageLead import block = %+v, want lines 1-1", got.ImportBlock)
	}
}

// TestImportDeclarations_FrontmatterIsNotScanned is the regression test for
// an import-looking line inside frontmatter, such as an indented YAML block
// scalar: it is metadata, not a declaration, and binds nothing. The rule is
// section parsing's: a closed block opening on line 1.
func TestImportDeclarations_FrontmatterIsNotScanned(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		want          []declView
	}{
		{"YAML block scalar", "---\ndescription: |\n  import A from '/snippets/a.mdx'\n---\n# H\n", nil},
		{"YAML column one", "---\nimport A from '/snippets/a.mdx'\n---\n", nil},
		{"TOML", "+++\ndescription = '''\nimport A from '/snippets/a.mdx'\n'''\n+++\nimport B from '/snippets/b.mdx'\n",
			[]declView{{6, 6, []string{"B"}, "/snippets/b.mdx"}}},
		{"unterminated block is content", "---\nimport A from '/snippets/a.mdx'\n",
			[]declView{{2, 2, []string{"A"}, "/snippets/a.mdx"}}},
		{"crlf", "---\r\ndescription: |\r\n  import A from '/snippets/a.mdx'\r\n---\r\nimport B from '/snippets/b.mdx'\r\n",
			[]declView{{5, 5, []string{"B"}, "/snippets/b.mdx"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := viewDecls(importDeclarations(tc.content)); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("importDeclarations(%q)\n got %+v\nwant %+v", tc.content, got, tc.want)
			}
		})
	}
}

// TestImportDeclarations_ECMAScriptWhiteSpace is the regression test for
// whitespace between and after tokens: exactly ECMAScript's WhiteSpace is
// accepted (U+00A0, U+FEFF and every Space_Separator included). Its
// LineTerminators U+2028 and U+2029 separate tokens inside a statement, but
// after the statement — where JavaScript ends the line and Markdown does not —
// they leave the line unrecognized rather than masking the text after them.
func TestImportDeclarations_ECMAScriptWhiteSpace(t *testing.T) {
	a := []declView{{1, 1, []string{"A"}, "./a.mdx"}}
	for _, tc := range []struct {
		name, content string
		want          []declView
	}{
		{"no-break space before a comment", "import A from './a.mdx'\u00a0// nbsp\n", a},
		{"no-break space between tokens", "import A\u00a0from './a.mdx'\n", a},
		{"ideographic space", "import A\u3000from\u3000'./a.mdx'\u3000\n", a},
		{"thin and narrow no-break spaces", "import A\u202ffrom './a.mdx'\u205f\n", a},
		{"byte order mark mid-line", "import A from './a.mdx'\ufeff;\n", a},
		{"vertical tab and form feed", "import A\vfrom\f'./a.mdx'\n", a},
		{"line separator between tokens", "import A\u2028from './a.mdx'\n", a},
		{"paragraph separator in named imports", "import {\u2029A } from './a.mdx'\n", a},
		{"line separator after the statement", "import A from './a.mdx'\u2028\n", a},
		{"any whitespace after the keyword later in a block", "import B from './b.mdx'\nimport\u00a0A from './a.mdx'\n",
			[]declView{{1, 1, []string{"B"}, "./b.mdx"}, {2, 2, []string{"A"}, "./a.mdx"}}},

		{"no-break space after the keyword", "import\u00a0A from './a.mdx'\n", nil},
		{"ideographic space after the keyword", "import\u3000A from './a.mdx'\n", nil},
		{"tab after the keyword", "import\tA from './a.mdx'\n", nil},
		{"zero-width space is no whitespace", "import\u200bA from './a.mdx'\n", nil},
		{"next line is no whitespace", "import A from './a.mdx'\u0085\n", nil},
		{"paragraph separator before JSX", "import A from './a.mdx'\u2029<A />\n", nil},
		{"line separator ends a line comment", "import A from './a.mdx' // note\u2028<A />\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := viewDecls(importDeclarations(tc.content)); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("importDeclarations(%q)\n got %+v\nwant %+v", tc.content, got, tc.want)
			}
		})
	}
}

func TestUnescapeJS(t *testing.T) {
	for in, want := range map[string]string{
		`./plain.mdx`:           "./plain.mdx",
		`./it\'s é.mdx`:         "./it's é.mdx",
		`.\/\x43\u0061\u{72}d`:  "./Card",
		`\uD83D\uDE80\u{1F680}`: "🚀🚀",
		`a\tb\0\\`:              "a\tb\x00\\",
		"a\\\nb":                "ab",
		// Not JavaScript: left as written.
		`\x4`: `\x4`, `\xZZ`: `\xZZ`, `\u12`: `\u12`, `\u{41`: `\u{41`, `\u{110000}`: `\u{110000}`,
		`\1`: `\1`, `\9`: `\9`, `\01`: `\01`, `./a\08.mdx`: `./a\08.mdx`,
	} {
		if got := unescapeJS(in); got != want {
			t.Errorf("unescapeJS(%q) = %q, want %q", in, got, want)
		}
	}
}
