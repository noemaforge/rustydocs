package report

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/analyzer"
	"github.com/noemaforge/rustydocs/internal/git"
)

func TestCompareEvidenceAndCoverage(t *testing.T) {
	at := time.Date(2020, 5, 1, 0, 0, 0, 0, time.UTC)
	old := at.AddDate(0, 0, -100)
	recent := at.AddDate(0, 0, -1)
	age, fresh := 100, 1
	section := JSONSection{ID: "a", HeadingPath: []string{"A"}, StartLine: 1, EndLine: 4, ContentFingerprint: "one", DependencyFingerprint: "dep", AgeDays: &age, IsStale: true, EffectiveLastChange: JSONChange{Date: &old}}
	id, otherID, revision, shallow := "repo", "other-repo", "revision", false
	snapshot := func() *JSONReport {
		return &JSONReport{Version: "2.0", GeneratedAt: at.Format(time.RFC3339Nano), Config: JSONConfig{ThresholdDays: 90}, Repositories: []analyzer.Repository{{ID: id, Revision: &revision, Shallow: &shallow}}, Files: []JSONFile{{Path: "doc.md", RepositoryID: &id, HistoryStatus: "available", AnalysisStatus: "analyzed", Sections: []JSONSection{section}}}}
	}
	refresh := func(s *JSONSection) {
		s.EffectiveLastChange.Date = &recent
		s.AgeDays = &fresh
		s.IsStale = false
	}
	direct := func(s *JSONReport) {
		x := &s.Files[0].Sections[0]
		refresh(x)
		x.ContentFingerprint = "two"
	}
	snippet := func(s *JSONReport) {
		s.Repositories = append(s.Repositories, analyzer.Repository{ID: otherID, Revision: &revision, Shallow: &shallow})
		s.Reusables = []JSONReusable{{ID: "snippet", RepositoryID: &otherID, HistoryStatus: "available", ResolutionStatus: "resolved", ContentFingerprint: "snippet hash", LastChange: JSONChange{Date: &recent}}}
		s.Files[0].Sections[0].Dependencies = []JSONDependency{
			{Status: "resolved", ReusableIDs: []string{"snippet"}},
			{Reference: "CodeComponent", Status: "skipped"},
		}
		refresh(&s.Files[0].Sections[0])
		s.Files[0].Sections[0].DependencyFingerprint = "new"
	}
	tests := []struct {
		name                  string
		mutate                func(*JSONReport)
		change, status, cause string
		reason                string
		resolved              bool
	}{
		{name: "direct", mutate: direct, change: "direct", status: "matched", cause: "date_changed", resolved: true},
		{name: "shift", mutate: func(s *JSONReport) { s.Files[0].Sections[0].StartLine = 4 }, change: "unchanged", status: "matched", cause: "unchanged"},
		{name: "dependency", mutate: snippet, change: "dependency_only", status: "matched", cause: "date_changed", resolved: true},
		{name: "captured incomplete dependency evidence", mutate: func(s *JSONReport) {
			snippet(s)
			s.Files[0].Sections[0].JSONFreshnessAttribution = &JSONFreshnessAttribution{DependencyEvidenceIncomplete: true}
		}, change: "dependency_only", status: "matched", cause: "date_changed", reason: "incomplete"},
		{name: "shallow supporting repository", mutate: func(s *JSONReport) {
			snippet(s)
			value := true
			s.Repositories[1].Shallow = &value
		}, change: "dependency_only", status: "matched", cause: "date_changed", reason: "incomplete"},
		{name: "supporting revision unavailable", mutate: func(s *JSONReport) {
			snippet(s)
			s.Repositories[1].Revision = nil
		}, change: "dependency_only", status: "matched", cause: "date_changed", reason: "incomplete"},
		{name: "unresolved dependency", mutate: func(s *JSONReport) {
			direct(s)
			s.Files[0].Sections[0].Dependencies = []JSONDependency{{Reference: "missing", Status: "unresolved"}}
		}, change: "direct", status: "matched", cause: "date_changed", reason: "incomplete"},
		{name: "same path in another repository", mutate: func(s *JSONReport) {
			direct(s)
			s.Files[0].HistoryStatus = "partial"
			s.Files = append([]JSONFile{{Path: "doc.md", RepositoryID: &otherID, HistoryStatus: "available", AnalysisStatus: "analyzed"}}, s.Files...)
			s.Repositories = append(s.Repositories, analyzer.Repository{ID: otherID, Revision: &revision, Shallow: &shallow})
		}, change: "direct", status: "matched", cause: "date_changed", reason: "incomplete"},
		{name: "threshold", mutate: func(s *JSONReport) {
			s.Config.ThresholdDays = 200
			s.Config.StalenessLevels.Warning = 180
			s.Files[0].Sections[0].IsStale = false
		}, change: "unchanged", status: "matched", cause: "threshold_changed"},
		{name: "irrelevant threshold change", mutate: func(s *JSONReport) {
			direct(s)
			s.Config.ThresholdDays = 91
		}, change: "direct", status: "matched", cause: "date_changed", reason: "threshold differs"},
		{name: "both threshold and edit can refresh", mutate: func(s *JSONReport) {
			direct(s)
			s.Config.ThresholdDays = 110
		}, change: "direct", status: "matched", cause: "multiple_changes"},
		{name: "partial deletion", mutate: func(s *JSONReport) {
			s.Files = nil
			s.Review = &git.Review{}
		}, status: "unmatched", reason: "review scope"},
		{name: "deletion", mutate: func(s *JSONReport) { s.Files = nil }, status: "removed"},
		{name: "failed file", mutate: func(s *JSONReport) {
			s.Files[0].Sections = nil
			s.Files[0].AnalysisStatus = "failed"
			s.Coverage.FailedFiles = 1
		}, status: "unmatched", reason: "analysis is unavailable"},
		{name: "new exclusion", mutate: func(s *JSONReport) {
			s.Files = nil
			s.Config.ExcludePatterns = []string{"doc.md"}
		}, status: "unmatched", reason: "configuration may hide"},
		{name: "newly ignored file", mutate: func(s *JSONReport) {
			s.Files = nil
			s.Coverage.GitIgnoredFiles = 1
		}, status: "unmatched", reason: "Git ignore rules"},
		{name: "missing evidence", mutate: func(s *JSONReport) {
			s.Files[0].Sections[0].ContentFingerprint = ""
		}, change: "unknown", status: "matched", cause: "unchanged", reason: "missing fingerprint"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, a := snapshot(), snapshot()
			tt.mutate(a)
			c, err := Compare(b, a)
			if err != nil {
				t.Fatal(err)
			}
			if len(c.Sections) != 1 {
				t.Fatalf("got %+v", c.Sections)
			}
			got := c.Sections[0]
			if got.Status != tt.status || got.Change != tt.change || got.Resolved != tt.resolved || got.FreshnessCause != tt.cause ||
				(tt.reason != "" && !strings.Contains(got.Reason, tt.reason)) || (tt.reason == "" && got.Reason != "") {
				t.Fatalf("got %+v", got)
			}
			if got.Status == "unmatched" && len(c.Warnings) == 0 {
				t.Fatal("missing coverage warning")
			}
		})
	}

	t.Run("elapsed time", func(t *testing.T) {
		before, after := snapshot(), snapshot()
		before.GeneratedAt = at.AddDate(0, 0, -10).Format(time.RFC3339Nano)
		before.Files[0].Sections[0].IsStale = false // Equality with the threshold is fresh.
		c, err := Compare(before, after)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.Sections[0]; got.FreshnessCause != "elapsed_time" || got.Resolved {
			t.Fatalf("got %+v", got)
		}
	})
}

func TestCompareAmbiguousIdentityPreservesEvidence(t *testing.T) {
	section := JSONSection{ID: "one", HeadingPath: []string{"A"}}
	snapshot := func(sections ...JSONSection) *JSONReport {
		return &JSONReport{Version: "2.0", Files: []JSONFile{{Path: "doc.md", Sections: sections}}}
	}
	for _, tt := range []struct {
		name      string
		duplicate JSONSection
	}{
		{"heading ordinal", JSONSection{ID: "two", HeadingPath: []string{"A"}}},
		{"duplicate ID", JSONSection{ID: "one", HeadingPath: []string{"B"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			single, duplicate := snapshot(section), snapshot(section, tt.duplicate)
			for _, pair := range [][2]*JSONReport{{single, duplicate}, {duplicate, single}} {
				c, err := Compare(pair[0], pair[1])
				if err != nil {
					t.Fatal(err)
				}
				beforeCount, afterCount := 0, 0
				for _, row := range c.Sections {
					if row.Status != "unmatched" || row.Resolved || (row.Before == nil) == (row.After == nil) {
						t.Fatalf("got %+v", row)
					}
					if row.Before != nil {
						beforeCount++
					} else {
						afterCount++
					}
				}
				if beforeCount != len(pair[0].Files[0].Sections) || afterCount != len(pair[1].Files[0].Sections) || len(c.Warnings) == 0 {
					t.Fatalf("missing evidence or warning: %+v", c)
				}
			}
		})
	}
}

func TestCompareRenamedHeading(t *testing.T) {
	snapshot := func(id, title string) *JSONReport {
		file := JSONFile{Path: "doc.md", AnalysisStatus: "analyzed", Sections: []JSONSection{
			{ID: id, Title: title, HeadingPath: []string{title}},
		}}
		return &JSONReport{Version: "2.0", Files: []JSONFile{file}}
	}
	c, err := Compare(snapshot("before", "Before"), snapshot("after", "After"))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Sections) != 2 || c.Sections[0].Status != "added" || c.Sections[1].Status != "removed" ||
		c.Sections[0].Resolved || c.Sections[1].Resolved || len(c.Warnings) != 0 {
		t.Fatalf("unexpected heading rename: %+v", c)
	}
}

func TestComparePreservesLegacySectionFieldOmission(t *testing.T) {
	const legacy = `{"version":"2.0","files":[{"path":"guide.md","sections":[{"id":"guide","dependencies":[{"status":"unresolved"}]}]}]}`
	modern := strings.Replace(legacy, `"dependencies"`, `"own_age_days":null,"own_is_stale":null,"made_fresh_by_reusables":false,"dependency_evidence_incomplete":true,"dependencies"`, 1)
	var before, after JSONReport
	if err := json.Unmarshal([]byte(legacy), &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(modern), &after); err != nil {
		t.Fatal(err)
	}
	result, err := Compare(&before, &after)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	type evidence struct {
		Section map[string]json.RawMessage
	}
	var comparison struct {
		Sections []struct{ Before, After evidence }
	}
	if err := json.Unmarshal(raw, &comparison); err != nil {
		t.Fatal(err)
	}
	if len(comparison.Sections) != 1 {
		t.Fatalf("expected one comparison section, got %s", raw)
	}
	row := comparison.Sections[0]
	for key, value := range map[string]string{
		"own_age_days": "null", "own_is_stale": "null",
		"made_fresh_by_reusables": "false", "dependency_evidence_incomplete": "true",
	} {
		if _, present := row.Before.Section[key]; present || string(row.After.Section[key]) != value {
			t.Errorf("comparison changed captured %s: %s", key, raw)
		}
	}
}

// TestCompareSnapshotWithoutExcludePaths: a snapshot written before #103 has
// no config.exclude_paths, which decodes as nil, while a new one writes [].
// Both mean "no exact-path exclusions", so the comparison must not warn that
// the configuration differs, and a removed section must stay removed rather
// than becoming unmatched for a configuration that may hide it.
func TestCompareSnapshotWithoutExcludePaths(t *testing.T) {
	const legacy = `{"version":"2.0","generated_at":"2026-01-01T00:00:00Z",` +
		`"config":{"threshold_days":90,"content_dir":{"repository_id":null,"path":"docs"},"profile":"markdown",` +
		`"content_extensions":[".md"],"exclude_patterns":[],"exclude_dirs":[],"no_default_excludes":false,` +
		`"reusables":{"dir":null,"patterns":[],"extensions":[],"resolver":"none","import_map":false}},` +
		`"files":[{"path":"docs/gone.md","content_path":"gone.md","analysis_status":"analyzed","history_status":"available",` +
		`"sections":[{"id":"gone","heading_path":["Gone"]}]}]}`
	modern := strings.Replace(legacy, `"exclude_dirs":[]`, `"exclude_dirs":[],"exclude_paths":[]`, 1)
	modern = strings.Replace(modern, `"files":[{"path":"docs/gone.md","content_path":"gone.md","analysis_status":"analyzed","history_status":"available",`+
		`"sections":[{"id":"gone","heading_path":["Gone"]}]}]`, `"files":[]`, 1)
	if !strings.Contains(modern, `"exclude_paths":[]`) || strings.Contains(modern, "gone") {
		t.Fatalf("fixture edit failed: %s", modern)
	}
	var before, after JSONReport
	if err := json.Unmarshal([]byte(legacy), &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(modern), &after); err != nil {
		t.Fatal(err)
	}
	if before.Config.ExcludePaths != nil || after.Config.ExcludePaths == nil {
		t.Fatalf("fixtures should decode nil and empty: %#v / %#v", before.Config.ExcludePaths, after.Config.ExcludePaths)
	}
	for _, pair := range [][2]*JSONReport{{&before, &after}, {&after, &before}} {
		c, err := Compare(pair[0], pair[1])
		if err != nil {
			t.Fatal(err)
		}
		if len(c.Warnings) != 0 {
			t.Errorf("warnings = %q, want none", c.Warnings)
		}
		want := "removed"
		if pair[0] == &after {
			want = "added"
		}
		if len(c.Sections) != 1 || c.Sections[0].Status != want || c.Sections[0].Reason != "" {
			t.Errorf("sections = %+v, want one %s section with no reason", c.Sections, want)
		}
	}

	// A genuinely different list still marks the configurations incompatible.
	after.Config.ExcludePaths = []string{"gone.md"}
	c, err := Compare(&before, &after)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Warnings) == 0 || c.Sections[0].Status != "unmatched" {
		t.Errorf("a new exclusion should make the absence uncertain: %+v", c)
	}
}
