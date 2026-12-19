package parser

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"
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
		{"import attributes", "import data from './d.json' with { type: 'json' } // data\n",
			[]declView{{1, 1, []string{"data"}, "./d.json"}}},
		{"attributes over lines", "import data from './d.json' with {\n  \"type\": 'json',\n};\n",
			[]declView{{1, 3, []string{"data"}, "./d.json"}}},
		{"empty attributes", "import '/s.css' with {}\n", []declView{{1, 1, nil, "/s.css"}}},
		{"escaped quote in specifier", "import A from './a\\'b.mdx'\n", []declView{{1, 1, []string{"A"}, "./a\\'b.mdx"}}},
		{"indented", "  import A from '/snippets/a.mdx'\n", []declView{a(1, 1)}},
		{"export after semicolon", "import A from '/snippets/a.mdx'; export const meta = { a: 1 } // m\n", []declView{a(1, 1)}},
		{"export after a chain", "import '/s.css'; import A from '/snippets/a.mdx'; export { A }\n",
			[]declView{{1, 1, nil, "/s.css"}, a(1, 1)}},

		{"jsx after semicolon", "import A from '/snippets/a.mdx'; <A />\n", nil},
		{"prose after semicolon", "import A from '/snippets/a.mdx'; then read on\n", nil},
		{"prose without semicolon", "import A from '/snippets/a.mdx' and more\n", nil},
		{"two semicolons", "import A from '/snippets/a.mdx';;\n", nil},
		{"export without a semicolon", "import A from '/snippets/a.mdx' export const x = 1\n", nil},
		{"assert attributes", "import data from './d.json' assert { type: 'json' }\n", nil},
		{"two statements without a semicolon", "import A from '/snippets/a.mdx' import B from '/snippets/b.mdx'\n", nil},
		{"incomplete second statement", "import A from '/snippets/a.mdx'; import B\n", nil},
		{"text after a multi-line block comment", "import A from '/snippets/a.mdx' /* a\n b */ text\n", nil},
		{"unterminated block comment", "import A from '/snippets/a.mdx' /* never closed\n", nil},
		{"malformed attributes", "import A from '/snippets/a.mdx' with care\n", nil},
		{"attribute without a value", "import A from '/snippets/a.mdx' with { type }\n", nil},
		{"attribute value not a string", "import A from '/snippets/a.mdx' with { type: json }\n", nil},
		{"attribute key not a name", "import A from '/snippets/a.mdx' with { 1: 'json' }\n", nil},
		{"unclosed attributes", "import A from '/snippets/a.mdx' with { type: 'json'\n", nil},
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

// TestImportDeclarations_Hidden keeps imports that do not render out: in a
// fence, inside a multi-line inline code span, or inside an MDX comment.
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
		if _, masked := maskImports(content); !maps.Equal(masked, wantLines) {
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
