package report

import (
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/analyzer"
	"github.com/noemaforge/rustydocs/internal/git"
)

func TestCompareEvidenceAndCoverage(t *testing.T) {
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	recent := old.AddDate(1, 0, 0)
	age := 100
	fresh := 1
	section := JSONSection{ID: "a", HeadingPath: []string{"A"}, StartLine: 1, EndLine: 4, ContentFingerprint: "one", DependencyFingerprint: "dep", AgeDays: &age, IsStale: true, EffectiveLastChange: JSONChange{Date: &old}}
	snapshot := func(s JSONSection) *JSONReport {
		id := "repo"
		shallow := false
		return &JSONReport{Version: "2.0", Config: JSONConfig{ThresholdDays: 90}, Repositories: []analyzer.Repository{{ID: id, Shallow: &shallow}}, Files: []JSONFile{{Path: "doc.md", RepositoryID: &id, HistoryStatus: "available", AnalysisStatus: "analyzed", Sections: []JSONSection{s}}}}
	}
	tests := []struct {
		name           string
		mutate         func(*JSONReport)
		change, status string
		resolved       bool
	}{
		{"direct", func(s *JSONReport) {
			x := &s.Files[0].Sections[0]
			x.ContentFingerprint = "two"
			x.EffectiveLastChange.Date = &recent
			x.AgeDays = &fresh
			x.IsStale = false
		}, "direct", "matched", true},
		{"shift", func(s *JSONReport) { s.Files[0].Sections[0].StartLine = 4 }, "unchanged", "matched", false},
		{"dependency", func(s *JSONReport) { s.Files[0].Sections[0].DependencyFingerprint = "new" }, "dependency_only", "matched", false},
		{"threshold", func(s *JSONReport) { s.Config.ThresholdDays = 200; s.Files[0].Sections[0].IsStale = false }, "unchanged", "matched", false},
		{"partial deletion", func(s *JSONReport) { s.Files = nil; s.Review = &git.Review{} }, "", "unmatched", false},
		{"deletion", func(s *JSONReport) { s.Files = nil }, "", "removed", false},
		{"missing evidence", func(s *JSONReport) { s.Files[0].Sections[0].ContentFingerprint = "" }, "unknown", "matched", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, a := snapshot(section), snapshot(section)
			tt.mutate(a)
			c, err := Compare(b, a)
			if err != nil {
				t.Fatal(err)
			}
			got := c.Sections[0]
			if got.Status != tt.status || got.Change != tt.change || got.Resolved != tt.resolved {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestCompareDuplicateHeadingsRemainUnmatched(t *testing.T) {
	s := &JSONReport{Version: "2.0", Files: []JSONFile{{Path: "doc.md", Sections: []JSONSection{{ID: "one", HeadingPath: []string{"A"}}, {ID: "two", HeadingPath: []string{"A"}}}}}}
	c, err := Compare(s, s)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Sections) != 2 || c.Sections[0].Status != "unmatched" || c.Sections[1].Status != "unmatched" {
		t.Fatalf("got %+v", c.Sections)
	}
}
