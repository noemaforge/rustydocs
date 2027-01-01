package report

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/analyzer"
	"github.com/noemaforge/rustydocs/internal/git"
	"github.com/noemaforge/rustydocs/internal/parser"
)

// policyScan is a complete scan of one repository with a section at each tier.
func policyScan() JSONReport {
	no := false
	section := func(title, level string, days int, stale bool) JSONSection {
		return JSONSection{Title: title, StartLine: days, Level: level, AgeDays: &days, IsStale: stale}
	}
	repo := "repository:root"
	scan := JSONReport{
		Repositories: []analyzer.Repository{{ID: repo, Path: ".", Shallow: &no, Status: "available"}},
		Coverage:     JSONCoverage{AnalyzedFiles: 1},
		Config:       JSONConfig{ThresholdDays: 90},
		Files: []JSONFile{{Path: "docs/a.md", ContentPath: "a.md", RepositoryID: &repo, AnalysisStatus: "analyzed", HistoryStatus: "available", Sections: []JSONSection{
			section("Fresh", "fresh", 10, false), section("Warning", "warning", 100, true),
			section("Caution", "caution", 200, true), section("Critical", "critical", 400, true),
		}}},
	}
	scan.Summary = JSONSummary{TotalFiles: 1, TotalSections: 4, StaleSections: 3, FreshSections: 1}
	return scan
}

func limit(n int) *int { return &n }

func TestStalenessPolicy(t *testing.T) {
	yes := true
	for _, tt := range []struct {
		name       string
		policy     StalenessPolicy
		change     func(*JSONReport)
		incomplete string
		violations []string
	}{
		{name: "off"},
		{name: "critical", policy: StalenessPolicy{FailOn: "critical"}, violations: []string{"1 stale section at severity critical"}},
		{name: "caution", policy: StalenessPolicy{FailOn: "caution"}, violations: []string{"2 stale sections at severity caution or worse"}},
		{name: "warning", policy: StalenessPolicy{FailOn: "warning"}, violations: []string{"3 stale sections at severity warning or worse"}},
		{name: "at the limit", policy: StalenessPolicy{MaxStaleSections: limit(3)}},
		{name: "over the limit", policy: StalenessPolicy{MaxStaleSections: limit(2)}, violations: []string{"3 stale sections, more than the 2 allowed"}},
		{name: "none allowed", policy: StalenessPolicy{MaxStaleSections: limit(0)}, violations: []string{"3 stale sections, more than the 0 allowed"}},
		// A threshold above the critical tier leaves sections critical by age
		// but not stale, and they do not count.
		{name: "critical but not stale", policy: StalenessPolicy{FailOn: "critical"}, change: func(s *JSONReport) { s.Files[0].Sections[3].IsStale = false }},
		{name: "nothing analyzed", policy: StalenessPolicy{FailOn: "critical"}, change: func(s *JSONReport) { s.Files, s.Coverage.AnalyzedFiles = nil, 0 }, incomplete: "no files were analyzed"},
		{name: "failed file", change: func(s *JSONReport) { s.Coverage.FailedFiles = 2 }, incomplete: "2 files could not be analyzed"},
		{name: "shallow", change: func(s *JSONReport) { s.Repositories[0].Shallow = &yes }, incomplete: "fetch-depth: 0"},
		{name: "unknown depth", change: func(s *JSONReport) { s.Repositories[0].Shallow = nil }, incomplete: `history depth of repository "." is unknown`},
		{name: "missing history", change: func(s *JSONReport) { s.Files[0].HistoryStatus = "missing" }, incomplete: `1 file has missing or partial Git history, such as "docs/a.md"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			scan := policyScan()
			if tt.change != nil {
				tt.change(&scan)
			}
			got := tt.policy.Evaluate(scan)
			if !slices.Equal(got.Violations, tt.violations) {
				t.Errorf("violations %q, want %q", got.Violations, tt.violations)
			}
			if joined := strings.Join(got.Incomplete, "; "); (tt.incomplete == "") != (joined == "") || !strings.Contains(joined, tt.incomplete) {
				t.Errorf("incomplete %q, want %q", joined, tt.incomplete)
			}
		})
	}
}

func TestStalenessPolicyValidate(t *testing.T) {
	for _, p := range []StalenessPolicy{{}, {FailOn: "warning"}, {FailOn: "critical", MaxStaleSections: limit(0)}} {
		if err := p.Validate(); err != nil {
			t.Errorf("%+v: %v", p, err)
		}
	}
	for _, p := range []StalenessPolicy{{FailOn: "fresh"}, {FailOn: "Critical"}, {MaxStaleSections: limit(-1)}} {
		if p.Validate() == nil {
			t.Errorf("%+v passed validation", p)
		}
	}
}

func TestGitHubAnnotationEscaping(t *testing.T) {
	for _, tt := range []struct {
		annotation GitHubAnnotation
		want       string
	}{
		{GitHubAnnotation{Level: GitHubError, Message: "plain"}, "::error::plain"},
		{GitHubAnnotation{Level: GitHubWarning, Path: "docs/a.md", Line: 3, Title: "T", Message: "m"}, "::warning file=docs/a.md,line=3,title=T::m"},
		{GitHubAnnotation{Level: GitHubWarning, Path: "a,line=1::b\n.md", Line: 3, Title: "x\r\n::error::y, 100%", Message: "50%\n::add-mask::z"},
			"::warning file=a%2Cline=1%3A%3Ab%0A.md,line=3,title=x%0D%0A%3A%3Aerror%3A%3Ay%2C 100%25::50%25%0A::add-mask::z"},
	} {
		if got := tt.annotation.String(); got != tt.want {
			t.Errorf("got  %s\nwant %s", got, tt.want)
		}
	}
}

func TestGitHubAnnotationLimit(t *testing.T) {
	var out GitHubOutput
	for i := range 13 {
		out.Annotations = append(out.Annotations, GitHubAnnotation{Level: GitHubWarning, Message: fmt.Sprint("w", i)})
	}
	out.Annotations = append(out.Annotations, GitHubAnnotation{Level: GitHubError, Message: "e"})
	var sb strings.Builder
	omitted, err := out.WriteAnnotations(&sb)
	if err != nil || omitted != 3 {
		t.Fatalf("omitted %d, err %v", omitted, err)
	}
	if got := sb.String(); strings.Count(got, "::warning::") != 10 || !strings.Contains(got, "w9\n") || !strings.HasSuffix(got, "::error::e\n") {
		t.Fatalf("unexpected annotations:\n%s", got)
	}
	if _, err := out.WriteAnnotations(failingWriter{}); err == nil {
		t.Fatal("a write error was dropped")
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestGitHubScan(t *testing.T) {
	scan := policyScan()
	yes, submodule := true, "repository:sub"
	scan.Files[0].Sections[3].AgeIsLowerBound = &yes
	scan.Files[0].Sections[3].Title = "Pipes | and `ticks`"
	old := 500
	scan.Files = append(scan.Files, JSONFile{Path: "b.md", ContentPath: "vendored/b.md", RepositoryID: &submodule, HistoryStatus: "available",
		Sections: []JSONSection{{Title: "Sub", StartLine: 2, Level: "critical", AgeDays: &old, IsStale: true}}})
	out := GitHubScan(scan, StalenessPolicy{FailOn: "critical"})
	got := []string{}
	for _, a := range out.Annotations {
		got = append(got, a.String())
	}
	// Oldest first. A submodule's page has no path GitHub can link to.
	want := []string{
		"::warning title=Stale section%3A Sub::vendored/b.md: Last updated 500 days ago (critical). Check that it is still accurate.",
		"::warning file=docs/a.md,line=400,title=Stale section%3A Pipes | and `ticks`::Last updated at least 400 days ago (critical). Check that it is still accurate.",
		"::warning file=docs/a.md,line=200,title=Stale section%3A Caution::Last updated 200 days ago (caution). Check that it is still accurate.",
		"::warning file=docs/a.md,line=100,title=Stale section%3A Warning::Last updated 100 days ago (warning). Check that it is still accurate.",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, want := range []string{
		"3 of 4 sections stale after 90 days, 0 of unknown age, on 1 page.",
		"**Policy failed** · 2 stale sections at severity critical",
		"| ` docs/a.md:400 ` | `` Pipes \\u007c and `ticks` `` | critical | at least 400 days ago |",
	} {
		if !strings.Contains(out.Summary, want) {
			t.Errorf("summary misses %q:\n%s", want, out.Summary)
		}
	}
	for policy, want := range map[string]string{"": "", "passed": "**Policy passed**"} {
		p := StalenessPolicy{}
		if policy != "" {
			p.MaxStaleSections = limit(100)
		}
		if summary := GitHubScan(scan, p).Summary; (want == "") == strings.Contains(summary, "Policy") || !strings.Contains(summary, want) {
			t.Errorf("policy %q: %s", policy, summary)
		}
	}
	scan.Repositories[0].Shallow = nil
	if summary := GitHubScan(scan, StalenessPolicy{FailOn: "critical"}).Summary; !strings.Contains(summary, "**Policy not checked**") {
		t.Errorf("incomplete evidence: %s", summary)
	}
}

// The summary has to stay under GitHub's 1 MiB however large the scan and
// however long its headings are.
func TestGitHubSummaryIsBounded(t *testing.T) {
	scan := policyScan()
	stale := scan.Files[0].Sections[3]
	stale.Title = strings.Repeat("é", 100_000)
	scan.Files[0].Sections = slices.Repeat([]JSONSection{stale}, 3000)
	out := GitHubScan(scan, StalenessPolicy{})
	if len(out.Summary) > 64<<10 || !strings.Contains(out.Summary, "2950 more in the JSON report.") {
		t.Fatalf("summary has %d bytes", len(out.Summary))
	}
	if n := len(out.Annotations[0].String()); n > 1000 {
		t.Fatalf("annotation has %d bytes", n)
	}
}

func TestGitHubReviewIncomplete(t *testing.T) {
	in := agentFixture()
	out := GitHubReview(in, BuildAgentContext(in))
	if !strings.Contains(out.Summary, "**Some evidence is missing**") || !strings.Contains(out.Summary, "history_missing") {
		t.Errorf("summary hides the gaps:\n%s", out.Summary)
	}
	in.Comparison = nil
	if out = GitHubReview(in, BuildAgentContext(in)); !strings.Contains(out.Summary, "comparison_unavailable") {
		t.Errorf("summary hides the missing comparison:\n%s", out.Summary)
	}
	for _, a := range out.Annotations {
		if a.Level == GitHubWarning {
			t.Errorf("warned without a comparison: %s", a)
		}
	}
}

func TestBrokenReferences(t *testing.T) {
	at := func(line int) []ReferenceLocation { return []ReferenceLocation{{Line: line, Column: 1}} }
	got := brokenReferences(&AgentSnippetImpact{Snippets: []AgentSnippet{
		{Path: "snippets/new.mdx", OldPath: "snippets/old.mdx", Status: "renamed",
			BrokenImports: []AgentImport{{Path: "docs/b.mdx", References: at(3)}},
			// The same page, found again where it renders the import.
			BrokenConsumers: []AgentConsumer{{Path: "docs/b.mdx", References: at(20)}, {Path: "docs/a.mdx", References: at(7)}}},
		{Path: "snippets/gone.mdx", Status: "deleted", BrokenConsumers: []AgentConsumer{{Path: "docs/b.mdx"}}},
		{Path: "snippets/edited.mdx", Status: "modified"},
	}})
	lines := []string{}
	for _, b := range got {
		lines = append(lines, b.annotation().String())
	}
	want := []string{
		"::error file=docs/a.mdx,line=7,title=Reference to a renamed file::This page still references snippets/old.mdx, which this change renames to snippets/new.mdx.",
		"::error file=docs/b.mdx,line=1,title=Reference to a deleted file::This page still references snippets/gone.mdx, which this change deletes.",
		"::error file=docs/b.mdx,line=3,title=Reference to a renamed file::This page still references snippets/old.mdx, which this change renames to snippets/new.mdx.",
	}
	if !slices.Equal(lines, want) {
		t.Fatalf("got:\n%s", strings.Join(lines, "\n"))
	}
	if got := brokenReferences(nil); len(got) != 0 {
		t.Fatalf("no impact: %+v", got)
	}
}

func TestRewritten(t *testing.T) {
	lines := []git.LineInfo{{LineNumber: 1, Content: "first"}, {LineNumber: 2, Content: " "}, {LineNumber: 3, Content: "one"}, {LineNumber: 4, Content: "two"}}
	heading := parser.Section{StartLine: 1, IsHeader: true, Lines: lines}
	// A preamble starts with text, so its first line counts.
	preamble := parser.Section{StartLine: 1, Lines: lines}
	for _, tt := range []struct {
		name    string
		section parser.Section
		changed []git.LineRange
		want    bool
	}{
		{"all text", heading, []git.LineRange{{Start: 3, End: 4}}, true},
		{"one line", heading, []git.LineRange{{Start: 3, End: 3}}, false},
		{"removal only", heading, nil, false},
		{"no blame", parser.Section{StartLine: 1, IsHeader: true}, []git.LineRange{{Start: 3, End: 4}}, false},
		{"preamble kept its first line", preamble, []git.LineRange{{Start: 3, End: 4}}, false},
		{"whole preamble", preamble, []git.LineRange{{Start: 1, End: 4}}, true},
	} {
		if got := rewritten(tt.section, tt.changed); got != tt.want {
			t.Errorf("%s: %v", tt.name, got)
		}
	}
}

func TestHeadSectionsUseRepositoryPaths(t *testing.T) {
	when := time.Now()
	results := &analyzer.Results{
		Files: []analyzer.FileAnalysis{{Path: "/tmp/x/docs/a.md", RelativePath: "a.md", Sections: []parser.Section{
			{StartLine: 4, Lines: []git.LineInfo{{LineNumber: 4, Timestamp: when}}}}}},
		Locations: map[string]analyzer.Location{"/tmp/x/docs/a.md": {Path: "docs/a.md"}},
	}
	if got := headSections(results)[sectionPlace{"docs/a.md", 4}]; len(got.Lines) != 1 {
		t.Fatalf("section: %+v", got)
	}
}
