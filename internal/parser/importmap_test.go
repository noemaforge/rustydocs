package parser

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/config"
	"github.com/noemaforge/rustydocs/internal/git"
	"github.com/noemaforge/rustydocs/internal/testutil"
)

// TestImportedSymbols covers the bindings each import clause form introduces,
// and that a malformed clause is no declaration rather than a guess.
func TestImportedSymbols(t *testing.T) {
	tests := []struct {
		name   string
		clause string
		want   []string
		ok     bool
	}{
		{"default", "Button", []string{"Button"}, true},
		{"named one", "{ Alpha }", []string{"Alpha"}, true},
		{"named several", "{ Alpha, Beta, Gamma }", []string{"Alpha", "Beta", "Gamma"}, true},
		{"named with alias", "{ Alpha as A, Beta }", []string{"A", "Beta"}, true},
		{"default plus named", "Default, { Alpha }", []string{"Alpha", "Default"}, true},
		{"default plus namespace", "Default, * as NS", []string{"Default", "NS"}, true},
		{"namespace alias", "* as NS", []string{"NS"}, true},
		{"named multiline", "{\n\tAlpha,\n\tBeta,\n}", []string{"Alpha", "Beta"}, true},
		{"trailing comma", "{ Alpha, }", []string{"Alpha"}, true},
		{"string import name", "{ \"a-b\" as AB }", []string{"AB"}, true},
		{"comments between tokens", "/* c */ { Alpha, // first\n Beta /* b */ }", []string{"Alpha", "Beta"}, true},
		{"unicode identifier", "{ Ünïcode }", []string{"Ünïcode"}, true},
		{"empty braces", "{}", nil, true},
		{"bare star", "*", nil, false},
		{"junk", "{ 1nvalid, ok }", nil, false},
		{"string name without alias", "{ \"a-b\" }", nil, false},
		{"two defaults", "A, B", nil, false},
		{"prose", "the thing", nil, false},
		{"empty", "", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			decls := importDeclarations("import " + tt.clause + " from './x.mdx'\n")
			if (len(decls) == 1) != tt.ok {
				t.Fatalf("declarations = %+v, want recognized %v", decls, tt.ok)
			}
			var got []string
			if tt.ok {
				got = append(got, decls[0].bindings...)
			}
			sort.Strings(got)
			want := append([]string(nil), tt.want...)
			sort.Strings(want)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("bindings of %q = %v, want %v", tt.clause, got, want)
			}
		})
	}
}

// TestIsImportableContent pins the load-bearing rule of #68: .md and .mdx are
// followed, every other asset kind is skipped, and a package specifier is never
// mistaken for an extensionless file.
func TestIsImportableContent(t *testing.T) {
	content := []string{
		"/snippets/a.mdx", "./b.md", "../c.MDX", "/snippets/deep/d.mdx", "./no-extension",
	}
	for _, ref := range content {
		if !isImportableContent(ref) {
			t.Errorf("isImportableContent(%q) = false, want true", ref)
		}
	}
	notContent := []string{
		"/snippets/yaml-table.jsx", "./widget.js", "/styles/main.css",
		"/snippets/a.tsx", "./data.json", "/img/x.svg",
	}
	for _, ref := range notContent {
		if isImportableContent(ref) {
			t.Errorf("isImportableContent(%q) = true, want false", ref)
		}
	}
	for _, ref := range []string{"react", "@mintlify/components", "@astrojs/starlight/components"} {
		if !isBareModuleSpecifier(ref) {
			t.Errorf("isBareModuleSpecifier(%q) = false, want true", ref)
		}
	}
	for _, ref := range []string{"/snippets/a.mdx", "./a.mdx", "../a.mdx"} {
		if isBareModuleSpecifier(ref) {
			t.Errorf("isBareModuleSpecifier(%q) = true, want false", ref)
		}
	}
}

// importRepo builds a Mintlify-shaped repository: a root with snippets/, a
// page directory, and distinct commit dates per file so a folded date is
// attributable to exactly one of them.
//
// Naming rule for these fixtures: a test that asserts a symbol must NOT
// resolve has to pick a symbol that cannot case-collide with any file below,
// because "Shared" and snippets/shared.mdx are the same path on a
// case-insensitive filesystem and such a test would then be asserting the
// resolver's case rules rather than its own subject. Resolution is case-exact
// on every platform (see caseExactUnder and TestResolveDirectPath_CaseExact),
// so the collision no longer decides the outcome — but a test whose intent
// depends on that second mechanism is a test that says two things at once.
type importRepo struct {
	repo        *testutil.Repo
	root        string
	rp          *ReusablePatterns
	snippetDate time.Time
	otherDate   time.Time
	jsxDate     time.Time
}

func newImportRepo(t *testing.T) *importRepo {
	t.Helper()
	repo := testutil.NewRepo(t)
	ir := &importRepo{
		repo:        repo,
		root:        repo.Dir,
		snippetDate: time.Date(2024, 3, 10, 9, 0, 0, 0, time.UTC),
		otherDate:   time.Date(2024, 7, 21, 9, 0, 0, 0, time.UTC),
		jsxDate:     time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC),
	}
	repo.Commit(ir.snippetDate, "snippets", map[string]string{
		"docs.json":                `{"name":"x","navigation":[]}`,
		"snippets/shared.mdx":      "shared body\n",
		"snippets/other.mdx":       "other body\n",
		"snippets/legacy.md":       "legacy body\n",
		"guides/local-partial.mdx": "local body\n",
	})
	repo.Commit(ir.otherDate, "touch other", map[string]string{
		"snippets/other.mdx": "other body, revised\n",
	})
	// The React component is by far the newest file, so any test that wrongly
	// followed a .jsx import would show its date and be caught.
	repo.Commit(ir.jsxDate, "restyle component", map[string]string{
		"snippets/yaml-table.jsx": "export const YamlTable = () => null;\n",
	})
	ir.rp = newPathRP(t, repo.Dir)
	return ir
}

// page writes an uncommitted page and returns its absolute path. Its own
// history does not matter: these tests ask what its *imports* resolve to.
func (ir *importRepo) page(rel, body string) string {
	return ir.repo.Write(rel, body)
}

// TestResolveReusable_ImportMap is the core table: what each import form and
// each usage resolves to, and — just as important — what is skipped rather than
// reported broken (#68).
func TestResolveReusable_ImportMap(t *testing.T) {
	ir := newImportRepo(t)

	page := ir.page("guides/page.mdx", `---
title: Guide
---

import Shared from "/snippets/shared.mdx";
import { Other } from "/snippets/other.mdx";
import { Alpha, Beta } from "/snippets/shared.mdx";
import Legacy from "/snippets/legacy.md";
import Local from "./local-partial.mdx";
import Renamed from "/snippets/other.mdx";
import { YamlTable } from "/snippets/yaml-table.jsx";
import Widget from "/snippets/widget.js";
import "/styles/main.css";
import { Card } from "@mintlify/components";
import Gone from "/snippets/missing.mdx";
import Unused from "/snippets/shared.mdx";

# Heading

<Shared />
<Other />
<Card title="x" />
`)

	tests := []struct {
		name string
		ref  string
		want Resolution
		date *time.Time
	}{
		{"default import", "Shared", ResolutionResolved, &ir.snippetDate},
		{"named import", "Other", ResolutionResolved, &ir.otherDate},
		{"first of several named symbols", "Alpha", ResolutionResolved, &ir.snippetDate},
		{"second of several named symbols", "Beta", ResolutionResolved, &ir.snippetDate},
		{"md import", "Legacy", ResolutionResolved, &ir.snippetDate},
		{"page-relative import", "Local", ResolutionResolved, &ir.snippetDate},
		{"two symbols for one file", "Renamed", ResolutionResolved, &ir.otherDate},
		// Imported but never used: resolvable on demand, and simply never asked
		// about by a section, which is why nothing below asserts a usage.
		{"unused import still resolves", "Unused", ResolutionResolved, &ir.snippetDate},

		// The rule the issue exists for.
		{"jsx import skipped", "YamlTable", ResolutionSkipped, nil},
		{"js import skipped", "Widget", ResolutionSkipped, nil},
		{"package import skipped", "Card", ResolutionSkipped, nil},
		// A component used but never imported: a layout built-in, not an
		// include.
		{"unimported component skipped", "Tabs", ResolutionSkipped, nil},
		{"another unimported component", "Accordion", ResolutionSkipped, nil},

		// A content import that names no file is a genuine defect.
		{"missing content import", "Gone", ResolutionUnresolved, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info, res := ResolveReusable(tt.ref, page, ir.rp)
			if res != tt.want {
				t.Fatalf("ResolveReusable(%q) resolution = %v, want %v", tt.ref, res, tt.want)
			}
			if tt.date == nil {
				if info != nil {
					t.Fatalf("ResolveReusable(%q) = %+v, want nil info", tt.ref, info)
				}
				return
			}
			if info == nil {
				t.Fatalf("ResolveReusable(%q) = nil info, want a date", tt.ref)
			}
			if !info.LastModified.Equal(*tt.date) {
				t.Errorf("ResolveReusable(%q) date = %s, want %s",
					tt.ref, info.LastModified, *tt.date)
			}
		})
	}

	// The .jsx file really is the newest thing in the repo, so "skipped" is
	// load-bearing rather than incidental: following it would have changed
	// every answer above.
	jsx, err := git.GetFileLastModified(ir.repo.Path("snippets/yaml-table.jsx"))
	if err != nil || jsx == nil {
		t.Fatalf("yaml-table.jsx should have history: %v", err)
	}
	if !jsx.LastModified.After(ir.otherDate) {
		t.Fatal("fixture no longer makes the component the newest file")
	}
}

// TestResolveReusable_SnippetAndImportTogether pins the layering: the import
// map sits on top of the existing path resolver, so <Snippet file="…" /> keeps
// resolving on the very same page as imports (#68).
func TestResolveReusable_SnippetAndImportTogether(t *testing.T) {
	ir := newImportRepo(t)
	page := ir.page("guides/mixed.mdx", `import Shared from "/snippets/shared.mdx";

# Mixed

<Shared />
<Snippet file="other.mdx" />
`)

	body, err := os.ReadFile(page)
	if err != nil {
		t.Fatal(err)
	}
	refs := FindReusables(string(body), ir.rp)
	// Both kinds of reference are detected: the snippet path and the symbol.
	for _, want := range []string{"other.mdx", "Shared"} {
		if !contains(refs, want) {
			t.Errorf("FindReusables = %v, missing %q", refs, want)
		}
	}

	shared, res := ResolveReusable("Shared", page, ir.rp)
	if res != ResolutionResolved || shared == nil || !shared.LastModified.Equal(ir.snippetDate) {
		t.Errorf("import symbol: %v %+v", res, shared)
	}
	// A bare snippet path resolves under <root>/snippets/, unchanged by #68.
	snip, res := ResolveReusable("other.mdx", page, ir.rp)
	if res != ResolutionResolved || snip == nil || !snip.LastModified.Equal(ir.otherDate) {
		t.Errorf("snippet path: %v %+v", res, snip)
	}
}

// TestResolveReusable_ImportMapOffKeepsOldBehaviour checks that the layer is
// opt-in: with ImportMap disabled (every profile but mintlify and starlight
// today) a
// component capture is still an unresolved reference, so hugo's reporting is
// untouched.
func TestResolveReusable_ImportMapOffKeepsOldBehaviour(t *testing.T) {
	ir := newImportRepo(t)
	// SharedPartial, not Shared: the symbol must not double as a file name in
	// the fixture, or "stays unresolved" could pass for the wrong reason.
	page := ir.page("guides/off.mdx",
		"import SharedPartial from \"/snippets/shared.mdx\";\n\n<SharedPartial />\n")

	rp, err := NewReusablePatternsFor(ReusableConfig{
		Patterns:   mintlifyPatternStrings,
		Extensions: []string{".mdx", ".md"},
		Root:       ir.root,
		Resolver:   config.ResolverPath,
		ImportMap:  false,
	})
	if err != nil {
		t.Fatal(err)
	}
	info, res := ResolveReusable("SharedPartial", page, rp)
	if info != nil || res != ResolutionUnresolved {
		t.Errorf("without the import map, a symbol must stay unresolved; got %v %+v", res, info)
	}
}

// TestCalculateSectionStaleness_ImportFolding is the point of the whole
// feature: an imported snippet's date folds into the freshness of the section
// that renders it, and a skipped .jsx import does not.
func TestCalculateSectionStaleness_ImportFolding(t *testing.T) {
	ir := newImportRepo(t)
	page := ir.page("guides/fold.mdx", `import Other from "/snippets/other.mdx";
import { YamlTable } from "/snippets/yaml-table.jsx";

# Folding

<Other />
<YamlTable />
`)

	oldLine := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	section := &Chunk{
		Title:     "Folding",
		Reusables: FindReusables("<Other />\n<YamlTable />\n", ir.rp),
		Lines:     []git.LineInfo{{LineNumber: 1, Timestamp: oldLine}},
	}
	got := CalculateSectionStaleness(section, page, ir.rp)
	if got == nil {
		t.Fatal("CalculateSectionStaleness = nil")
	}
	if !got.Equal(ir.otherDate) {
		t.Errorf("effective date = %s, want the imported snippet's %s "+
			"(the .jsx component's %s must not be folded in)",
			got, ir.otherDate, ir.jsxDate)
	}
}

// TestDisplayName_ImportedSymbol checks the reporting label: an imported
// snippet is reported under its path relative to the project root, not under
// the local symbol, which differs per page.
func TestDisplayName_ImportedSymbol(t *testing.T) {
	ir := newImportRepo(t)
	page := ir.page("guides/name.mdx", `import Alias from "/snippets/shared.mdx";
import Fresh from "./brand-new.mdx";
import { YamlTable } from "/snippets/yaml-table.jsx";
`)
	// An uncommitted snippet: resolvable, but with no git info to derive a
	// path from, so the label has to come from the import map.
	ir.page("guides/brand-new.mdx", "new\n")

	info, _ := ResolveReusable("Alias", page, ir.rp)
	if got := ir.rp.DisplayName("Alias", page, info); got != "snippets/shared.mdx" {
		t.Errorf("DisplayName(committed import) = %q, want snippets/shared.mdx", got)
	}
	if got := ir.rp.DisplayName("Fresh", page, nil); got != "guides/brand-new.mdx" {
		t.Errorf("DisplayName(uncommitted import) = %q, want guides/brand-new.mdx", got)
	}
	// A skipped import names no file, so the raw capture stays.
	if got := ir.rp.DisplayName("YamlTable", page, nil); got != "YamlTable" {
		t.Errorf("DisplayName(skipped import) = %q, want the raw capture", got)
	}
}

// TestImportMap_UnreadablePageIsEmpty covers the degenerate inputs: a page that
// cannot be read, and no source file at all. Both mean "nothing was imported",
// so every component on them is out of scope rather than broken.
func TestImportMap_UnreadablePageIsEmpty(t *testing.T) {
	ir := newImportRepo(t)
	for _, src := range []string{"", filepath.Join(ir.root, "does-not-exist.mdx")} {
		if got := ir.rp.importsFor(src); len(got) != 0 {
			t.Errorf("importsFor(%q) = %v, want empty", src, got)
		}
		// SharedPartial for the same reason as above: no fixture file can be
		// mistaken for it under any case-folding rule.
		if _, res := ResolveReusable("SharedPartial", src, ir.rp); res != ResolutionSkipped {
			t.Errorf("ResolveReusable with source %q = %v, want ResolutionSkipped", src, res)
		}
	}
}

// TestImportMap_Memoized checks that the map is built once per source file: it
// is read from disk, and a section-by-section rebuild would re-read the page
// for every reference on it.
func TestImportMap_Memoized(t *testing.T) {
	ir := newImportRepo(t)
	page := ir.page("guides/memo.mdx", "import Shared from \"/snippets/shared.mdx\";\n")

	first := ir.rp.importsFor(page)
	second := ir.rp.importsFor(page)
	if len(first) != 1 {
		t.Fatalf("importsFor = %v, want one symbol", first)
	}
	if reflect.ValueOf(first).Pointer() != reflect.ValueOf(second).Pointer() {
		t.Error("importsFor rebuilt the map instead of memoizing it")
	}
}

// contains reports whether needle is in haystack.
func contains(haystack []string, needle string) bool {
	for _, h := range haystack {
		if h == needle {
			return true
		}
	}
	return false
}

// TestResolveReusable_BrokenSnippetCaptureIsNeverSkipped is the regression test
// for the provenance rule (#68 review). <Snippet file="AlsoMissing" /> captures
// a name that is capitalised, extensionless and separator-free — exactly the
// shape isComponentSymbol calls a component — but it came out of an *include*
// pattern, and the path resolver supports that spelling through its
// .mdx/.md/index.* fallback. Classifying it skipped made a broken include
// vanish from the report, the unresolved count and the stderr note alike, which
// is a regression against shipped #7.
func TestResolveReusable_BrokenSnippetCaptureIsNeverSkipped(t *testing.T) {
	ir := newImportRepo(t)
	body := `# Broken

<Snippet file="AlsoMissing" />
<Snippet file="also-missing" />
<Card title="a built-in" />
`
	page := ir.page("guides/broken.mdx", body)

	// Detection is what establishes provenance, exactly as the analyzer does it.
	refs := FindReusables(body, ir.rp)
	for _, want := range []string{"AlsoMissing", "also-missing", "Card"} {
		if !contains(refs, want) {
			t.Fatalf("FindReusables = %v, missing %q", refs, want)
		}
	}

	// Both broken snippet captures are unresolved, whatever their casing.
	for _, ref := range []string{"AlsoMissing", "also-missing"} {
		info, res := ResolveReusable(ref, page, ir.rp)
		if res != ResolutionUnresolved || info != nil {
			t.Errorf("ResolveReusable(%q) = %v %+v, want ResolutionUnresolved and nil info",
				ref, res, info)
		}
	}
	// The component capture on the same page is still skipped: the fix is about
	// provenance, not about giving up the rule that keeps <Card /> out (#68).
	if _, res := ResolveReusable("Card", page, ir.rp); res != ResolutionSkipped {
		t.Errorf("ResolveReusable(Card) = %v, want ResolutionSkipped", res)
	}

	// An extensionless snippet that *does* exist still resolves, so the case
	// above is about brokenness and not about extensionless captures at large.
	if _, res := ResolveReusable("shared", page, ir.rp); res != ResolutionResolved {
		t.Errorf("ResolveReusable(shared) = %v, want ResolutionResolved", res)
	}
}

// TestBuildImportMap_FencedCodeIsNotAnImport pins the fence rule (#68 review).
// An import shown as an example inside a fence is documentation about an
// import, not one; following it folds a file's commit date into the section and
// makes the page look *fresher* than it is, which is the one direction the
// import map must never fail in.
func TestBuildImportMap_FencedCodeIsNotAnImport(t *testing.T) {
	ir := newImportRepo(t)

	tests := []struct {
		name string
		body string
		// want maps a symbol to the path its import resolved to; a symbol
		// absent from the map must be absent from the import map too.
		want map[string]string
	}{
		{
			name: "import inside a fence is ignored",
			body: "# Page\n\n```mdx\nimport Shared from \"/snippets/shared.mdx\";\n```\n\n<Shared />\n",
			want: map[string]string{},
		},
		{
			name: "tilde fence",
			body: "~~~mdx\nimport Shared from \"/snippets/shared.mdx\";\n~~~\n",
			want: map[string]string{},
		},
		{
			name: "list continuation fence does not hide import after container",
			body: "- Example\n\n    ```mdx\n    import Decoy from \"/snippets/other.mdx\";\n    ```\n\nimport Shared from \"/snippets/shared.mdx\";\n",
			want: map[string]string{"Shared": "snippets/shared.mdx"},
		},
		{
			name: "unclosed quote fence ends with quote container",
			body: "> ```mdx\n> example\nimport Shared from \"/snippets/shared.mdx\";\n",
			want: map[string]string{"Shared": "snippets/shared.mdx"},
		},
		{
			name: "ending nested quote retains list fence context",
			body: "10. > Quoted note\n\n    ```mdx\n    import Decoy from \"/snippets/other.mdx\";\n    ```\n\nimport Shared from \"/snippets/shared.mdx\";\n",
			want: map[string]string{"Shared": "snippets/shared.mdx"},
		},
		{
			name: "indented fence",
			body: "Text:\n\n   ```\n   import Shared from \"/snippets/shared.mdx\";\n   ```\n",
			want: map[string]string{},
		},
		{
			name: "decoy in a fence does not shadow the real import below",
			body: "```mdx\nimport Shared from \"/snippets/other.mdx\";\n```\n\n" +
				"import Shared from \"/snippets/shared.mdx\";\n\n<Shared />\n",
			want: map[string]string{"Shared": "snippets/shared.mdx"},
		},
		{
			name: "an unclosed fence swallows the rest of the page",
			body: "```mdx\nimport Shared from \"/snippets/shared.mdx\";\n\nstill inside the fence\n",
			want: map[string]string{},
		},
		{
			name: "an import immediately after a closed fence still works",
			body: "```\nnot code we read\n```\nimport Shared from \"/snippets/shared.mdx\";\n",
			want: map[string]string{"Shared": "snippets/shared.mdx"},
		},
		{
			name: "a longer closing fence closes it",
			body: "```mdx\nimport Decoy from \"/snippets/other.mdx\";\n`````\n\n" +
				"import Shared from \"/snippets/shared.mdx\";\n",
			want: map[string]string{"Shared": "snippets/shared.mdx"},
		},
		{
			name: "a shorter run does not close a longer fence",
			body: "````mdx\nimport Decoy from \"/snippets/other.mdx\";\n```\n" +
				"import Shared from \"/snippets/shared.mdx\";\n",
			want: map[string]string{},
		},
		{
			name: "a fence of the other character does not close it",
			body: "```mdx\nimport Decoy from \"/snippets/other.mdx\";\n~~~\n" +
				"import Shared from \"/snippets/shared.mdx\";\n",
			want: map[string]string{},
		},
	}

	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A fresh page per case: the import map is memoized per source file.
			page := ir.page(fmt.Sprintf("guides/fence-%d.mdx", i), tt.body)
			got := ir.rp.importsFor(page)
			if len(got) != len(tt.want) {
				t.Fatalf("importsFor = %+v, want %d entr(ies) %v", got, len(tt.want), tt.want)
			}
			for sym, rel := range tt.want {
				target, ok := got[sym]
				if !ok {
					t.Fatalf("importsFor = %+v, missing %q", got, sym)
				}
				if target.path != ir.repo.Path(rel) {
					t.Errorf("%q resolved to %q, want %q", sym, target.path, ir.repo.Path(rel))
				}
			}
		})
	}
}

func TestBuildImportMap_MDXCommentsAreNotImports(t *testing.T) {
	ir := newImportRepo(t)
	page := ir.repo.Write("docs/page.mdx", `{/*
import Commented from "../snippets/shared.mdx";
import AlsoCommented from "../snippets/other.mdx";
*/}

import Real from "../snippets/shared.mdx";

# Guide

<Commented /><AlsoCommented /><Real />
`)

	m := ir.rp.buildImportMap(page)
	if _, ok := m["Commented"]; ok {
		t.Fatalf("multiline comment import was bound: %+v", m["Commented"])
	}
	if _, ok := m["AlsoCommented"]; ok {
		t.Fatalf("single-line comment import was bound: %+v", m["AlsoCommented"])
	}
	want := filepath.Join(ir.root, "snippets", "shared.mdx")
	if got, ok := m["Real"]; !ok || got.path != want || got.skipped {
		t.Fatalf("real import = %+v, present=%v; want %q", got, ok, want)
	}
}

func TestBuildImportMap_CodeSpansDoNotStartMDXComments(t *testing.T) {
	ir := newImportRepo(t)
	for i, tc := range []struct {
		name    string
		prefix  string
		comment string
	}{
		{name: "single backtick", prefix: "Use `{/*` to open a comment.\n"},
		{name: "matching runs", prefix: "Use `` `{/*` `` to show backticks.\n"},
		{name: "longer interior run", prefix: "Use ` `` {/* ` in code.\n"},
		{name: "multiline span", prefix: "Use `a\n{/*\nb` in code.\n"},
		{name: "backslash inside span", prefix: "Use `{/* \\` in code.\n"},
		{name: "escaped backslash", prefix: "Use \\\\`{/*` in code.\n"},
		{name: "unmatched backtick", prefix: "An unmatched ` is literal.\n"},
		{name: "escaped backtick", prefix: "An escaped \\` is literal.\n", comment: "{/* `\nimport Commented from \"/snippets/other.mdx\";\n*/}"},
		{name: "fenced opener", prefix: "```mdx\n{/* `\n```\n"},
		{name: "tilde fenced opener", prefix: "~~~mdx\n{/* `\n~~~\n"},
		{name: "span cannot close in fence", prefix: "An unmatched `.\n```mdx\n`\n{/*\n```\n", comment: "{/* `\nimport Commented from \"/snippets/other.mdx\";\n*/}"},
		{name: "span cannot cross blank line", prefix: "An unmatched `.\n \t\n", comment: "{/* `\nimport Commented from \"/snippets/other.mdx\";\n*/}"},
		{name: "original CRLF and UTF-8 offsets", prefix: "---\r\ntitle: Guide\r\n---\r\nUse `é {/*`.\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			comment := tc.comment
			if comment == "" {
				comment = "{/*\nimport Commented from \"/snippets/other.mdx\";\n*/}"
			}
			body := tc.prefix + comment + "\nimport Real from \"/snippets/shared.mdx\";\n"
			page := ir.page(fmt.Sprintf("guides/code-span-%d.mdx", i), body)
			m := ir.rp.buildImportMap(page)
			want := ir.repo.Path("snippets/shared.mdx")
			if got, ok := m["Real"]; len(m) != 1 || !ok || got.path != want || got.skipped {
				t.Fatalf("imports = %+v, want only Real resolving to %q", m, want)
			}
		})
	}
}

func TestBuildImportMap_FrontmatterDoesNotStartMDXComment(t *testing.T) {
	ir := newImportRepo(t)
	for _, tc := range []struct {
		name        string
		frontmatter string
	}{
		{name: "YAML", frontmatter: "---\ntitle: \"{/*\"\n---\n"},
		{name: "TOML", frontmatter: "+++\ntitle = \"{/*\"\n+++\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := ir.repo.Write("docs/frontmatter-"+tc.name+".mdx", tc.frontmatter+`import Real from "../snippets/shared.mdx";

# Guide

<Real />
`)
			m := ir.rp.buildImportMap(page)
			want := filepath.Join(ir.root, "snippets", "shared.mdx")
			if got, ok := m["Real"]; !ok || got.path != want || got.skipped {
				t.Fatalf("real import = %+v, present=%v; want %q", got, ok, want)
			}
		})
	}
}

func TestBuildImportMap_InlineCodeDoesNotStartMDXComment(t *testing.T) {
	ir := newImportRepo(t)
	tests := []struct {
		name string
		body string
	}{
		{
			name: "single backtick span",
			body: "Literal `{/* code` opener.\n\nimport Real from \"../snippets/shared.mdx\";\n",
		},
		{
			name: "multiline multi-backtick span",
			body: "Literal ``{/* code\nstill code`` opener.\n\nimport Real from \"../snippets/shared.mdx\";\n",
		},
		{
			name: "four-backtick span",
			body: "Literal ````{/* code```` opener.\n\nimport Real from \"../snippets/shared.mdx\";\n",
		},
		{
			name: "unmatched run leaves JSX comments active",
			body: "Literal ` unmatched opener.\n{/*\nimport Commented from \"../snippets/other.mdx\";\n*/}\nimport Real from \"../snippets/shared.mdx\";\n",
		},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			page := ir.repo.Write(fmt.Sprintf("docs/inline-%d.mdx", i), tc.body+"\n# Guide\n\n<Real /><Commented />\n")
			m := ir.rp.buildImportMap(page)
			if _, ok := m["Commented"]; ok {
				t.Fatalf("commented import was bound: %+v", m["Commented"])
			}
			want := filepath.Join(ir.root, "snippets", "shared.mdx")
			if got, ok := m["Real"]; !ok || got.path != want || got.skipped {
				t.Fatalf("real import = %+v, present=%v; want %q", got, ok, want)
			}
		})
	}
}

func TestBuildImportMap_EscapedBackticksAndJSXComments(t *testing.T) {
	ir := newImportRepo(t)
	tests := []struct {
		name string
		body string
	}{
		{
			name: "escaped single ticks leave comment active",
			body: "Literal \\` opener.\n{/*\nimport Foo from \"../snippets/other.mdx\";\n*/}\n\\` closer.\n\nimport Real from \"../snippets/shared.mdx\";\n",
		},
		{
			name: "even backslashes do not escape delimiter",
			body: "Literal \\\\`{/* inline code` opener.\n\nimport Real from \"../snippets/shared.mdx\";\n\n{/*\nimport Commented from \"../snippets/other.mdx\";\n*/}\n",
		},
		{
			name: "backslash does not escape closer inside code span",
			body: "Literal `{/* inline \\` closer.\n\nimport Real from \"../snippets/shared.mdx\";\n\n{/*\nimport Commented from \"../snippets/other.mdx\";\n*/}\n",
		},
		{
			name: "escaped multi-run leaves remaining delimiter",
			body: "Literal \\``{/* inline code` opener.\n\nimport Real from \"../snippets/shared.mdx\";\n\n{/*\nimport Commented from \"../snippets/other.mdx\";\n*/}\n",
		},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			page := ir.repo.Write(fmt.Sprintf("docs/escaped-%d.mdx", i), tc.body+"\n# Guide\n\n<Foo /><Real /><Commented />\n")
			m := ir.rp.buildImportMap(page)
			if _, ok := m["Foo"]; ok {
				t.Fatalf("import inside escaped JSX comment was bound: %+v", m["Foo"])
			}
			if _, ok := m["Commented"]; ok {
				t.Fatalf("import inside JSX comment was bound: %+v", m["Commented"])
			}
			want := filepath.Join(ir.root, "snippets", "shared.mdx")
			if got, ok := m["Real"]; !ok || got.path != want || got.skipped {
				t.Fatalf("real import = %+v, present=%v; want %q", got, ok, want)
			}
		})
	}
}

func TestBuildImportMap_ImportInsideInlineCodeIsSkipped(t *testing.T) {
	ir := newImportRepo(t)
	page := ir.repo.Write("docs/inline-import.mdx", "`{/*\nimport Fake from \"../snippets/other.mdx\";\n*/}`\n\nimport Real from \"../snippets/shared.mdx\";\n\n# Guide\n\n<Fake /><Real />\n")
	m := ir.rp.buildImportMap(page)
	if _, ok := m["Fake"]; ok {
		t.Fatalf("inline-code import was bound: %+v", m["Fake"])
	}
	want := filepath.Join(ir.root, "snippets", "shared.mdx")
	if got, ok := m["Real"]; !ok || got.path != want || got.skipped {
		t.Fatalf("later real import = %+v, present=%v; want %q", got, ok, want)
	}
}

// TestCalculateSectionStaleness_FencedImportDoesNotRefresh is the fence rule
// stated as the harm it prevents: a page whose only content is a code sample
// showing an import must not inherit the imported file's freshness.
func TestCalculateSectionStaleness_FencedImportDoesNotRefresh(t *testing.T) {
	ir := newImportRepo(t)
	body := "# Example\n\n```mdx\nimport Guide from \"/snippets/other.mdx\";\n\n<Guide />\n```\n"
	page := ir.page("guides/fenced-fold.mdx", body)

	oldLine := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	section := &Chunk{
		Title:     "Example",
		Reusables: FindReusables(body, ir.rp),
		Lines:     []git.LineInfo{{LineNumber: 1, Timestamp: oldLine}},
	}
	got := CalculateSectionStaleness(section, page, ir.rp)
	if got == nil || !got.Equal(oldLine) {
		t.Errorf("effective date = %v, want the section's own %s: an import inside a "+
			"fence must not fold in %s", got, oldLine, ir.otherDate)
	}
}

// TestImportMap_DuplicateBindingBindsNothing pins what a page that binds one
// name twice gets: MDX's parser rejects the second declaration, so the page
// does not compile and nothing on it is bound — no import can fold a date,
// whichever came first. It used to keep the first import.
func TestImportMap_DuplicateBindingBindsNothing(t *testing.T) {
	ir := newImportRepo(t)
	for i, body := range []string{
		"import Dup from \"/snippets/shared.mdx\";\nimport Dup from \"/snippets/other.mdx\";\n\n<Dup />\n",
		"import Dup from \"/snippets/shared.mdx\";\n\nimport { x as Dup } from \"/snippets/other.mdx\";\n\n<Dup />\n",
		"import Dup from \"/snippets/shared.mdx\";\nexport const Dup = 1\n\n<Dup />\n",
	} {
		page := ir.page(fmt.Sprintf("guides/dup-%d.mdx", i), body)
		if info, res := ResolveReusable("Dup", page, ir.rp); res != ResolutionSkipped {
			t.Errorf("%q: ResolveReusable(Dup) = %v %+v, want skipped: MDX does not compile the page", body, res, info)
		}
	}
	// An export var may redeclare an earlier block's import, which MDX
	// declares as a var.
	page := ir.page("guides/dup-var.mdx", "import Dup from \"/snippets/shared.mdx\"\n\nexport var Dup = 1\n\n<Dup />\n")
	if _, res := ResolveReusable("Dup", page, ir.rp); res != ResolutionResolved {
		t.Errorf("ResolveReusable(Dup) = %v, want resolved", res)
	}
}

// TestDisplayName_UnresolvedImportNamesItsPath is the anti-collision rule for
// broken imports (#68 review). Two pages that import different files under the
// same local symbol must not collapse into one row of the cross-file reusables
// table just because neither file exists.
func TestDisplayName_UnresolvedImportNamesItsPath(t *testing.T) {
	ir := newImportRepo(t)
	pageA := ir.page("guides/a.mdx", "import Card from \"/snippets/gone-a.mdx\";\n\n<Card />\n")
	pageB := ir.page("guides/b.mdx", "import Card from \"./gone-b.mdx\";\n\n<Card />\n")

	gotA := ir.rp.DisplayName("Card", pageA, nil)
	gotB := ir.rp.DisplayName("Card", pageB, nil)
	if gotA != "snippets/gone-a.mdx" {
		t.Errorf("DisplayName(page A) = %q, want snippets/gone-a.mdx", gotA)
	}
	if gotB != "guides/gone-b.mdx" {
		t.Errorf("DisplayName(page B) = %q, want guides/gone-b.mdx", gotB)
	}
	if gotA == gotB {
		t.Errorf("two broken imports of different files collapsed into one row (%q)", gotA)
	}

	// An import that escapes the project root has no root-relative name, so the
	// raw capture is kept rather than a path outside the tree being reported.
	pageC := ir.page("guides/c.mdx", "import Card from \"../../outside.mdx\";\n")
	if got := ir.rp.DisplayName("Card", pageC, nil); got != "Card" {
		t.Errorf("DisplayName(escaping import) = %q, want the raw capture", got)
	}
}

// TestFindReusables_UnderscoreAndDollarComponents is the regression test for
// the component pattern's identifier class (PR #71 review).
//
// The import parser accepts any JavaScript binding name, "_" and "$" included,
// so `import Shared_One from "…"` really does introduce the symbol
// "Shared_One". config.MDXComponentPattern used to stop the capture at
// [a-zA-Z0-9], so `<Shared_One />` was captured as "Shared" — a symbol the
// import map has never heard of, which then took the unimported-component
// branch and was silently skipped while the genuine include went unattributed.
// The capture must be the whole binding, and it must resolve.
func TestFindReusables_UnderscoreAndDollarComponents(t *testing.T) {
	ir := newImportRepo(t)

	page := ir.page("guides/underscore.mdx", `import Shared_One from "/snippets/shared.mdx";
import { Other as Other$Two } from "/snippets/other.mdx";

# Heading

<Shared_One />
<Other$Two />
`)
	body, err := os.ReadFile(page)
	if err != nil {
		t.Fatal(err)
	}

	got := FindReusables(string(body), ir.rp)
	for _, want := range []string{"Shared_One", "Other$Two"} {
		if !slicesContains(got, want) {
			t.Errorf("FindReusables() = %v, want it to contain %q", got, want)
		}
	}

	for ref, wantDate := range map[string]time.Time{
		"Shared_One": ir.snippetDate,
		"Other$Two":  ir.otherDate,
	} {
		info, res := ResolveReusable(ref, page, ir.rp)
		if res != ResolutionResolved {
			t.Fatalf("ResolveReusable(%q) = %v, want resolved", ref, res)
		}
		if !info.LastModified.Equal(wantDate) {
			t.Errorf("ResolveReusable(%q) date = %s, want %s", ref, info.LastModified, wantDate)
		}
	}
}

// slicesContains is contains by another name, kept for its callers.
func slicesContains(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}

// An import has one base: the page's directory, or the project root after a
// leading "/". Only include captures also search the shared directories.
func TestResolveImportPath_Bases(t *testing.T) {
	ir := newImportRepo(t)
	page := ir.page("guides/bases.mdx", "# Bases\n")
	ir.repo.Write("guides/near.mdx", "near\n")
	ir.repo.Write("guides/Widget.jsx", "export default 1\n")
	ir.repo.Write("guides/panel/index.tsx", "export default 1\n")
	ir.repo.Write("guides/index.mdx", "index\n")
	ir.repo.Write("guides/c#.mdx", "c\n")
	ir.repo.Write("guides/d.mdx", "d\n")
	ir.repo.Write("guides/d#-notes.mdx", "notes\n")
	ir.repo.Write("guides/d#-card.jsx", "export default 1\n")
	ir.repo.Write("guides/pack/package.json", "{}\n")
	ir.repo.Write("index.js", "export default 1\n")
	ir.repo.Write("guides/both.mdx", "both\n")
	ir.repo.Write("guides/both.jsx", "export default 1\n")
	ir.repo.Write("guides/both#-notes.mdx", "notes\n")
	ir.repo.Write("guides/both#.mdx", "both\n")
	for _, tc := range []struct {
		ref     string
		path    string
		skipped bool
	}{
		{"/snippets/shared.mdx", "snippets/shared.mdx", false},
		{"./near", "guides/near.mdx", false},
		{"./shared.mdx", "", false},          // exists only in snippets/
		{"./snippets/shared.mdx", "", false}, // exists only from the root
		{"./Widget", "", true},               // a component beside the page
		{"./panel", "", true},                // a component directory
		{"./both", "", true},                 // a bundler adds no .mdx
		{"./both.mdx", "guides/both.mdx", false},
		{"./deep/..", "guides/index.mdx", false}, // a directory
		{".", "guides/index.mdx", false},
		{"..", "", true},       // index.js
		{"./both/", "", false}, // a directory, not both.mdx
		{"./both.mdx?v=1#x", "guides/both.mdx", false},
		{"./none.mdx?v=1", "", false},
		{"./c#.mdx", "guides/c#.mdx", false},
		{"./d#-notes", "guides/d#-notes.mdx", false},
		{"./d#-card", "", true},
		{"./d#-none", "guides/d.mdx", false},
		{"./both#-notes", "", true}, // both.jsx, which a bundler finds
		{"./both#.mdx", "guides/both#.mdx", false},
		{"./c#.mdx?raw", "", false},         // names ./c, as Vite reads it
		{"./pack", "", true},                // package.json names the file
		{"./widget", "", false},             // not that spelling
		{"../snippets/gone.mdx", "", false}, // names nothing
		{"/guides/Widget.jsx", "", true},    // any code file is skipped
		{"../../outside/x.mdx", "", false},  // outside the project
	} {
		want := ""
		if tc.path != "" {
			want = ir.repo.Path(tc.path)
		}
		if got := ir.rp.resolveImportPath(tc.ref, page); got.path != want || got.skipped != tc.skipped {
			t.Errorf("%s: %+v, want path %q, skipped %v", tc.ref, got, want, tc.skipped)
		}
	}
}

// A Starlight page that is not MDX shows its import lines as text, so its tags
// name no file, not even one that happens to share the name.
func TestMDXOnlyImports(t *testing.T) {
	ir := newImportRepo(t)
	const body = "import Shared from \"/snippets/shared.mdx\";\n\n<Shared />\n<Card />\n"
	ir.repo.Commit(ir.otherDate, "card", map[string]string{"snippets/Card.mdx": "Card\n"})
	for _, tc := range []struct {
		ext     string
		only    bool
		imports int
		shared  Resolution
		card    Resolution
	}{
		{".md", false, 1, ResolutionResolved, ResolutionResolved},
		{".mdx", true, 1, ResolutionResolved, ResolutionResolved},
		{"", true, 1, ResolutionResolved, ResolutionResolved}, // unknown
		{".md", true, 0, ResolutionSkipped, ResolutionSkipped},
		{".mdoc", true, 0, ResolutionSkipped, ResolutionSkipped},
	} {
		profile, _ := config.LookupProfile(config.ProfileStarlight)
		profile.ParserCapabilities.MDXOnlyImports = tc.only
		rp, err := NewReusablePatternsFor(ReusableConfig{
			Patterns: profile.ReusablePatterns, Extensions: profile.ReusableExtensions, Root: ir.repo.Dir,
			Resolver: profile.Resolver, Capabilities: profile.ParserCapabilities, ImportMap: profile.ImportMap,
			FileExtension: tc.ext,
		})
		if err != nil {
			t.Fatal(err)
		}
		page := ir.page("guides/only"+tc.ext, body)
		if chunks := ParseReviewSections(body, nil, rp); len(chunks) != 1 || len(chunks[0].Dependencies) != 2 {
			t.Fatalf("%+v: chunks %+v", tc, chunks)
		}
		imports := 0
		if rp.importMap {
			imports = len(rp.importsFor(page))
		}
		_, shared := ResolveReusable("Shared", page, rp)
		_, card := ResolveReusable("Card", page, rp)
		if imports != tc.imports || shared != tc.shared || card != tc.card {
			t.Errorf("%q, MDX only %v: %d imports, Shared %v, Card %v", tc.ext, tc.only, imports, shared, card)
		}
	}
}

// A bundler reads a page reached through a symlink at its real path, so that is
// where the page's relative imports start.
func TestResolveImportPath_SymlinkedPage(t *testing.T) {
	ir := newImportRepo(t)
	real := ir.page("shared/page.mdx", "# Page\n")
	ir.repo.Write("shared/near.mdx", "near\n")
	ir.repo.Write("guides/far.mdx", "far\n")
	link := ir.repo.Path("guides/link.mdx")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	if got := ir.rp.resolveImportPath("./near.mdx", link); got.path != ir.repo.Path("shared/near.mdx") {
		t.Errorf("beside the real page: %+v", got)
	}
	got := ir.rp.resolveImportPath("./far.mdx", link)
	if got.path != "" || got.skipped || filepath.Base(filepath.Dir(got.named)) != "shared" {
		t.Errorf("beside the link: %+v", got)
	}

	// The real page may even lie outside the project. What is beside the link
	// is not what it imports.
	outside := filepath.Join(t.TempDir(), "page.mdx")
	if err := os.WriteFile(outside, []byte("# Page\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, ir.repo.Path("guides/out-link.mdx")); err != nil {
		t.Fatal(err)
	}
	if got := ir.rp.resolveImportPath("./far.mdx", ir.repo.Path("guides/out-link.mdx")); got.path != "" || got.named != "" || got.skipped {
		t.Errorf("beside a link out of the project: %+v", got)
	}

	// A component is a component wherever its link leads.
	component := filepath.Join(filepath.Dir(outside), "far.jsx")
	if err := os.WriteFile(component, []byte("export default 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(component, ir.repo.Path("guides/far.jsx")); err != nil {
		t.Fatal(err)
	}
	if got := ir.rp.resolveImportPath("./far", ir.page("guides/plain.mdx", "# Page\n")); !got.skipped {
		t.Errorf("a linked component: %+v", got)
	}
}

// Nothing outside the project root is looked at, so an import that climbs out
// of it behaves the same whether or not a file is there.
func TestResolveImportPath_OutsideRoot(t *testing.T) {
	ir := newImportRepo(t)
	page := ir.page("guides/out.mdx", "# Out\n")
	outside := filepath.Join(filepath.Dir(ir.repo.Dir), "outside.mdx")
	if err := os.WriteFile(outside, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Seeing this file would keep "#v" in the name, which is no content then.
	if err := os.WriteFile(outside+"#v", []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"../../outside.mdx", "../../outside", "/../outside.mdx", "../../none.mdx", "../../outside.mdx#v"} {
		for candidate := range ir.rp.inRoot(ir.rp.importCandidates(ref, page)) {
			t.Errorf("%s: would look at %s", ref, candidate)
		}
		for candidate := range ir.rp.inRoot(ir.rp.codeCandidates(ref, page)) {
			t.Errorf("%s: would look at code file %s", ref, candidate)
		}
		// A bundler adds no content extension, so only a component can build.
		skipped := filepath.Ext(ref) == ""
		if got := ir.rp.resolveImportPath(ref, page); got.path != "" || got.named != "" || got.skipped != skipped {
			t.Errorf("%s: %+v", ref, got)
		}
	}
}
