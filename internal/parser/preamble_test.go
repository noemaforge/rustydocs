package parser

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/git"
)

// blameEveryLine fabricates one blame entry per line of content, all stamped
// with the same timestamp unless the line number appears in overrides. It lets
// the shape-level tests assert which lines landed in which chunk without
// needing a git repository; the date-sensitive assertions live in the analyzer
// tests, which use internal/testutil.
func blameEveryLine(content string, base time.Time, overrides map[int]time.Time) []git.LineInfo {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	info := make([]git.LineInfo, 0, len(lines))
	for i, l := range lines {
		ts := base
		if o, ok := overrides[i+1]; ok {
			ts = o
		}
		info = append(info, git.LineInfo{
			LineNumber: i + 1,
			Author:     "Test User",
			Timestamp:  ts,
			Content:    l,
		})
	}
	return info
}

func chunkTitles(chunks []Chunk) []string {
	out := make([]string, 0, len(chunks))
	for _, c := range chunks {
		out = append(out, c.Title)
	}
	return out
}

type chunkShape struct {
	title     string
	level     int
	startLine int
	endLine   int
	isHeader  bool
}

func shapes(chunks []Chunk) []chunkShape {
	out := make([]chunkShape, 0, len(chunks))
	for _, c := range chunks {
		out = append(out, chunkShape{c.Title, c.Level, c.StartLine, c.EndLine, c.IsHeader})
	}
	return out
}

// TestParseChunks_Preamble is the shape-level table for #70: which files get a
// leading preamble chunk, where it starts and ends, and that the header chunks
// that follow are untouched.
func TestParseChunks_Preamble(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    []chunkShape
	}{
		{
			name: "prose above the first header becomes its own chunk",
			content: "Intro prose.\n" + // 1
				"\n" + // 2
				"## First\n" + // 3
				"body\n", // 4
			want: []chunkShape{
				{preambleTitle, 0, 1, 2, false},
				{"First", 2, 3, 5, true},
			},
		},
		{
			name:    "YAML comment does not create a heading before the body",
			content: "---\n# draft\n---\n# Heading\nbody",
			want:    []chunkShape{{"Heading", 1, 4, 5, true}},
		},
		{
			name:    "TOML comment leaves a headerless body headerless",
			content: "+++\n## draft\n+++\nbody",
			want:    []chunkShape{{noHeaderTitle, 0, 4, 4, false}},
		},
		{
			name: "frontmatter is skipped, the prose under it is not",
			content: "---\n" + // 1
				"title: Page\n" + // 2
				"---\n" + // 3
				"\n" + // 4
				"Intro prose.\n" + // 5
				"\n" + // 6
				"# Heading\n" + // 7
				"body\n", // 8
			want: []chunkShape{
				{preambleTitle, 0, 4, 6, false},
				{"Heading", 1, 7, 9, true},
			},
		},
		{
			name: "TOML frontmatter is skipped too",
			content: "+++\n" + // 1
				"title = \"Page\"\n" + // 2
				"+++\n" + // 3
				"Intro prose.\n" + // 4
				"## Heading\n" + // 5
				"body\n", // 6
			want: []chunkShape{
				{preambleTitle, 0, 4, 4, false},
				{"Heading", 2, 5, 7, true},
			},
		},
		{
			name: "frontmatter only: no preamble chunk",
			content: "---\n" + // 1
				"title: Page\n" + // 2
				"---\n" + // 3
				"# Heading\n" + // 4
				"body\n", // 5
			want: []chunkShape{
				{"Heading", 1, 4, 6, true},
			},
		},
		{
			name: "frontmatter then blank lines only: no preamble chunk",
			content: "---\n" + // 1
				"title: Page\n" + // 2
				"---\n" + // 3
				"\n" + // 4
				"   \n" + // 5
				"# Heading\n" + // 6
				"body\n", // 7
			want: []chunkShape{
				{"Heading", 1, 6, 8, true},
			},
		},
		{
			name: "blank lines only above the first header: no preamble chunk",
			content: "\n" + // 1
				"\t\n" + // 2
				"## Heading\n" + // 3
				"body\n", // 4
			want: []chunkShape{
				{"Heading", 2, 3, 5, true},
			},
		},
		{
			name: "file starting with a header is unchanged",
			content: "# Heading\n" + // 1
				"body\n" + // 2
				"\n" + // 3
				"## Second\n" + // 4
				"more\n", // 5
			want: []chunkShape{
				{"Heading", 1, 1, 3, true},
				{"Second", 2, 4, 6, true},
			},
		},
		{
			name: "unterminated frontmatter delimiter is treated as content",
			content: "---\n" + // 1
				"not really frontmatter\n" + // 2
				"# Heading\n" + // 3
				"body\n", // 4
			want: []chunkShape{
				{preambleTitle, 0, 1, 2, false},
				{"Heading", 1, 3, 5, true},
			},
		},
		{
			name: "a lone thematic break above the header is content",
			content: "---\n" + // 1
				"# Heading\n" + // 2
				"body\n", // 3
			want: []chunkShape{
				{preambleTitle, 0, 1, 1, false},
				{"Heading", 1, 2, 4, true},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := shapes(ParseSections(tc.content, nil, DefaultReusablePatterns()))
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("chunks =\n  %+v\nwant\n  %+v", got, tc.want)
			}
		})
	}
}

// TestParseChunks_PreambleCarriesItsOwnBlame checks that the preamble chunk
// gets exactly the blame lines of its span — not the frontmatter's above it,
// not the first section's below it — so its dates are its own.
func TestParseChunks_PreambleCarriesItsOwnBlame(t *testing.T) {
	old := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	recent := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	newest := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

	content := "---\n" + // 1 frontmatter, newest of all: must not be folded in
		"title: Page\n" + // 2
		"---\n" + // 3
		"\n" + // 4
		"Intro prose.\n" + // 5  preamble, old
		"\n" + // 6
		"## First\n" + // 7  section, recent
		"body\n" // 8

	lines := blameEveryLine(content, old, map[int]time.Time{
		1: newest, 2: newest, 3: newest,
		7: recent, 8: recent,
	})

	chunks := ParseSections(content, lines, DefaultReusablePatterns())
	if len(chunks) != 2 {
		t.Fatalf("chunks = %v, want preamble + one section", chunkTitles(chunks))
	}

	pre := chunks[0]
	if got := pre.LastUpdated(); got == nil || !got.Equal(old) {
		t.Errorf("preamble LastUpdated = %v, want %s (the frontmatter's date must not leak in)", got, old)
	}
	if got := pre.OldestLine(); got == nil || !got.Equal(old) {
		t.Errorf("preamble OldestLine = %v, want %s", got, old)
	}
	for _, li := range pre.Lines {
		if li.LineNumber < 4 || li.LineNumber > 6 {
			t.Errorf("preamble holds line %d, outside its span 4..6", li.LineNumber)
		}
	}
	if got := chunks[1].LastUpdated(); got == nil || !got.Equal(recent) {
		t.Errorf("section LastUpdated = %v, want %s", got, recent)
	}
}

// TestParseChunks_PreambleReusables proves the point of #70 at the parser
// level: a reference that appears only above the first header is detected.
func TestParseChunks_PreambleReusables(t *testing.T) {
	rp, err := NewReusablePatterns(
		[]string{`<Snippet\s+file="([^"]+)"\s*/?>`, `<([A-Z][A-Za-z0-9_$]*)\s*[^>]*/?>`},
		[]string{".mdx", ".md"}, "", "")
	if err != nil {
		t.Fatalf("NewReusablePatterns: %v", err)
	}

	content := "---\n" +
		"title: Page\n" +
		"---\n" +
		"\n" +
		"import TrustCaveats from \"/snippets/trust.mdx\";\n" +
		"\n" +
		"<Snippet file=\"caveat.mdx\" />\n" +
		"<TrustCaveats />\n" +
		"\n" +
		"## First\n" +
		"<OnlyHere />\n"

	chunks := ParseSections(content, nil, rp)
	if len(chunks) != 2 {
		t.Fatalf("chunks = %v, want preamble + one section", chunkTitles(chunks))
	}
	// "Snippet" is the component pattern's own view of the <Snippet …/> tag; it
	// is captured on every Mintlify page and classified skipped at resolution.
	// Listed here so the assertion stays exact rather than a containment check.
	want := []string{"caveat.mdx", "Snippet", "TrustCaveats"}
	if !reflect.DeepEqual(chunks[0].Reusables, want) {
		t.Errorf("preamble reusables = %v, want %v", chunks[0].Reusables, want)
	}
	// The section keeps only its own reference: the preamble's are not
	// duplicated into it.
	if !reflect.DeepEqual(chunks[1].Reusables, []string{"OnlyHere"}) {
		t.Errorf("section reusables = %v, want [OnlyHere]", chunks[1].Reusables)
	}
}

// TestParseChunks_PreambleParagraphLevel checks --paragraph-level behaves on
// the preamble the way it does inside a section: one chunk per paragraph,
// titled with the "(preamble) (L<n>)" line marker, and never marked IsHeader.
func TestParseChunks_PreambleParagraphLevel(t *testing.T) {
	content := "---\n" + // 1
		"title: Page\n" + // 2
		"---\n" + // 3
		"\n" + // 4
		"First preamble paragraph.\n" + // 5
		"\n" + // 6
		"Second preamble paragraph,\n" + // 7
		"continued.\n" + // 8
		"\n" + // 9
		"## Heading\n" + // 10
		"body\n" // 11

	lines := blameEveryLine(content, time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), nil)
	chunks := ParseChunks(content, lines, true, DefaultReusablePatterns())

	want := []chunkShape{
		{preambleTitle + " (L5)", 0, 5, 5, false},
		{preambleTitle + " (L7)", 0, 7, 8, false},
		{"Heading", 2, 10, 11, true},
	}
	if got := shapes(chunks); !reflect.DeepEqual(got, want) {
		t.Errorf("chunks =\n  %+v\nwant\n  %+v", got, want)
	}
}

// TestParseChunks_HeaderlessUnchanged pins headerless chunking (#88).
// Section mode emits one "(no header)" chunk for the body after frontmatter.
// Paragraph mode still splits the whole file, frontmatter included.
func TestParseChunks_HeaderlessUnchanged(t *testing.T) {
	t.Run("prose", func(t *testing.T) {
		content := "Just prose.\n\nMore prose.\n"
		lines := blameEveryLine(content, time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), nil)
		want := []chunkShape{
			{noHeaderTitle + " (L1)", 0, 1, 1, false},
			{noHeaderTitle + " (L3)", 0, 3, 3, false},
		}
		if got := shapes(ParseChunks(content, lines, true, DefaultReusablePatterns())); !reflect.DeepEqual(got, want) {
			t.Errorf("chunks = %+v, want %+v", got, want)
		}
	})

	t.Run("prose is one section", func(t *testing.T) {
		content := "Just prose.\n\nMore prose.\n"
		lines := blameEveryLine(content, time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), nil)
		chunks := ParseSections(content, lines, DefaultReusablePatterns())
		want := []chunkShape{{noHeaderTitle, 0, 1, 4, false}}
		if got := shapes(chunks); !reflect.DeepEqual(got, want) {
			t.Fatalf("chunks = %+v, want %+v", got, want)
		}
		if chunks[0].LogicalKey != "[]:preamble:1" {
			t.Errorf("LogicalKey = %q, want %q", chunks[0].LogicalKey, "[]:preamble:1")
		}
		var gotLines []int
		for _, li := range chunks[0].Lines {
			gotLines = append(gotLines, li.LineNumber)
		}
		if !reflect.DeepEqual(gotLines, []int{1, 2, 3, 4}) {
			t.Errorf("lines = %v, want the whole body including blank lines", gotLines)
		}
	})

	t.Run("frontmatter only", func(t *testing.T) {
		content := "---\ntitle: Stub\n---\n"
		lines := blameEveryLine(content, time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), nil)
		chunks := ParseSections(content, lines, DefaultReusablePatterns())
		want := []chunkShape{{noHeaderTitle, 0, 1, 3, false}}
		if got := shapes(chunks); !reflect.DeepEqual(got, want) {
			t.Fatalf("chunks = %+v, want %+v", got, want)
		}
		var gotLines []int
		for _, li := range chunks[0].Lines {
			gotLines = append(gotLines, li.LineNumber)
		}
		if !reflect.DeepEqual(gotLines, []int{1, 2, 3}) {
			t.Errorf("lines = %v, want the frontmatter block", gotLines)
		}
	})

	body := "---\n" + // 1
		"title: Page\n" + // 2
		"---\n" + // 3
		"\n" + // 4
		"Intro sentence. {{< note >}}\n" + // 5
		"\n" + // 6
		"1. First item\n" + // 7
		"\n" + // 8
		"2. Second item\n" + // 9
		"\n" + // 10
		"```\n" + // 11
		"fenced\n" + // 12
		"```\n" + // 13
		"\n" + // 14
		"3. Third item\n" // 15, trailing newline adds line 16

	t.Run("frontmatter and body", func(t *testing.T) {
		old := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
		newest := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
		lines := blameEveryLine(body, old, map[int]time.Time{
			1: newest, 2: newest, 3: newest,
		})
		chunks := ParseSections(body, lines, DefaultReusablePatterns())
		want := []chunkShape{{noHeaderTitle, 0, 4, 16, false}}
		if got := shapes(chunks); !reflect.DeepEqual(got, want) {
			t.Fatalf("chunks = %+v, want %+v", got, want)
		}
		for _, li := range chunks[0].Lines {
			if li.LineNumber < 4 {
				t.Errorf("body chunk holds frontmatter line %d", li.LineNumber)
			}
		}
		if got := chunks[0].LastUpdated(); got == nil || !got.Equal(old) {
			t.Errorf("LastUpdated = %v, want %s (frontmatter must not refresh the body)", got, old)
		}
		if !reflect.DeepEqual(chunks[0].Reusables, []string{"note"}) {
			t.Errorf("reusables = %v, want [note]", chunks[0].Reusables)
		}
	})

	t.Run("paragraph mode keeps the frontmatter split", func(t *testing.T) {
		lines := blameEveryLine(body, time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), nil)
		want := []chunkShape{
			{noHeaderTitle + " (L1)", 0, 1, 3, false},
			{noHeaderTitle + " (L5)", 0, 5, 5, false},
			{noHeaderTitle + " (L7)", 0, 7, 7, false},
			{noHeaderTitle + " (L9)", 0, 9, 9, false},
			{noHeaderTitle + " (L11)", 0, 11, 13, false},
			{noHeaderTitle + " (L15)", 0, 15, 15, false},
		}
		if got := shapes(ParseChunks(body, lines, true, DefaultReusablePatterns())); !reflect.DeepEqual(got, want) {
			t.Errorf("chunks =\n  %+v\nwant\n  %+v", got, want)
		}
	})

	t.Run("unterminated frontmatter is body", func(t *testing.T) {
		content := "---\nnot really frontmatter\n\nstill the body\n"
		lines := blameEveryLine(content, time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), nil)
		want := []chunkShape{{noHeaderTitle, 0, 1, 5, false}}
		if got := shapes(ParseSections(content, lines, DefaultReusablePatterns())); !reflect.DeepEqual(got, want) {
			t.Errorf("chunks = %+v, want %+v", got, want)
		}
	})

	t.Run("blank lines only", func(t *testing.T) {
		content := "\n\n"
		chunks := ParseSections(content, nil, DefaultReusablePatterns())
		want := []chunkShape{{noHeaderTitle, 0, 1, 3, false}}
		if got := shapes(chunks); !reflect.DeepEqual(got, want) {
			t.Errorf("chunks = %+v, want %+v", got, want)
		}
	})

	t.Run("empty line slice", func(t *testing.T) {
		if got := parseHeaderless(nil, nil, nil); got != nil {
			t.Errorf("parseHeaderless(nil) = %+v, want nil", got)
		}
	})
}

func TestFrontmatterLines(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    int
	}{
		{"none", "# Heading\n", 0},
		{"empty file", "", 0},
		{"yaml", "---\na: 1\n---\nbody\n", 3},
		{"toml", "+++\na = 1\n+++\nbody\n", 3},
		{"empty yaml block", "---\n---\nbody\n", 2},
		{"trailing spaces tolerated", "---  \na: 1\n---\t\nbody\n", 3},
		{"indented opener is not frontmatter", "  ---\na: 1\n---\n", 0},
		{"unterminated", "---\na: 1\nbody\n", 0},
		{"delimiters must match", "---\na = 1\n+++\n", 0},
		{"closing fence may be the last line", "---\na: 1\n---", 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := frontmatterLines(strings.Split(tc.content, "\n"))
			if got != tc.want {
				t.Errorf("frontmatterLines(%q) = %d, want %d", tc.content, got, tc.want)
			}
		})
	}
}

// LeadLines counts the frontmatter and the blank lines before the first body
// line, and stops at the first nonblank line, an import declaration included.
// A page with no body after its frontmatter has no lead: its one section
// covers the frontmatter.
func TestLeadLines(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		importMap     bool
		want          int
	}{
		{"no frontmatter", "Lead.\n\n# H\n", false, 0},
		{"leading blanks", "\n\nLead.\n", false, 2},
		{"frontmatter and separator", "---\ntitle: X\n---\n\nLead.\n\n# H\n", false, 4},
		{"frontmatter only before body", "---\ntitle: X\n---\nLead.\n", false, 3},
		{"frontmatter before heading", "---\ntitle: X\n---\n\n\n# H\n", false, 5},
		{"toml frontmatter", "+++\ntitle = 'X'\n+++\n\nLead.\n", false, 4},
		{"crlf", "---\r\ntitle: X\r\n---\r\n\r\nLead.\r\n", false, 4},
		{"frontmatter-only stub", "---\ntitle: X\n---\n", false, 0},
		{"stub with trailing blanks", "---\ntitle: X\n---\n\n\n", false, 0},
		{"unterminated opener", "---\nLead.\n", false, 0},
		{"blank page", "\n\n", false, 0},
		{"empty page", "", false, 0},
		{"import is body", "---\ntitle: X\n---\n\nimport A from './a.mdx'\n\n<A />\n", true, 4},
		{"import-only body is a stub", "---\ntitle: X\n---\n\nimport A from './a.mdx'\n", true, 0},
		{"import-only body without the import map", "---\ntitle: X\n---\n\nimport A from './a.mdx'\n", false, 4},
	} {
		if got := LeadLines(tc.content, tc.importMap); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}
}

// LeadLines never reaches into a section's body: no section lies inside the
// lead, and the lead lines a section starts with are blank.
func TestLeadLinesAgreesWithSections(t *testing.T) {
	rp, err := NewReusablePatternsFor(ReusableConfig{ImportMap: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{
		"---\ntitle: X\n---\n\nLead.\n\n# H\n\nbody\n",
		"---\ntitle: X\n---\n\n\nFirst line.\nSecond line.\n",
		"---\ntitle: X\n---\nLead.\n",
		"---\ntitle: X\n---\n",
		"\n\nLead.\n\n# H\n",
		"---\ntitle: X\n---\n\n```\n# not a heading\n```\n",
		"---\ntitle: X\n---\n\nimport A from './a.mdx'\n",
		"---\ntitle: X\n---\n\nimport A from './a.mdx'\n\n<A />\n",
	} {
		for _, importMap := range []bool{false, true} {
			patterns := (*ReusablePatterns)(nil)
			if importMap {
				patterns = rp
			}
			lead := LeadLines(content, importMap)
			for _, c := range ParseReviewSections(content, blameEveryLine(content, time.Now(), nil), patterns) {
				if c.EndLine <= lead {
					t.Errorf("%q (import map %v): lead %d covers section %s [%d, %d]", content, importMap, lead, c.Title, c.StartLine, c.EndLine)
				}
				if lines := strings.Split(content, "\n"); c.StartLine <= lead && hasContent(lines[c.StartLine-1:lead]) {
					t.Errorf("%q (import map %v): lead %d holds body of %s", content, importMap, lead, c.Title)
				}
			}
		}
	}
}

// PageLead lists a page's import declarations with their bindings, and the
// import block between the lead and the first header, which no section
// covers. Imports in a preamble or a fence are no block.
func TestPageLead(t *testing.T) {
	rp, err := NewReusablePatternsFor(ReusableConfig{ImportMap: true})
	if err != nil {
		t.Fatal(err)
	}
	type decl = ImportDeclaration
	for _, tc := range []struct {
		name, content string
		importMap     bool
		want          PageLeadInfo
	}{
		{"imports above a heading", "---\ntitle: X\n---\n\nimport A from '/snippets/a.mdx'\n\n## H\n<A />\n", true, PageLeadInfo{
			Lines: 4, Imports: []decl{{5, 5, []string{"A"}, "/snippets/a.mdx"}}, ImportBlock: git.LineRange{Start: 5, End: 6},
		}},
		{"imports-only page", "---\ntitle: X\n---\n\nimport A from '/snippets/a.mdx'\n", true, PageLeadInfo{
			Imports: []decl{{5, 5, []string{"A"}, "/snippets/a.mdx"}}, ImportBlock: git.LineRange{Start: 4, End: 5},
		}},
		{"imports in a preamble", "---\ntitle: X\n---\n\nimport A from '/snippets/a.mdx'\n\nLead <A />\n\n## H\n", true, PageLeadInfo{
			Lines: 4, Imports: []decl{{5, 5, []string{"A"}, "/snippets/a.mdx"}},
		}},
		{"no frontmatter, multi-line import", "import {\n  A,\n  B as C,\n} from './x.mdx';\nimport './style.css'\n\n# H\n<C />\n", true, PageLeadInfo{
			Imports: []decl{{1, 4, []string{"A", "C"}, "./x.mdx"}, {5, 5, nil, "./style.css"}}, ImportBlock: git.LineRange{Start: 1, End: 6},
		}},
		{"crlf", "---\r\ntitle: X\r\n---\r\n\r\nimport A from './a.mdx'\r\n\r\n# H\r\n", true, PageLeadInfo{
			Lines: 4, Imports: []decl{{5, 5, []string{"A"}, "./a.mdx"}}, ImportBlock: git.LineRange{Start: 5, End: 6},
		}},
		{"fenced import", "---\ntitle: X\n---\n\n```\nimport A from './a.mdx'\n```\n\n# H\n", true, PageLeadInfo{Lines: 4}},
		{"blank lines only", "---\ntitle: X\n---\n\n\n# H\n", true, PageLeadInfo{Lines: 5}},
		{"no import map", "---\ntitle: X\n---\n\nimport A from './a.mdx'\n\n# H\n", false, PageLeadInfo{Lines: 4}},
	} {
		got := PageLead(tc.content, tc.importMap)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
		if got.ImportBlock.Start == 0 {
			continue
		}
		for _, c := range ParseReviewSections(tc.content, blameEveryLine(tc.content, time.Now(), nil), rp) {
			if c.StartLine <= got.ImportBlock.End && c.EndLine >= got.ImportBlock.Start {
				t.Errorf("%s: section %s [%d, %d] overlaps the import block", tc.name, c.Title, c.StartLine, c.EndLine)
			}
		}
	}
}
