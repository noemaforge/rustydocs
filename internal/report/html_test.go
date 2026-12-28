package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/analyzer"
	"github.com/noemaforge/rustydocs/internal/config"
	"github.com/noemaforge/rustydocs/internal/git"
	"github.com/noemaforge/rustydocs/internal/parser"
	"github.com/noemaforge/rustydocs/internal/testutil"
)

// fixedNow is the pinned "now" used by these tests. Choosing a stable instant
// (not time.Now) makes day-deltas exact and reproducible across formats.
var fixedNow = time.Date(2026, time.June, 24, 12, 0, 0, 0, time.UTC)

// pinNow pins the package-level nowFunc to fixedNow and restores time.Now after
// the test. Day-counts are computed off fixedNow, so all timestamps in the
// hand-built Results are derived from it.
func pinNow(t *testing.T) {
	t.Helper()
	nowFunc = func() time.Time { return fixedNow }
	t.Cleanup(func() { nowFunc = time.Now })
}

// daysAgo returns a timestamp exactly n*24h before the pinned now, so that
// int(nowFunc().Sub(ts).Hours()/24) == n exactly (wall-clock arithmetic, no
// calendar/DST drift).
func daysAgo(n int) time.Time {
	return fixedNow.Add(-time.Duration(n) * 24 * time.Hour)
}

// bugfixResults builds a Results exercising every reporting branch the bug
// fixes (#55, #56) and the reusable tables depend on:
//   - a critical stale section (~400 days old) with real line history,
//   - a stale section with EMPTY Lines (LastUpdated() == nil) — the
//     reusable-only-stale shape that must render as "unknown"/"—", never 999,
//   - a file-level reusable that is fresh and one with an unknown date,
//   - a file with HistoryMissing == true (not stale) for the #55 warning,
//   - top-level AllReusables with a fresh and an unknown-date entry.
func bugfixResults(t *testing.T) (*analyzer.Results, *config.Config) {
	t.Helper()

	critTS := daysAgo(400) // >= Critical (365) => class "critical"
	critFile := daysAgo(400)

	criticalSection := parser.Chunk{
		Title:     "Installation Guide",
		Level:     2,
		StartLine: 12,
		EndLine:   20,
		IsHeader:  true,
		Lines: []git.LineInfo{
			{LineNumber: 12, Author: "Ada Lovelace", Timestamp: daysAgo(420)},
			{LineNumber: 13, Author: "Grace Hopper", Timestamp: critTS},
		},
	}

	// Reusable-only-stale shape: a stale section with no line history. Its
	// LastUpdated() is nil, so it has no resolvable date. See #56.
	unknownSection := parser.Chunk{
		Title:     "Shared Snippet",
		Level:     2,
		StartLine: 30,
		EndLine:   34,
		IsHeader:  true,
		Lines:     nil, // empty => LastUpdated() == nil
	}

	freshReusableTS := daysAgo(3)

	staleFile := analyzer.FileAnalysis{
		Path:                 "docs/setup.md",
		RelativePath:         "docs/setup.md",
		Sections:             []parser.Section{criticalSection, unknownSection},
		StaleSections:        []parser.Section{criticalSection, unknownSection},
		EffectiveLastUpdated: &critFile,
		OldestSectionDate:    &critFile,
		DaysStale:            400,
		OldestSectionDays:    400,
		Reusables: []analyzer.ReusableInfo{
			{Name: "fresh-include", LastUpdated: &freshReusableTS, IsFresh: true, LastAuthor: "Katherine Johnson"},
			{Name: "unknown-include", LastUpdated: nil},
		},
	}

	// #55: a file with no git history must NOT be treated as fresh; it is not
	// stale (no StaleSections) but must be counted in FilesMissingHistory.
	missingHistoryFile := analyzer.FileAnalysis{
		Path:           "docs/uncommitted.md",
		RelativePath:   "docs/uncommitted.md",
		HistoryMissing: true,
	}

	allReusableFreshTS := daysAgo(10)
	cfg := config.DefaultConfig()
	cfg.ContentDir = "docs"

	res := &analyzer.Results{
		Files:       []analyzer.FileAnalysis{staleFile, missingHistoryFile},
		Config:      cfg,
		GeneratedAt: fixedNow,
		AllReusables: []analyzer.ReusableInfo{
			{Name: "top-fresh", LastUpdated: &allReusableFreshTS, IsFresh: true, LastAuthor: "Margaret Hamilton"},
			{Name: "top-unknown", LastUpdated: nil},
		},
	}
	return res, cfg
}

func TestGenerateHTML(t *testing.T) {
	pinNow(t)
	res, cfg := bugfixResults(t)

	out := filepath.Join(t.TempDir(), "out.html")
	if err := GenerateHTML(res, cfg, out); err != nil {
		t.Fatalf("GenerateHTML: %v (template execution must not error)", err)
	}

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)

	if !strings.Contains(html, "Stale Documentation Report") {
		t.Error("HTML missing report title")
	}
	if !strings.Contains(html, "docs/setup.md") {
		t.Error("HTML missing stale file RelativePath")
	}
	if !strings.Contains(html, "Installation Guide") {
		t.Error("HTML missing the critical section title")
	}
	// The critical section is >= 365 days old, so it must carry the "critical"
	// staleness class on its row.
	if !strings.Contains(html, `class="critical"`) {
		t.Errorf("HTML missing critical staleness class:\n%s", html)
	}
	// 400 is the exact day-delta for the critical section under the pinned now.
	if !strings.Contains(html, "400") {
		t.Error("HTML missing the 400-day staleness value for the critical section")
	}
}

// TestGenerateHTMLReusablesTable pins the top-level "Reusable Components"
// table. html.go always built TemplateData.Reusables and the template never
// referenced it, so the HTML report silently dropped every reusable while
// Markdown and JSON listed them. The table must render outside the tab
// sections (reusables are not per-tab) with one row per entry, carrying the
// fresh/stale/unknown status class, and it must be omitted entirely when there
// are no reusables.
func TestGenerateHTMLReusablesTable(t *testing.T) {
	pinNow(t)
	res, cfg := bugfixResults(t)

	out := filepath.Join(t.TempDir(), "out.html")
	if err := GenerateHTML(res, cfg, out); err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)

	if !strings.Contains(html, "Reusable Components (2)") {
		t.Errorf("HTML missing the Reusable Components heading and count:\n%s", html)
	}
	// A reusable with a known date renders its date, "Fresh" and its author.
	freshRow := regexp.MustCompile(`(?s)<tr class="fresh">.*?top-fresh</td>.*?<td>2026-06-14</td>.*?<td>Fresh</td>.*?<td>Margaret Hamilton</td>`)
	if !freshRow.MatchString(html) {
		t.Errorf("HTML: fresh reusable row did not render:\n%s", html)
	}
	// One with no resolvable date stays Unknown rather than becoming fresh.
	unknownRow := regexp.MustCompile(`(?s)<tr class="unknown">.*?top-unknown</td>.*?<td>Unknown</td>.*?<td>Unknown</td>.*?<td>Unknown</td>`)
	if !unknownRow.MatchString(html) {
		t.Errorf("HTML: unknown-date reusable row did not render:\n%s", html)
	}
	// The table remains available without any review status tabs.
	if !strings.Contains(html, `<table class="sections-table reusables-table">`) || strings.Contains(html, `<div class="tabs">`) {
		t.Error("global reusable table missing or obsolete tabs remain")
	}
	// Every status class the generator can emit must exist in the stylesheet
	// (or be deliberately unstyled): guard against a row class with no rule.
	for _, cls := range []string{".reusables-table tr.fresh", ".reusables-table tr.stale"} {
		if !strings.Contains(html, cls) {
			t.Errorf("stylesheet missing rule for %q", cls)
		}
	}

	// With no reusables at all the section disappears entirely.
	res.AllReusables = nil
	empty := filepath.Join(t.TempDir(), "empty.html")
	if err := GenerateHTML(res, cfg, empty); err != nil {
		t.Fatalf("GenerateHTML (no reusables): %v", err)
	}
	emptyData, err := os.ReadFile(empty)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(emptyData), "Reusable Components") {
		t.Error("HTML rendered the Reusable Components section with no reusables")
	}
}

// TestUnknownDateConsistency pins #56: a stale section with no resolvable date
// must render as unknown ("—" days, "unknown" class/level) across HTML, JSON,
// and Markdown — never a fabricated 999/0 mislabeled critical.
func TestUnknownDateConsistency(t *testing.T) {
	pinNow(t)
	res, cfg := bugfixResults(t)
	dir := t.TempDir()

	// --- HTML ---
	htmlOut := filepath.Join(dir, "out.html")
	if err := GenerateHTML(res, cfg, htmlOut); err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	htmlData, err := os.ReadFile(htmlOut)
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlData)

	// The unknown-date section row uses the "unknown" class and renders an em
	// dash for the day count (template: {{if .DateKnown}}{{.DaysStale}}{{else}}—{{end}}).
	// Scope the check to the "Shared Snippet" row so it can't pass off unrelated
	// HTML (e.g. the missing-history banner also contains an em dash).
	unknownRow := regexp.MustCompile(`(?s)<tr class="unknown">.*?<td>Shared Snippet</td>.*?<td>Unknown</td>.*?<td>—</td>`)
	if !unknownRow.MatchString(html) {
		t.Errorf("HTML: unknown-date section row did not render unknown class + em-dash days:\n%s", html)
	}
	// The unknown-date section must never be labeled critical via a fabricated
	// 999 rendered as a table cell. (A bare "999" also appears as a CSS color
	// "#999" in the template, so scope the check to a day-count <td>.)
	if strings.Contains(html, ">999<") {
		t.Error("HTML: fabricated 999 day count leaked for unknown-date section")
	}

	// --- JSON ---
	jsonOut := filepath.Join(dir, "out.json")
	if err := GenerateJSON(res, cfg, jsonOut); err != nil {
		t.Fatalf("GenerateJSON: %v", err)
	}
	jsonData, err := os.ReadFile(jsonOut)
	if err != nil {
		t.Fatal(err)
	}
	var report JSONReport
	if err := json.Unmarshal(jsonData, &report); err != nil {
		t.Fatalf("JSON output is not valid: %v", err)
	}

	var unknownLevel, criticalLevel string
	for _, f := range report.Files {
		if f.Path != "docs/setup.md" {
			continue
		}
		for _, s := range f.Sections {
			switch s.Title {
			case "Shared Snippet":
				unknownLevel = s.Level
			case "Installation Guide":
				criticalLevel = s.Level
			}
		}
	}
	if unknownLevel != "unknown" {
		t.Errorf("JSON: unknown-date section level = %q, want \"unknown\"", unknownLevel)
	}
	if criticalLevel != "critical" {
		t.Errorf("JSON: critical section level = %q, want \"critical\"", criticalLevel)
	}

	// --- Markdown ---
	mdOut := filepath.Join(dir, "out.md")
	if err := GenerateMarkdown(res, cfg, mdOut); err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	mdData, err := os.ReadFile(mdOut)
	if err != nil {
		t.Fatal(err)
	}
	md := string(mdData)

	// The unknown-date section's days cell is "—" (em dash), not a fabricated
	// "999" or "0".
	if !strings.Contains(md, "| Shared Snippet | Unknown | — |") {
		t.Errorf("Markdown: unknown-date section did not render Unknown/em-dash cells:\n%s", md)
	}
	if strings.Contains(md, "| 999 |") {
		t.Error("Markdown: fabricated | 999 | day count present for unknown-date section")
	}
	if strings.Contains(md, "| Shared Snippet | Unknown | 0 |") {
		t.Error("Markdown: fabricated 0-day count present for unknown-date section")
	}
}

// TestBlamelessSectionShowsFoldedDate pins the display rule for the
// stale-but-no-blame shape: a section with no line history that was counted
// stale only through a resolved include shows the date the classification
// used (Chunk.EffectiveLastUpdated) instead of "Unknown" — counting a row in
// stale_sections while displaying Unknown hid why it was there. A blameless
// section with no folded date at all still renders Unknown (#56).
func TestBlamelessSectionShowsFoldedDate(t *testing.T) {
	pinNow(t)
	folded := daysAgo(400) // >= Critical (365) => class "critical"
	foldedStr := folded.Format("2006-01-02")

	foldedSection := parser.Chunk{
		Title:                "Guide",
		Level:                1,
		StartLine:            10,
		EndLine:              12,
		IsHeader:             true,
		Lines:                nil, // no blame of its own: the page was never committed
		EffectiveLastUpdated: &folded,
	}
	trulyUnknown := parser.Chunk{
		Title:                "Mystery",
		Level:                1,
		StartLine:            20,
		EndLine:              22,
		IsHeader:             true,
		Lines:                nil,
		EffectiveLastUpdated: nil,
	}
	file := analyzer.FileAnalysis{
		Path:                 "docs/page.mdx",
		RelativePath:         "docs/page.mdx",
		HistoryMissing:       true,
		Sections:             []parser.Section{foldedSection, trulyUnknown},
		StaleSections:        []parser.Section{foldedSection, trulyUnknown},
		EffectiveLastUpdated: &folded,
		OldestSectionDate:    &folded,
		DaysStale:            400,
		OldestSectionDays:    400,
	}
	cfg := config.DefaultConfig()
	cfg.ContentDir = "docs"
	res := &analyzer.Results{Files: []analyzer.FileAnalysis{file}, Config: cfg, GeneratedAt: fixedNow}
	dir := t.TempDir()

	// --- HTML ---
	htmlOut := filepath.Join(dir, "out.html")
	if err := GenerateHTML(res, cfg, htmlOut); err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	htmlData, err := os.ReadFile(htmlOut)
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlData)
	guideRow := regexp.MustCompile(`(?s)<tr class="critical">.*?<td>Guide</td>.*?<td>` + foldedStr + `</td>`)
	if !guideRow.MatchString(html) {
		t.Errorf("HTML: blameless folded-stale row did not render the folded date with the critical class:\n%s", html)
	}
	mysteryRow := regexp.MustCompile(`(?s)<tr class="unknown">.*?<td>Mystery</td>.*?<td>Unknown</td>`)
	if !mysteryRow.MatchString(html) {
		t.Errorf("HTML: blameless dateless row did not render Unknown/unknown class:\n%s", html)
	}

	// --- Markdown ---
	mdOut := filepath.Join(dir, "out.md")
	if err := GenerateMarkdown(res, cfg, mdOut); err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	mdData, err := os.ReadFile(mdOut)
	if err != nil {
		t.Fatal(err)
	}
	md := string(mdData)
	if !strings.Contains(md, "| Guide | "+foldedStr+" | 400 |") {
		t.Errorf("Markdown: blameless folded-stale row did not render the folded date and day count:\n%s", md)
	}
	if !strings.Contains(md, "| Mystery | Unknown | — |") {
		t.Errorf("Markdown: blameless dateless row did not render Unknown/em-dash:\n%s", md)
	}

	// --- JSON ---
	// The JSON level must follow the same date as the other formats: a
	// counted stale section with no blame of its own used to keep
	// level "unknown" and no last_updated, contradicting its own count.
	jsonOut := filepath.Join(dir, "out.json")
	if err := GenerateJSON(res, cfg, jsonOut); err != nil {
		t.Fatalf("GenerateJSON: %v", err)
	}
	jsonData, err := os.ReadFile(jsonOut)
	if err != nil {
		t.Fatal(err)
	}
	var report JSONReport
	if err := json.Unmarshal(jsonData, &report); err != nil {
		t.Fatalf("JSON output is not valid: %v", err)
	}
	var guideLevel, mysteryLevel, guideDate string
	for _, f := range report.Files {
		if f.Path != "docs/page.mdx" {
			continue
		}
		for _, s := range f.Sections {
			switch s.Title {
			case "Guide":
				guideLevel, guideDate = s.Level, s.EffectiveLastChange.Date.Format(time.RFC3339)
			case "Mystery":
				mysteryLevel = s.Level
			}
		}
	}
	if guideLevel != "critical" {
		t.Errorf("JSON: blameless folded-stale section level = %q, want \"critical\"", guideLevel)
	}
	if guideDate != folded.Format(time.RFC3339) {
		t.Errorf("JSON: blameless folded-stale section last_updated = %q, want %q", guideDate, folded.Format(time.RFC3339))
	}
	if mysteryLevel != "unknown" {
		t.Errorf("JSON: blameless dateless section level = %q, want \"unknown\"", mysteryLevel)
	}
}

// TestMissingHistoryReporting pins #55: a file with no git history is surfaced
// as "files missing history" (unknown), not silently dropped or treated as
// fresh, in every format.
func TestMissingHistoryReporting(t *testing.T) {
	pinNow(t)
	res, cfg := bugfixResults(t)
	dir := t.TempDir()

	// --- JSON summary ---
	jsonOut := filepath.Join(dir, "out.json")
	if err := GenerateJSON(res, cfg, jsonOut); err != nil {
		t.Fatalf("GenerateJSON: %v", err)
	}
	jsonData, err := os.ReadFile(jsonOut)
	if err != nil {
		t.Fatal(err)
	}
	var report JSONReport
	if err := json.Unmarshal(jsonData, &report); err != nil {
		t.Fatalf("JSON output is not valid: %v", err)
	}
	if report.Summary.FilesMissingHistory != 1 {
		t.Errorf("JSON files_missing_history = %d, want 1", report.Summary.FilesMissingHistory)
	}

	// --- Markdown ---
	mdOut := filepath.Join(dir, "out.md")
	if err := GenerateMarkdown(res, cfg, mdOut); err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	mdData, err := os.ReadFile(mdOut)
	if err != nil {
		t.Fatal(err)
	}
	md := string(mdData)
	if !strings.Contains(md, "no git history") {
		t.Errorf("Markdown missing the 'no git history' note:\n%s", md)
	}

	// --- HTML ---
	htmlOut := filepath.Join(dir, "out.html")
	if err := GenerateHTML(res, cfg, htmlOut); err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	htmlData, err := os.ReadFile(htmlOut)
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlData)
	// Template emits the warning under {{if .FilesMissingHistory}}.
	if !strings.Contains(html, "had no git history") {
		t.Errorf("HTML missing the missing-history warning note:\n%s", html)
	}
}

// A report must say that its stale count may be too low because blame failed.
func TestBlameFailureReporting(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.Commit(time.Now().AddDate(-1, 0, 0), "init", map[string]string{"docs/a.md": "# A\n\nold\n"})
	render := func() string {
		t.Helper()
		cfg := config.DefaultConfig()
		cfg.ContentDir = repo.Path("docs")
		res, err := analyzer.Analyze(cfg)
		if err != nil {
			t.Fatal(err)
		}
		var out string
		for name, generate := range map[string]func(*analyzer.Results, *config.Config, string) error{"md": GenerateMarkdown, "html": GenerateHTML} {
			path := filepath.Join(t.TempDir(), name)
			if err := generate(res, cfg, path); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			out += string(data)
		}
		return out
	}
	if out := render(); strings.Contains(out, "blame failed") {
		t.Errorf("a clean scan reports a failure:\n%s", out)
	}
	if out, err := git.Command(repo.Dir, "config", "blame.ignoreRevsFile", "missing-list").CombinedOutput(); err != nil {
		t.Fatalf("git config: %v\n%s", err, out)
	}
	out := render()
	for _, want := range []string{"the stale count may be too low):** 1\n", "git blame failed on 1 file(s)"} {
		if !strings.Contains(out, want) {
			t.Errorf("reports lack %q:\n%s", want, out)
		}
	}
}

// TestReusableRendering exercises the reusable-table branches in all three
// generators, including both the fresh and unknown-date variants for file-level
// and top-level reusables.
func TestReusableRendering(t *testing.T) {
	pinNow(t)
	res, cfg := bugfixResults(t)
	dir := t.TempDir()

	// --- Markdown reusables table + per-file reusables line ---
	mdOut := filepath.Join(dir, "out.md")
	if err := GenerateMarkdown(res, cfg, mdOut); err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	mdData, err := os.ReadFile(mdOut)
	if err != nil {
		t.Fatal(err)
	}
	md := string(mdData)
	if !strings.Contains(md, "## Reusable Components") {
		t.Error("Markdown missing reusable components table header")
	}
	if !strings.Contains(md, "top-fresh") || !strings.Contains(md, "top-unknown") {
		t.Error("Markdown missing top-level reusable rows")
	}
	if !strings.Contains(md, "| top-fresh | 2026-06-14 | 10 | Fresh |") || !strings.Contains(md, "| top-unknown | Unknown | — | Unknown |") {
		t.Error("reusable dates/ages are inconsistent")
	}

	// --- JSON reusables ---
	jsonOut := filepath.Join(dir, "out.json")
	if err := GenerateJSON(res, cfg, jsonOut); err != nil {
		t.Fatalf("GenerateJSON: %v", err)
	}
	jsonData, err := os.ReadFile(jsonOut)
	if err != nil {
		t.Fatal(err)
	}
	var report JSONReport
	if err := json.Unmarshal(jsonData, &report); err != nil {
		t.Fatalf("JSON output is not valid: %v", err)
	}
	levels := map[string]string{}
	for _, r := range report.Reusables {
		levels[r.Name] = r.Level
	}
	if levels["top-fresh"] == "" {
		t.Error("JSON missing top-fresh reusable")
	}
	if levels["top-unknown"] != "unknown" {
		t.Errorf("JSON top-unknown reusable level = %q, want \"unknown\"", levels["top-unknown"])
	}

	// --- HTML reusables (the data is built for both fresh and unknown) ---
	htmlOut := filepath.Join(dir, "out.html")
	if err := GenerateHTML(res, cfg, htmlOut); err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if _, err := os.ReadFile(htmlOut); err != nil {
		t.Fatal(err)
	}
}
