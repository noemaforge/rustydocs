package report

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/noemaforge/rustydocs/internal/analyzer"
	"github.com/noemaforge/rustydocs/internal/config"
)

// NewSnapshot captures the same complete evidence as the scan JSON export.
func NewSnapshot(results *analyzer.Results, cfg *config.Config) JSONReport {
	return buildJSON(results, cfg)
}

// Comparison is a separate artifact; scan snapshots retain their own schema.
type Comparison struct {
	Version           string              `json:"version"`
	BeforeGeneratedAt string              `json:"before_generated_at"`
	AfterGeneratedAt  string              `json:"after_generated_at"`
	Warnings          []string            `json:"warnings"`
	Sections          []ComparisonSection `json:"sections"`
}

type ComparisonEvidence struct {
	Path    string      `json:"path"`
	Section JSONSection `json:"section"`
}

type ComparisonSection struct {
	ID             string              `json:"id"`
	Status         string              `json:"status"`
	Reason         string              `json:"reason,omitempty"`
	Change         string              `json:"change,omitempty"`
	FreshnessCause string              `json:"freshness_cause,omitempty"`
	Resolved       bool                `json:"resolved"`
	Before         *ComparisonEvidence `json:"before,omitempty"`
	After          *ComparisonEvidence `json:"after,omitempty"`
}

type sectionEntry struct {
	evidence  *ComparisonEvidence
	ambiguous bool
}

func sectionIndex(s *JSONReport) map[string]sectionEntry {
	result := map[string]sectionEntry{}
	idCounts := map[string]int{}
	for _, f := range s.Files {
		for _, sec := range f.Sections {
			idCounts[sec.ID]++
		}
	}
	ordinals := map[string]int{}
	for _, f := range s.Files {
		counts := map[string]int{}
		for _, sec := range f.Sections {
			counts[strings.Join(sec.HeadingPath, "\x00")]++
		}
		for _, sec := range f.Sections {
			e := sectionEntry{evidence: &ComparisonEvidence{Path: f.Path, Section: sec}, ambiguous: counts[strings.Join(sec.HeadingPath, "\x00")] > 1 || sec.ID == ""}
			if idCounts[sec.ID] > 1 {
				e.ambiguous = true
			}
			ordinals[sec.ID]++
			key := sec.ID
			if idCounts[sec.ID] > 1 || sec.ID == "" {
				key = fmt.Sprintf("%s\x00duplicate:%d", sec.ID, ordinals[sec.ID])
			}
			result[key] = e
		}
	}
	return result
}

func revisionMatches(s *JSONReport, revision string) bool {
	for _, r := range s.Repositories {
		if r.Path == "." && r.Revision != nil && *r.Revision == revision && r.Shallow != nil && !*r.Shallow {
			return true
		}
	}
	return false
}

func evidenceComplete(s *JSONReport, e *ComparisonEvidence) bool {
	for _, f := range s.Files {
		if f.Path == e.Path {
			if f.HistoryStatus != "available" || f.AnalysisStatus != "analyzed" {
				return false
			}
			for _, d := range e.Section.Dependencies {
				if d.Status != "resolved" {
					return false
				}
				for _, id := range d.ReusableIDs {
					found := false
					for _, r := range s.Reusables {
						if r.ID == id && r.HistoryStatus == "available" && r.ResolutionStatus == "resolved" {
							found = true
						}
					}
					if !found {
						return false
					}
				}
			}
			for _, r := range s.Repositories {
				if f.RepositoryID != nil && r.ID == *f.RepositoryID {
					return r.Shallow != nil && !*r.Shallow
				}
			}
			return false
		}
	}
	return false
}

// reviewAbsenceKnown uses selected files or an explicit Git addition/deletion as evidence.
func reviewAbsenceKnown(before, after *JSONReport, path string, added bool) bool {
	if after.Review == nil || !revisionMatches(before, after.Review.MergeBase) || !revisionMatches(after, after.Review.Head) {
		return false
	}
	for _, f := range after.Review.Files {
		if added && f.Path == path && f.Status == "added" {
			return true
		}
		if !added && f.Path == path && f.Status == "deleted" {
			return true
		}
		if f.Path == path && f.Status == "modified" {
			foundBefore, foundAfter := false, false
			for _, v := range before.Files {
				if v.Path == path {
					foundBefore = true
				}
			}
			for _, v := range after.Files {
				if v.Path == path {
					foundAfter = true
				}
			}
			return foundBefore && foundAfter
		}
	}
	return false
}

// Compare conservatively matches identity and never treats missing evidence as resolution.
func Compare(before, after *JSONReport) (*Comparison, error) {
	if before == nil || after == nil || before.Version != "2.0" || after.Version != "2.0" {
		return nil, fmt.Errorf("comparison requires two JSON 2.0 snapshots")
	}
	c := &Comparison{Version: "1.0", BeforeGeneratedAt: before.GeneratedAt, AfterGeneratedAt: after.GeneratedAt, Warnings: []string{}, Sections: []ComparisonSection{}}
	bc, ac := before.Config, after.Config
	bc.ThresholdDays = 0
	ac.ThresholdDays = 0
	compatible := reflect.DeepEqual(bc, ac)
	if !compatible {
		c.Warnings = append(c.Warnings, "scan configuration differs; comparison may be incomplete")
	}
	partial := before.Review != nil || after.Review != nil || before.Coverage.FailedFiles > 0 || after.Coverage.FailedFiles > 0
	if partial {
		c.Warnings = append(c.Warnings, "partial or failed scan coverage prevents reliable absence comparisons")
	}
	b, a := sectionIndex(before), sectionIndex(after)
	keys := make([]string, 0, len(b)+len(a))
	seen := map[string]bool{}
	for k := range b {
		keys = append(keys, k)
		seen[k] = true
	}
	for k := range a {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, id := range keys {
		x, bok := b[id]
		y, aok := a[id]
		item := ComparisonSection{ID: id}
		if bok {
			item.ID = x.evidence.Section.ID
		} else if aok {
			item.ID = y.evidence.Section.ID
		}
		if bok {
			item.Before = x.evidence
		}
		if aok {
			item.After = y.evidence
		}
		switch {
		case x.ambiguous || y.ambiguous:
			item.Status = "unmatched"
			item.Reason = "ambiguous section identity"
		case !bok || !aok:
			path := ""
			if bok {
				path = x.evidence.Path
			} else {
				path = y.evidence.Path
			}
			knownReview := before.Coverage.FailedFiles == 0 && after.Coverage.FailedFiles == 0 && reviewAbsenceKnown(before, after, path, !bok)
			if !compatible || (partial && !knownReview) {
				item.Status = "unmatched"
				item.Reason = "coverage or configuration may hide the section"
			} else if !bok {
				item.Status = "added"
			} else {
				item.Status = "removed"
			}
		default:
			item.Status = "matched"
			bs, as := x.evidence.Section, y.evidence.Section
			if bs.ContentFingerprint == "" || as.ContentFingerprint == "" || bs.DependencyFingerprint == "" || as.DependencyFingerprint == "" {
				item.Change = "unknown"
				item.Reason = "missing fingerprint evidence"
			} else {
				direct := bs.ContentFingerprint != as.ContentFingerprint
				dep := bs.DependencyFingerprint != as.DependencyFingerprint
				switch {
				case direct && dep:
					item.Change = "both"
				case direct:
					item.Change = "direct"
				case dep:
					item.Change = "dependency_only"
				default:
					item.Change = "unchanged"
				}
			}
			if bs.AgeDays == nil || as.AgeDays == nil || bs.EffectiveLastChange.Date == nil || as.EffectiveLastChange.Date == nil {
				item.FreshnessCause = "unknown"
			} else if before.Config.ThresholdDays != after.Config.ThresholdDays {
				item.FreshnessCause = "threshold_changed"
			} else if !bs.EffectiveLastChange.Date.Equal(*as.EffectiveLastChange.Date) {
				item.FreshnessCause = "date_changed"
			} else if bs.IsStale != as.IsStale {
				item.FreshnessCause = "elapsed_time"
			} else {
				item.FreshnessCause = "unchanged"
			}
			item.Resolved = evidenceComplete(before, x.evidence) && evidenceComplete(after, y.evidence) && compatible && bs.AgeDays != nil && as.AgeDays != nil && bs.EffectiveLastChange.Date != nil && as.EffectiveLastChange.Date != nil && item.Change != "unknown" && item.Change != "unchanged" && before.Config.ThresholdDays == after.Config.ThresholdDays && as.EffectiveLastChange.Date.After(*bs.EffectiveLastChange.Date) && bs.IsStale && !as.IsStale
		}
		c.Sections = append(c.Sections, item)
	}
	return c, nil
}
