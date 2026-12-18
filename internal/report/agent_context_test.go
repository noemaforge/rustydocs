package report

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/analyzer"
	"github.com/noemaforge/rustydocs/internal/config"
	"github.com/noemaforge/rustydocs/internal/git"
	"github.com/noemaforge/rustydocs/internal/parser"
)

// agentFixture models a review whose evidence is incomplete in several ways
// at once, built without Git so each input can be shuffled.
func agentFixture() AgentContextInput {
	now := fixedNow
	old := now.AddDate(0, 0, -400)
	recent := now.AddDate(0, 0, -2)
	cfg := config.DefaultConfig()
	cfg.ContentDir = "docs"
	if err := cfg.ApplyProfile(); err != nil {
		panic(err)
	}
	section := func(title string, start, end int, when *time.Time) parser.Chunk {
		c := parser.Chunk{Title: title, HeadingPath: []string{title}, Level: 1, StartLine: start, EndLine: end, IsHeader: true, LogicalKey: title}
		if when != nil {
			c.Lines = []git.LineInfo{{LineNumber: start, Author: "Writer", CommitHash: "c1", Timestamp: *when}}
		}
		return c
	}
	results := &analyzer.Results{
		Config: cfg, GeneratedAt: now,
		Files: []analyzer.FileAnalysis{
			{Path: "docs/edited.md", RelativePath: "docs/edited.md", Sections: []parser.Section{
				section("Old", 1, 4, &old), section("Edited", 5, 9, &recent), section("Trimmed", 10, 12, &old),
			}},
			{Path: "docs/unknown.md", RelativePath: "docs/unknown.md", HistoryMissing: true, Sections: []parser.Section{section("Unknown", 1, 3, nil)}},
			{Path: "docs/partial.md", RelativePath: "docs/partial.md", Sections: []parser.Section{section("Partial", 1, 2, &old)},
				Diagnostics: []analyzer.Diagnostic{{Code: "blame_failed", Severity: "warning", Message: "Git blame unavailable"}}},
			{Path: "docs/broken.md", RelativePath: "docs/broken.md", AnalysisStatus: "failed",
				Diagnostics: []analyzer.Diagnostic{{Code: "file_read_failed", Severity: "warning", Message: "Unable to read content file"}}},
		},
	}
	review := &git.Review{Base: "b", Head: "h", MergeBase: "m", Root: "/secret/checkout", Files: []git.ReviewFile{
		{Path: "docs/edited.md", Status: "modified", ChangedLines: []git.LineRange{{Start: 6, End: 7}, {Start: 20, End: 21}}, HunkLines: []git.LineRange{{Start: 3, End: 12}}},
		{Path: "docs/unknown.md", Status: "added", ChangedLines: []git.LineRange{{Start: 1, End: 3}}, HunkLines: []git.LineRange{{Start: 1, End: 3}}},
		{Path: "docs/partial.md", Status: "modified"},
		{Path: "docs/broken.md", Status: "modified"},
		{Path: "docs/new-name.md", OldPath: "docs/old-name.md", Status: "renamed"},
		{Path: "docs/gone.md", Status: "deleted"},
	}}
	evidence := func(path, title string, start, end int) *ComparisonEvidence {
		return &ComparisonEvidence{Path: path, Section: JSONSection{Title: title, HeadingPath: []string{title}, StartLine: start, EndLine: end}}
	}
	snapshot := buildJSON(results, cfg)
	idOf := func(title string) string {
		for _, f := range snapshot.Files {
			for _, s := range f.Sections {
				if s.Title == title {
					return s.ID
				}
			}
		}
		panic(title)
	}
	comparison := &Comparison{Version: "1.0", Warnings: []string{"some files failed analysis"}, Sections: []ComparisonSection{
		{ID: idOf("Old"), Status: "matched", Change: "unchanged", FreshnessCause: "unchanged", Before: evidence("docs/edited.md", "Old", 1, 4), After: evidence("docs/edited.md", "Old", 1, 4)},
		{ID: idOf("Edited"), Status: "matched", Change: "direct", FreshnessCause: "date_changed", Resolved: true, Before: evidence("docs/edited.md", "Edited", 5, 8), After: evidence("docs/edited.md", "Edited", 5, 9)},
		{ID: idOf("Trimmed"), Status: "matched", Change: "both", FreshnessCause: "unchanged", Before: evidence("docs/edited.md", "Trimmed", 9, 14), After: evidence("docs/edited.md", "Trimmed", 10, 12)},
		{ID: idOf("Partial"), Status: "matched", Change: "dependency_only", Reason: "incomplete Git history or dependency evidence", Before: evidence("docs/partial.md", "Partial", 1, 2), After: evidence("docs/partial.md", "Partial", 1, 2)},
		{ID: idOf("Unknown"), Status: "added", After: evidence("docs/unknown.md", "Unknown", 1, 3)},
		{ID: "section:dropped", Status: "removed", Before: evidence("docs/edited.md", "Dropped", 15, 18)},
		{ID: "section:gone-b", Status: "removed", Before: evidence("docs/gone.md", "Gone B", 4, 6)},
		{ID: "section:gone-a", Status: "removed", Before: evidence("docs/gone.md", "Gone A", 1, 3)},
		{ID: "section:old-name", Status: "unmatched", Reason: "absence is outside the known review scope", Before: evidence("docs/old-name.md", "Moved", 1, 2)},
	}}
	impact := &SnippetImpact{
		Head: SnippetImpactEvidence{Revision: "h", Coverage: DependencyCoverage{Scope: "configured_tree", Status: "partial", UnresolvedReferences: 1, Limitations: []string{"Some references could not be fully resolved."}}},
		Base: &SnippetImpactEvidence{Revision: "m", Coverage: DependencyCoverage{Scope: "configured_tree", Status: "complete"}},
		Snippets: []ChangedSnippet{{Path: "snippets/a.mdx", Status: "modified", Head: &ReusableUsage{ReusableID: "reusable:a", Path: "snippets/a.mdx", PageCount: 1, SectionCount: 1,
			Consumers: []ReusableConsumer{{FileID: "file:x", Path: "docs/other.mdx", SectionID: "section:x", Title: "Other", HeadingPath: []string{"Other"}, StartLine: 3, References: []ReferenceLocation{{Line: 4, Column: 2}}}}}}},
	}
	return AgentContextInput{
		Results: results, Config: cfg, Review: review, Comparison: comparison, SnippetImpact: impact,
		Selection: AgentSelection{ContentDir: "docs", Profile: cfg.ResolvedProfile.Name, ContentExtensions: cfg.ContentExtensions, ChangedFiles: 9, SelectedFiles: 6,
			Excluded: []AgentExclusion{{Kind: "outside_content_dir", Count: 2}, {Kind: "extension", Count: 1}}},
	}
}

func encodeAgent(t *testing.T, c AgentContext) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := WriteAgentContext(&buf, c); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAgentContextIncompleteEvidence(t *testing.T) {
	in := agentFixture()
	doc := BuildAgentContext(in)
	if doc.Status != AgentStatusIncomplete || doc.Coverage.Complete {
		t.Fatalf("status %q complete=%v", doc.Status, doc.Coverage.Complete)
	}
	want := []string{"analysis_failed", "comparison_partial", "file_not_analyzed", "history_missing", "history_partial"}
	if !slices.Equal(doc.Coverage.IncompleteReasons, want) {
		t.Fatalf("incomplete reasons = %v, want %v", doc.Coverage.IncompleteReasons, want)
	}
	// Unresolved references cannot hide a consumer of a file that exists.
	if !slices.Equal(doc.Coverage.Caveats, []string{"snippet_impact_partial"}) {
		t.Fatalf("caveats = %v", doc.Coverage.Caveats)
	}
	if c := doc.Coverage; c.AnalyzedFiles != 3 || c.FailedFiles != 1 || c.FilesMissingHistory != 1 || c.FilesPartialHistory != 1 {
		t.Fatalf("coverage = %+v", c)
	}
	paths := []string{}
	for _, f := range doc.Files {
		paths = append(paths, f.Path)
	}
	if !slices.Equal(paths, []string{"docs/broken.md", "docs/edited.md", "docs/gone.md", "docs/new-name.md", "docs/partial.md", "docs/unknown.md"}) {
		t.Fatalf("files not sorted by path: %v", paths)
	}
	edited := doc.Files[1]
	if len(edited.TouchedSections) != 2 || edited.TouchedSections[0].Title != "Edited" ||
		!slices.Equal(edited.TouchedSections[0].Touch.By, []string{"changed_lines", "content_changed"}) ||
		!slices.Equal(edited.TouchedSections[0].Touch.ChangedLines, []git.LineRange{{Start: 6, End: 7}}) {
		t.Fatalf("edited section: %+v", edited.TouchedSections)
	}
	// Text removed from a section changes its content without a changed head line.
	trimmed := edited.TouchedSections[1]
	if trimmed.Title != "Trimmed" || !slices.Equal(trimmed.Touch.By, []string{"content_changed"}) || len(trimmed.Touch.ChangedLines) != 0 {
		t.Fatalf("trimmed section: %+v", trimmed)
	}
	if len(edited.UntouchedSections) != 1 || edited.UntouchedSections[0].Touch != nil || !edited.UntouchedSections[0].AgeEvidence.EffectiveIsStale ||
		edited.UntouchedSections[0].Comparison.Change != "unchanged" {
		t.Fatalf("untouched section: %+v", edited.UntouchedSections)
	}
	if len(edited.RemovedSections) != 1 || edited.RemovedSections[0].BaseStartLine != 15 {
		t.Fatalf("removed sections in a modified file: %+v", edited.RemovedSections)
	}
	gone := doc.Files[2]
	if gone.FileID != nil || gone.AnalysisStatus != "not_applicable" || len(gone.RemovedSections) != 2 || gone.RemovedSections[0].Title != "Gone A" {
		t.Fatalf("deleted file: %+v", gone)
	}
	renamed := doc.Files[3]
	if renamed.OldPath != "docs/old-name.md" || renamed.AnalysisStatus != "missing" || len(renamed.RemovedSections) != 1 ||
		renamed.RemovedSections[0].Status != "unmatched" || renamed.RemovedSections[0].Reason == "" {
		t.Fatalf("renamed file: %+v", renamed)
	}
	unknown := doc.Files[5]
	if unknown.HistoryStatus != "missing" || unknown.TouchedSections[0].AgeEvidence.EffectiveAgeDays != nil ||
		unknown.TouchedSections[0].AgeEvidence.EffectiveIsStale || unknown.TouchedSections[0].Comparison.Status != "added" {
		t.Fatalf("unknown history must stay unassessed: %+v", unknown)
	}
	if doc.Comparison.Status != "partial" || doc.Comparison.Counts != (AgentComparisonCounts{Matched: 4, Added: 1, Removed: 3, Unmatched: 1, Resolved: 1, ContentChanged: 2, DependencyOnly: 1}) {
		t.Fatalf("comparison summary: %+v", doc.Comparison)
	}
	if doc.SnippetImpact.Status != "collected" || doc.SnippetImpact.Base == nil || len(doc.SnippetImpact.Snippets) != 1 ||
		doc.SnippetImpact.Snippets[0].Head.Consumers[0].Path != "docs/other.mdx" || doc.SnippetImpact.Snippets[0].Base != nil {
		t.Fatalf("snippet impact: %+v", doc.SnippetImpact)
	}
	codes := []string{}
	for _, d := range doc.Diagnostics {
		codes = append(codes, d.Code)
		if d.Code == "zero_matched_files" || d.Code == "scan_exclusions" || d.Code == "extension_skipped" {
			t.Fatalf("walk diagnostic leaked: %+v", d)
		}
	}
	if !slices.IsSorted(codes) || !slices.Contains(codes, "history_missing") || !slices.Contains(codes, "file_read_failed") {
		t.Fatalf("diagnostics: %v", codes)
	}
	if doc.Selection.Excluded[0].Kind != "extension" {
		t.Fatalf("exclusions not sorted by kind: %+v", doc.Selection.Excluded)
	}
	data := encodeAgent(t, doc)
	for _, banned := range []string{"/secret", "Writer", `"c1"`, "verdict", "priority", `"severity": "critical"`} {
		if bytes.Contains(data, []byte(banned)) {
			t.Fatalf("agent context contains %q:\n%s", banned, data)
		}
	}
}

// Input order must not change a single byte of the document.
func TestAgentContextDeterministicOrder(t *testing.T) {
	want := encodeAgent(t, BuildAgentContext(agentFixture()))
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 20; i++ {
		in := agentFixture()
		rng.Shuffle(len(in.Review.Files), func(a, b int) { in.Review.Files[a], in.Review.Files[b] = in.Review.Files[b], in.Review.Files[a] })
		rng.Shuffle(len(in.Results.Files), func(a, b int) { in.Results.Files[a], in.Results.Files[b] = in.Results.Files[b], in.Results.Files[a] })
		rng.Shuffle(len(in.Comparison.Sections), func(a, b int) {
			in.Comparison.Sections[a], in.Comparison.Sections[b] = in.Comparison.Sections[b], in.Comparison.Sections[a]
		})
		rng.Shuffle(len(in.Selection.Excluded), func(a, b int) {
			in.Selection.Excluded[a], in.Selection.Excluded[b] = in.Selection.Excluded[b], in.Selection.Excluded[a]
		})
		if got := encodeAgent(t, BuildAgentContext(in)); !bytes.Equal(got, want) {
			t.Fatalf("shuffled input changed the document:\n%s\nwant:\n%s", got, want)
		}
	}
}

func TestAgentContextStatuses(t *testing.T) {
	empty := func() AgentContextInput {
		in := agentFixture()
		in.Results.Files = nil
		in.Review.Files = []git.ReviewFile{}
		in.Comparison = &Comparison{Version: "1.0", Warnings: []string{}, Sections: []ComparisonSection{}}
		in.SnippetImpact = nil
		in.Selection = AgentSelection{ContentDir: "docs"}
		return in
	}
	for _, tc := range []struct {
		name    string
		modify  func(*AgentContextInput)
		status  string
		reasons []string
		snippet string
	}{
		{"empty diff", func(in *AgentContextInput) { in.SnippetSkipped = AgentSnippetNoChanges }, AgentStatusNoChanges, nil, AgentSnippetNoChanges},
		{"default skip reason", func(in *AgentContextInput) { in.Selection.ChangedFiles = 1 }, AgentStatusNoChanges, nil, AgentSnippetNotConfigured},
		{"disabled with a supporting change", func(in *AgentContextInput) {
			in.Selection.ChangedFiles = 1
			in.SnippetSkipped = AgentSnippetDisabled
			in.SupportingFileChanged = true
		}, AgentStatusIncomplete, []string{"snippet_impact_disabled"}, AgentSnippetDisabled},
		{"disabled with other changes", func(in *AgentContextInput) {
			in.Selection.ChangedFiles = 1
			in.SnippetSkipped = AgentSnippetDisabled
		}, AgentStatusNoChanges, nil, AgentSnippetDisabled},
		{"disabled without changes", func(in *AgentContextInput) { in.SnippetSkipped = AgentSnippetDisabled }, AgentStatusNoChanges, nil, AgentSnippetDisabled},
		{"repository metadata", func(in *AgentContextInput) {
			in.Results.Repositories = []analyzer.Repository{{ID: "repo:x", Path: ".", Status: "partial"}}
		}, AgentStatusIncomplete, []string{"repository_metadata_unavailable"}, AgentSnippetNotConfigured},
		{"comparison unavailable", func(in *AgentContextInput) { in.Comparison = nil }, AgentStatusIncomplete, []string{"comparison_unavailable"}, AgentSnippetNotConfigured},
		{"impact unavailable", func(in *AgentContextInput) {
			in.SnippetImpact = &SnippetImpact{Head: SnippetImpactEvidence{Coverage: impactCoverage(nil)}, Snippets: []ChangedSnippet{}}
			in.SupportingFileChanged = true
		}, AgentStatusIncomplete, []string{"snippet_impact_unavailable"}, agentSnippetUnavailable},
		{"impact unavailable without a supporting change", func(in *AgentContextInput) {
			in.SnippetImpact = &SnippetImpact{Head: SnippetImpactEvidence{Coverage: impactCoverage(nil)}, Snippets: []ChangedSnippet{}}
		}, AgentStatusNoChanges, nil, agentSnippetUnavailable},
		{"failed consumer scan", func(in *AgentContextInput) {
			in.SnippetImpact = &SnippetImpact{Head: SnippetImpactEvidence{Coverage: DependencyCoverage{Scope: "configured_tree", Status: "partial",
				Limitations: []string{"Some files could not be analyzed."}, JSONCoverage: JSONCoverage{FailedFiles: 1}}}, Snippets: []ChangedSnippet{}}
			in.SupportingFileChanged = true
		}, AgentStatusIncomplete, []string{"snippet_impact_partial"}, agentSnippetCollected},
		{"unresolved references with a supporting change", func(in *AgentContextInput) {
			in.SnippetImpact = &SnippetImpact{Head: SnippetImpactEvidence{Coverage: DependencyCoverage{Scope: "configured_tree", Status: "partial",
				UnresolvedReferences: 3, Limitations: []string{limitationReferences}}}, Snippets: []ChangedSnippet{}}
			in.SupportingFileChanged = true
		}, AgentStatusNoChanges, nil, agentSnippetCollected},
		{"snippet only", func(in *AgentContextInput) {
			in.SnippetImpact = &SnippetImpact{Head: SnippetImpactEvidence{Coverage: DependencyCoverage{Scope: "configured_tree", Status: "complete"}},
				Snippets: []ChangedSnippet{{Path: "snippets/a.mdx", Status: "deleted", Base: &ReusableUsage{PageCount: 1, SectionCount: 1}}}}
		}, AgentStatusReviewed, nil, agentSnippetCollected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := empty()
			tc.modify(&in)
			doc := BuildAgentContext(in)
			reasons := doc.Coverage.IncompleteReasons
			if doc.Status != tc.status || !slices.Equal(reasons, append([]string{}, tc.reasons...)) || doc.SnippetImpact.Status != tc.snippet {
				t.Fatalf("status %q reasons %v snippet %q, want %q %v %q", doc.Status, reasons, doc.SnippetImpact.Status, tc.status, tc.reasons, tc.snippet)
			}
		})
	}
}

func TestAgentContextFailureDocument(t *testing.T) {
	doc := AgentContextFailure(git.ReviewShallowHistory, "", "abc123")
	data := encodeAgent(t, doc)
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"schema", "version", "status", "error", "tool", "revisions", "analysis", "selection", "files", "comparison", "snippet_impact", "coverage", "diagnostics"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("failure document lacks %q:\n%s", key, data)
		}
	}
	if doc.Status != AgentStatusFailed || doc.Error.Code != "shallow_history" || !strings.Contains(doc.Error.Message, "fetch-depth: 0") ||
		doc.Tool.Version != nil || *doc.Tool.BuildRevision != "abc123" || string(decoded["files"]) != "[]" || string(decoded["revisions"]) != "null" {
		t.Fatalf("failure document:\n%s", data)
	}
	if unknown := AgentContextFailure("something new", "", ""); unknown.Error.Code != "review_failed" {
		t.Fatalf("unknown code kept: %+v", unknown.Error)
	}
	for code := range agentErrorMessages {
		if msg := AgentContextFailure(code, "", "").Error.Message; strings.ContainsAny(msg, `/\`) && code != git.ReviewShallowHistory {
			t.Fatalf("message for %s may look like a path: %q", code, msg)
		}
	}
}

func TestAgentContextHelpers(t *testing.T) {
	ranges := []git.LineRange{{Start: 1, End: 2}, {Start: 5, End: 9}, {Start: 12, End: 12}}
	if got := intersectRanges(ranges, 2, 6); !slices.Equal(got, []git.LineRange{{Start: 2, End: 2}, {Start: 5, End: 6}}) {
		t.Fatalf("intersect = %v", got)
	}
	if got := intersectRanges(nil, 1, 3); got == nil || len(got) != 0 {
		t.Fatalf("empty intersection must be an empty array: %#v", got)
	}
	a, b := "a", "b"
	one, two := 1, 2
	if compareOptional(nil, nil) != 0 || compareOptional(nil, &a) != -1 || compareOptional(&a, nil) != 1 || compareOptional(&a, &b) != -1 {
		t.Fatal("compareOptional")
	}
	if compareOptionalInt(nil, nil) != 0 || compareOptionalInt(nil, &one) != -1 || compareOptionalInt(&one, nil) != 1 || compareOptionalInt(&two, &one) != 1 {
		t.Fatal("compareOptionalInt")
	}
	if agentUsage(nil) != nil {
		t.Fatal("absent usage must stay null")
	}
}

// scopedFixture is one page whose sections the tests touch selectively.
type scopedFixture struct {
	in    AgentContextInput
	ids   map[string]string
	pages map[string]JSONSection
}

func newScopedFixture(t *testing.T, profile string, change git.ReviewFile, sections ...parser.Section) scopedFixture {
	t.Helper()
	now := fixedNow
	cfg := config.DefaultConfig()
	cfg.ContentDir = "docs"
	cfg.Profile = profile
	if err := cfg.ApplyProfile(); err != nil {
		t.Fatal(err)
	}
	results := &analyzer.Results{Config: cfg, GeneratedAt: now}
	if change.Status != "deleted" && change.Status != AgentFileMovedOut {
		results.Files = []analyzer.FileAnalysis{{Path: change.Path, RelativePath: change.Path, Sections: sections}}
	}
	fx := scopedFixture{ids: map[string]string{}, pages: map[string]JSONSection{}}
	for _, f := range buildJSON(results, cfg).Files {
		for _, s := range f.Sections {
			fx.ids[s.Title] = s.ID
			fx.pages[s.Title] = s
		}
	}
	fx.in = AgentContextInput{
		Results: results, Config: cfg, Review: &git.Review{Base: "b", Head: "h", MergeBase: "m", Files: []git.ReviewFile{change}},
		Comparison: &Comparison{Version: "1.0", Warnings: []string{}, Sections: []ComparisonSection{}},
		Selection:  AgentSelection{ContentDir: "docs", ChangedFiles: 1, SelectedFiles: 1},
	}
	return fx
}

func scopedSection(title string, start, end int, deps ...parser.Dependency) parser.Section {
	when := fixedNow.AddDate(0, 0, -2)
	return parser.Section{Title: title, HeadingPath: []string{title}, Level: 2, StartLine: start, EndLine: end, IsHeader: true, LogicalKey: title, Fingerprint: title + "-text",
		Lines: []git.LineInfo{{LineNumber: start, Author: "Writer", CommitHash: "c1", Timestamp: when}}, Dependencies: deps}
}

func (fx scopedFixture) row(status, title, reason string, before, after bool) ComparisonSection {
	row := ComparisonSection{ID: fx.ids[title], Status: status, Reason: reason}
	s := fx.pages[title]
	if before {
		row.Before = &ComparisonEvidence{Path: fx.in.Review.Files[0].Path, Section: s}
		if old := fx.in.Review.Files[0].OldPath; old != "" {
			row.Before.Path = old
		}
	}
	if after {
		row.After = &ComparisonEvidence{Path: fx.in.Review.Files[0].Path, Section: s}
	}
	return row
}

func sectionByTitle(f AgentFile, title string) (AgentSection, bool) {
	for _, s := range append(append([]AgentSection{}, f.TouchedSections...), f.UntouchedSections...) {
		if s.Title == title {
			return s, s.Touch != nil
		}
	}
	return AgentSection{}, false
}

// A removal that nothing replaced touches the section it was cut from, and a
// rename keeps its sections paired by heading path instead of listing every
// one as removed (#104 review).
func TestAgentContextRemovalsAndRenames(t *testing.T) {
	change := git.ReviewFile{Path: "docs/new.md", OldPath: "docs/old.md", Status: "renamed",
		HunkLines: []git.LineRange{{Start: 4, End: 9}}, RemovedLines: []git.LineRange{{Start: 7, End: 7}}, RemovalAnchors: []int{6}}
	fx := newScopedFixture(t, "markdown", change, scopedSection("A", 1, 8), scopedSection("B", 9, 13),
		scopedSection("Dup", 14, 15), scopedSection("Dup", 16, 17))
	fx.in.Comparison.Sections = []ComparisonSection{
		fx.row("removed", "A", "", true, false), fx.row("added", "A", "", false, true),
		fx.row("removed", "B", "", true, false), fx.row("added", "B", "", false, true),
		// Duplicate headings are ambiguous and are not paired; they still
		// exist at head, so they are not removals either.
		fx.row("unmatched", "Dup", reasonAmbiguousIdentity, true, false), fx.row("unmatched", "Dup", reasonAmbiguousIdentity, false, true),
	}
	fx.in.Comparison.Sections[0].Before.Section.ContentFingerprint = "old-a"
	doc := BuildAgentContext(fx.in)
	file := doc.Files[0]
	a, touched := sectionByTitle(file, "A")
	if !touched || !slices.Equal(a.Touch.By, []string{"content_changed", "removed_lines"}) || len(a.Touch.ChangedLines) != 0 ||
		a.Comparison.Status != "renamed" || a.Comparison.Change != "direct" {
		t.Fatalf("section with removed text: %+v %+v", a.Touch, a.Comparison)
	}
	if b, touched := sectionByTitle(file, "B"); touched || b.Comparison.Status != "renamed" || b.Comparison.Change != "unchanged" {
		t.Fatalf("unchanged renamed section: %+v", b.Comparison)
	}
	if len(file.RemovedSections) != 0 {
		t.Fatalf("paired or still-present sections listed as removed: %+v", file.RemovedSections)
	}
	if doc.Status != AgentStatusReviewed || !slices.Equal(doc.Coverage.Caveats, []string{"comparison_partial"}) {
		t.Fatalf("status %s, reasons %v, caveats %v", doc.Status, doc.Coverage.IncompleteReasons, doc.Coverage.Caveats)
	}
}

// A comparison gap counts only where the diff reached the section, and an
// ambiguous merge-base row whose heading survives is not a removal.
func TestAgentContextComparisonGapsFollowTheDiff(t *testing.T) {
	change := git.ReviewFile{Path: "docs/g.md", Status: "modified", ChangedLines: []git.LineRange{{Start: 10, End: 10}},
		HunkLines: []git.LineRange{{Start: 7, End: 10}}, RemovedLines: []git.LineRange{{Start: 10, End: 10}}}
	fx := newScopedFixture(t, "markdown", change, scopedSection("Note", 4, 6), scopedSection("Note", 7, 8), scopedSection("Other", 9, 10))
	fx.in.Comparison.Warnings = []string{warningAmbiguous}
	note := fx.row("unmatched", "Note", reasonAmbiguousIdentity, true, false)
	fx.in.Comparison.Sections = []ComparisonSection{note, fx.row("unmatched", "Note", reasonAmbiguousIdentity, false, true), fx.row("matched", "Other", "", true, true)}
	fx.in.Comparison.Sections[2].Change = "direct"
	doc := BuildAgentContext(fx.in)
	if doc.Status != AgentStatusReviewed || !slices.Equal(doc.Coverage.Caveats, []string{"comparison_partial"}) || len(doc.Files[0].RemovedSections) != 0 {
		t.Fatalf("gap outside the diff: status %s reasons %v caveats %v removed %+v", doc.Status, doc.Coverage.IncompleteReasons, doc.Coverage.Caveats, doc.Files[0].RemovedSections)
	}
	// The same ambiguity where the diff changed text is a gap. (The fixture's
	// head-side "Note" row is the second occurrence, lines 7-8.)
	fx.in.Review.Files[0].ChangedLines = []git.LineRange{{Start: 7, End: 7}}
	doc = BuildAgentContext(fx.in)
	if doc.Status != AgentStatusIncomplete || !slices.Equal(doc.Coverage.IncompleteReasons, []string{"comparison_partial"}) {
		t.Fatalf("gap inside the diff: %s %v", doc.Status, doc.Coverage.IncompleteReasons)
	}
	// So is any warning the rows do not explain.
	fx.in.Review.Files[0].ChangedLines = nil
	fx.in.Comparison.Warnings = []string{"some files failed analysis"}
	if doc = BuildAgentContext(fx.in); !slices.Equal(doc.Coverage.IncompleteReasons, []string{"comparison_partial"}) {
		t.Fatalf("unexplained warning: %v", doc.Coverage.IncompleteReasons)
	}
}

// Pages crossing the selection boundary are reviewed changes, not gaps.
func TestAgentContextPagesCrossingTheSelection(t *testing.T) {
	out := git.ReviewFile{Path: "archive/legacy.md", OldPath: "docs/legacy.md", Status: AgentFileMovedOut}
	fx := newScopedFixture(t, "markdown", out)
	legacy := ComparisonSection{ID: "section:legacy", Status: "unmatched", Reason: reasonOutsideReviewScope,
		Before: &ComparisonEvidence{Path: "docs/legacy.md", Section: JSONSection{Title: "Legacy", HeadingPath: []string{"Legacy"}, StartLine: 1, EndLine: 3}}}
	fx.in.Comparison.Sections = []ComparisonSection{legacy}
	fx.in.Comparison.Warnings = []string{warningUncertainAbsence}
	doc := BuildAgentContext(fx.in)
	file := doc.Files[0]
	if doc.Status != AgentStatusReviewed || file.Status != AgentFileMovedOut || file.OldPath != "docs/legacy.md" || file.FileID != nil ||
		file.AnalysisStatus != "not_applicable" || len(file.RemovedSections) != 1 || file.RemovedSections[0].Status != "removed" || file.RemovedSections[0].Reason != "" {
		t.Fatalf("moved out: %s %v %+v", doc.Status, doc.Coverage.IncompleteReasons, file)
	}

	in := git.ReviewFile{Path: "docs/legacy.md", OldPath: "archive/legacy.md", Status: AgentFileMovedIn,
		ChangedLines: []git.LineRange{{Start: 1, End: 3}}, HunkLines: []git.LineRange{{Start: 1, End: 3}}}
	fx = newScopedFixture(t, "markdown", in, scopedSection("Legacy", 1, 3))
	fx.in.Comparison.Sections = []ComparisonSection{fx.row("unmatched", "Legacy", reasonOutsideReviewScope, false, true)}
	fx.in.Comparison.Warnings = []string{warningUncertainAbsence}
	doc = BuildAgentContext(fx.in)
	file = doc.Files[0]
	if doc.Status != AgentStatusReviewed || len(file.TouchedSections) != 1 || file.TouchedSections[0].Comparison.Status != "added" ||
		file.TouchedSections[0].Comparison.Reason != "" || len(file.RemovedSections) != 0 {
		t.Fatalf("moved in: %s %v %+v", doc.Status, doc.Coverage.IncompleteReasons, file)
	}
}

func TestAgentContextFrontmatterChanges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change git.ReviewFile
		want   bool
	}{
		{"edited key", git.ReviewFile{Path: "docs/p.md", Status: "modified", ChangedLines: []git.LineRange{{Start: 2, End: 2}}, HeadLeadLines: 4}, true},
		{"removed key", git.ReviewFile{Path: "docs/p.md", Status: "modified", RemovedLines: []git.LineRange{{Start: 2, End: 2}}, RemovalAnchors: []int{1}, BaseLeadLines: 4}, true},
		// The whole block removed: the first section now starts on line 1.
		{"removed block", git.ReviewFile{Path: "docs/p.md", Status: "modified", RemovedLines: []git.LineRange{{Start: 1, End: 3}}, RemovalAnchors: []int{0}, BaseLeadLines: 4}, true},
		{"body edit", git.ReviewFile{Path: "docs/p.md", Status: "modified", ChangedLines: []git.LineRange{{Start: 6, End: 6}}, HeadLeadLines: 4}, false},
		// Removing the first heading leaves an anchor above the new first
		// section, but the merge base shows the removed lines were a section.
		{"removed heading", git.ReviewFile{Path: "docs/p.md", Status: "modified", RemovedLines: []git.LineRange{{Start: 5, End: 6}}, RemovalAnchors: []int{4}, BaseLeadLines: 4}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := 5
			if tc.name == "removed block" {
				start = 1
			}
			fx := newScopedFixture(t, "markdown", tc.change, scopedSection("Guide", start, start+2))
			base := fx.row("matched", "Guide", "", true, true)
			base.Before.Section.StartLine, base.Before.Section.EndLine = 5, 7
			fx.in.Comparison.Sections = []ComparisonSection{base}
			doc := BuildAgentContext(fx.in)
			if got := doc.Files[0].FrontmatterChanged; got != tc.want {
				t.Fatalf("frontmatter_changed = %v, want %v", got, tc.want)
			}
			if tc.want && len(doc.Files[0].TouchedSections) != 0 && tc.name != "removed block" {
				t.Fatalf("a frontmatter edit touched a section: %+v", doc.Files[0].TouchedSections)
			}
		})
	}
	// Without a comparison, the merge base's lead still places a removal.
	change := git.ReviewFile{Path: "docs/p.md", Status: "modified", RemovedLines: []git.LineRange{{Start: 2, End: 2}}, RemovalAnchors: []int{1}, BaseLeadLines: 3}
	fx := newScopedFixture(t, "markdown", change, scopedSection("Guide", 4, 6))
	fx.in.Comparison = nil
	if doc := BuildAgentContext(fx.in); !doc.Files[0].FrontmatterChanged {
		t.Fatal("removal above the first section without a comparison")
	}
}

// A (preamble) section starts right after the frontmatter, so its blank
// separator lines are both lead and section lines. An edit of the lead alone,
// at either side, is a frontmatter edit; one that reaches body text touches
// the section.
func TestAgentContextLeadEdits(t *testing.T) {
	run := func(change git.ReviewFile, headStart, baseStart int, comparison bool) AgentFile {
		t.Helper()
		fx := newScopedFixture(t, "markdown", change, scopedSection("(preamble)", headStart, headStart+3))
		if comparison {
			row := fx.row("matched", "(preamble)", "", true, true)
			row.Change = "unchanged"
			row.Before.Section.StartLine, row.Before.Section.EndLine = baseStart, baseStart+3
			fx.in.Comparison.Sections = []ComparisonSection{row}
		} else {
			fx.in.Comparison = nil
		}
		return BuildAgentContext(fx.in).Files[0]
	}
	removed := func(start, end, lead int) git.ReviewFile {
		return git.ReviewFile{Path: "docs/p.md", Status: "modified", RemovedLines: []git.LineRange{{Start: start, End: end}},
			RemovalAnchors: []int{start - 1}, RemovalRuns: []git.LineRange{{Start: start, End: end}}, BaseLeadLines: lead}
	}
	for _, tc := range []struct {
		name                 string
		change               git.ReviewFile
		headStart, baseStart int
		comparison           bool
		touched              bool
	}{
		{"frontmatter and separator removed", removed(1, 4, 4), 1, 4, true, false},
		{"frontmatter and separator removed, no comparison", removed(1, 4, 4), 1, 4, false, false},
		{"separator removed", removed(4, 4, 4), 4, 4, true, false},
		{"lead and body removed", removed(1, 5, 4), 1, 4, true, true},
		{"separator added", git.ReviewFile{Path: "docs/p.md", Status: "modified", ChangedLines: []git.LineRange{{Start: 4, End: 4}}, HeadLeadLines: 4}, 4, 4, true, false},
		{"frontmatter and separator added", git.ReviewFile{Path: "docs/p.md", Status: "modified", ChangedLines: []git.LineRange{{Start: 1, End: 4}}, HeadLeadLines: 4}, 4, 1, true, false},
		{"lead and body added", git.ReviewFile{Path: "docs/p.md", Status: "modified", ChangedLines: []git.LineRange{{Start: 1, End: 5}}, HeadLeadLines: 4}, 4, 1, true, true},
	} {
		file := run(tc.change, tc.headStart, tc.baseStart, tc.comparison)
		if !file.FrontmatterChanged || (len(file.TouchedSections) > 0) != tc.touched {
			t.Errorf("%s: frontmatter_changed=%v touched=%+v", tc.name, file.FrontmatterChanged, file.TouchedSections)
		}
		if tc.touched && len(tc.change.ChangedLines) > 0 && !slices.Equal(file.TouchedSections[0].Touch.ChangedLines, []git.LineRange{{Start: 5, End: 5}}) {
			t.Errorf("%s: section changed lines include the lead: %+v", tc.name, file.TouchedSections[0].Touch.ChangedLines)
		}
	}
}

// Unresolved references count as a gap only where the resolver reports them
// (the stderr note's gate) and only in a section the change touched.
func TestAgentContextDependencyGaps(t *testing.T) {
	unresolved := parser.Dependency{Reference: "Card", Line: 2, Status: "unresolved"}
	change := git.ReviewFile{Path: "docs/p.mdx", Status: "modified", ChangedLines: []git.LineRange{{Start: 2, End: 2}}}
	for _, tc := range []struct {
		profile string
		start   int
		reasons []string
		caveats []string
	}{
		{"hugo", 1, nil, []string{"dependency_evidence_incomplete"}},
		{"mintlify", 1, []string{"dependency_evidence_incomplete"}, nil},
		{"mintlify", 5, nil, []string{"dependency_evidence_incomplete"}},
	} {
		fx := newScopedFixture(t, tc.profile, change, scopedSection("Body", tc.start, tc.start+3, unresolved))
		doc := BuildAgentContext(fx.in)
		if !slices.Equal(doc.Coverage.IncompleteReasons, append([]string{}, tc.reasons...)) || !slices.Equal(doc.Coverage.Caveats, append([]string{}, tc.caveats...)) ||
			doc.Coverage.SectionsWithIncompleteDependencies != len(tc.reasons) {
			t.Errorf("%s at line %d: reasons %v caveats %v count %d", tc.profile, tc.start, doc.Coverage.IncompleteReasons, doc.Coverage.Caveats,
				doc.Coverage.SectionsWithIncompleteDependencies)
		}
	}
	// A partial reference is not hidden by the gate.
	partial := parser.Dependency{Reference: "note", Line: 2, Status: "partial", Issues: []parser.SupportIssue{{Code: "reusable_support_missing", Reference: ".Site.Data.v"}}}
	fx := newScopedFixture(t, "hugo", change, scopedSection("Body", 1, 4, partial))
	if doc := BuildAgentContext(fx.in); !slices.Contains(doc.Coverage.IncompleteReasons, "dependency_evidence_incomplete") {
		t.Errorf("partial reference under hugo: %v", doc.Coverage.IncompleteReasons)
	}
}

func TestAgentContextDiagnosticsTotalOrder(t *testing.T) {
	in := agentFixture()
	in.Results.Files[2].Diagnostics = append(in.Results.Files[2].Diagnostics,
		analyzer.Diagnostic{Code: "blame_failed", Severity: "error", Message: "Git blame unavailable"})
	want := encodeAgent(t, BuildAgentContext(in))
	slices.Reverse(in.Results.Files[2].Diagnostics)
	if got := encodeAgent(t, BuildAgentContext(in)); !bytes.Equal(got, want) {
		t.Fatalf("diagnostics differing only in severity are not totally ordered")
	}
}

// Removing the first body line right after the frontmatter anchors the
// removal on the frontmatter's closing line, above the first section. The run
// reaches past the merge base's lead, so it removed body text and belongs to
// the first section, with or without a comparison.
func TestAgentContextRemovalAboveTheFirstSection(t *testing.T) {
	// Base: "---", "title: x", "---", "First.", "Second.", "", "# H"; head
	// drops "First.", so (preamble) starts on head line 4.
	change := git.ReviewFile{Path: "docs/a.md", Status: "modified", RemovedLines: []git.LineRange{{Start: 4, End: 4}},
		RemovalAnchors: []int{3}, RemovalRuns: []git.LineRange{{Start: 4, End: 4}}, BaseLeadLines: 3}
	for _, comparison := range []bool{true, false} {
		fx := newScopedFixture(t, "markdown", change, scopedSection("(preamble)", 4, 5), scopedSection("H", 6, 6))
		if comparison {
			row := fx.row("matched", "(preamble)", "", true, true)
			row.Change = "direct"
			row.Before.Section.StartLine, row.Before.Section.EndLine = 4, 6
			fx.in.Comparison.Sections = []ComparisonSection{row}
		} else {
			fx.in.Comparison = nil
		}
		file := BuildAgentContext(fx.in).Files[0]
		if file.FrontmatterChanged || len(file.TouchedSections) != 1 || file.TouchedSections[0].Title != "(preamble)" ||
			!slices.Contains(file.TouchedSections[0].Touch.By, "removed_lines") {
			t.Errorf("comparison %v: frontmatter_changed=%v touched=%+v", comparison, file.FrontmatterChanged, file.TouchedSections)
		}
	}
}

// An import declaration edit is not frontmatter and not a section's own text.
// It sets imports_changed and touches each section that uses a name the edit
// bound, unless the comparison shows that section's dependencies unchanged.
func TestAgentContextImportEdits(t *testing.T) {
	uses := func(name string, line int) parser.Dependency {
		return parser.Dependency{Reference: name, Line: line, Status: "resolved"}
	}
	// Head: frontmatter 1-3, blank 4, imports 5-6, blank 7, "## H" 8-9 using
	// A, "## I" 10-11 using B; the edit retargets A's import on line 5.
	retarget := git.ReviewFile{Path: "docs/p.mdx", Status: "modified", ChangedLines: []git.LineRange{{Start: 5, End: 5}},
		RemovedLines: []git.LineRange{{Start: 5, End: 5}}, HeadLeadLines: 4, BaseLeadLines: 4,
		HeadImportLines: []git.LineRange{{Start: 5, End: 7}}, BaseImportLines: []git.LineRange{{Start: 5, End: 7}},
		ImportBindingsChanged: []string{"A"}}
	// The same import removed outright: a run anchored on the blank line 4.
	removed := git.ReviewFile{Path: "docs/p.mdx", Status: "modified", RemovedLines: []git.LineRange{{Start: 5, End: 5}},
		RemovalAnchors: []int{4}, RemovalRuns: []git.LineRange{{Start: 5, End: 5}}, BaseLeadLines: 4,
		BaseImportLines: []git.LineRange{{Start: 5, End: 7}}, ImportBindingsChanged: []string{"A"}}
	for _, tc := range []struct {
		name       string
		change     git.ReviewFile
		comparison string // the change of H's comparison row; "" for none
		touched    []string
	}{
		{"retarget, dependency changed", retarget, "dependency_only", []string{"H"}},
		{"retarget, no comparison", retarget, "", []string{"H"}},
		{"reformatted, dependencies unchanged", retarget, "unchanged", []string{}},
		{"removed import", removed, "dependency_only", []string{"H"}},
		{"removed import, no comparison", removed, "", []string{"H"}},
	} {
		fx := newScopedFixture(t, "mintlify", tc.change, scopedSection("H", 8, 9, uses("A", 9)), scopedSection("I", 10, 11, uses("B", 11)))
		if tc.comparison != "" {
			row := fx.row("matched", "H", "", true, true)
			row.Change = tc.comparison
			fx.in.Comparison.Sections = []ComparisonSection{row}
		} else {
			fx.in.Comparison = nil
		}
		file := BuildAgentContext(fx.in).Files[0]
		if file.FrontmatterChanged || !file.ImportsChanged || !slices.Equal(titles(file.TouchedSections), tc.touched) {
			t.Errorf("%s: frontmatter_changed=%v imports_changed=%v touched=%v", tc.name, file.FrontmatterChanged, file.ImportsChanged, titles(file.TouchedSections))
			continue
		}
		if len(tc.touched) > 0 && !slices.Equal(file.TouchedSections[0].Touch.By, []string{"import_changed"}) {
			t.Errorf("%s: touched by %v", tc.name, file.TouchedSections[0].Touch.By)
		}
	}
}

func titles(sections []AgentSection) []string {
	out := []string{}
	for _, s := range sections {
		out = append(out, s.Title)
	}
	return out
}
