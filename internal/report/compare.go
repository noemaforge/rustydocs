package report

import (
	"fmt"
	"path"
	"reflect"
	"sort"
	"strings"
	"time"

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

	// sectionEvidenceComplete marks a reasonEvidenceIncomplete row whose
	// sections' own evidence is complete: the only gaps are references that
	// resolved to no file under a resolver that does not report them
	// (config.Resolver.ReportsUnresolvedIncludes), and a page history made
	// partial only by another section's supporting files. Fresh scans only.
	sectionEvidenceComplete bool
}

// Comparison row reasons and warnings that the agent context interprets.
const (
	reasonOutsideReviewScope = "absence is outside the known review scope"
	reasonEvidenceIncomplete = "incomplete Git history or dependency evidence"
	reasonAmbiguousIdentity  = "ambiguous section identity"
	warningAmbiguous         = "ambiguous section identities were left unmatched"
	warningUncertainAbsence  = "some sections appear only on one side and lack evidence of addition or removal"
)

type sectionEntry struct {
	file      *JSONFile
	section   *JSONSection
	ambiguous bool
}

func (e sectionEntry) evidence() *ComparisonEvidence {
	return &ComparisonEvidence{Path: e.file.Path, Section: *e.section}
}

type fileKey struct {
	repository, path string
}

func keyForFile(f *JSONFile) fileKey {
	return fileKey{repository: optionalID(f.RepositoryID), path: f.Path}
}

func optionalID(id *string) string {
	if id == nil {
		return ""
	}
	return *id
}

type snapshotIndex struct {
	report       *JSONReport
	sections     map[string][]sectionEntry
	files        map[fileKey]*JSONFile
	repositories map[string]*analyzer.Repository
	reusables    map[string]*JSONReusable
	prunedDirs   map[string]bool
	generatedAt  time.Time
}

func indexSnapshot(s *JSONReport) snapshotIndex {
	index := snapshotIndex{
		report:       s,
		sections:     make(map[string][]sectionEntry),
		files:        make(map[fileKey]*JSONFile, len(s.Files)),
		repositories: make(map[string]*analyzer.Repository, len(s.Repositories)),
		reusables:    make(map[string]*JSONReusable, len(s.Reusables)),
		prunedDirs:   make(map[string]bool, len(s.Coverage.PrunedDirectoryNames)),
	}
	for _, name := range s.Coverage.PrunedDirectoryNames {
		index.prunedDirs[name] = true
	}
	index.generatedAt, _ = time.Parse(time.RFC3339Nano, s.GeneratedAt)
	for i := range s.Files {
		f := &s.Files[i]
		key := keyForFile(f)
		if _, duplicate := index.files[key]; duplicate {
			index.files[key] = nil
		} else {
			index.files[key] = f
		}

		// IDs encode occurrence ordinals. Two occurrences sharing a heading
		// path can swap or shift ordinals after a deletion or insertion.
		counts := make(map[string]int, len(f.Sections))
		for _, sec := range f.Sections {
			counts[strings.Join(sec.HeadingPath, "\x00")]++
		}
		for j := range f.Sections {
			sec := &f.Sections[j]
			ambiguous := sec.ID == "" || counts[strings.Join(sec.HeadingPath, "\x00")] > 1
			index.sections[sec.ID] = append(index.sections[sec.ID], sectionEntry{file: f, section: sec, ambiguous: ambiguous})
		}
	}
	for i := range s.Repositories {
		r := &s.Repositories[i]
		if _, duplicate := index.repositories[r.ID]; duplicate {
			index.repositories[r.ID] = nil
		} else {
			index.repositories[r.ID] = r
		}
	}
	for i := range s.Reusables {
		r := &s.Reusables[i]
		if _, duplicate := index.reusables[r.ID]; duplicate {
			index.reusables[r.ID] = nil
		} else {
			index.reusables[r.ID] = r
		}
	}
	return index
}

func completeHistory(r *analyzer.Repository) bool {
	return r != nil && r.ID != "" && r.Revision != nil && *r.Revision != "" && r.Shallow != nil && !*r.Shallow
}

func (s snapshotIndex) evidenceComplete(e sectionEntry) bool {
	return s.evidenceCompleteExcept(e, false)
}

// evidenceCompleteExcept is evidenceComplete, optionally judging only the
// section's own evidence: it then disregards references that resolved to no
// file when the snapshot's resolver does not report them as broken includes,
// and a page history that is partial only because supporting files of other
// sections are unavailable.
func (s snapshotIndex) evidenceCompleteExcept(e sectionEntry, sectionOnly bool) bool {
	ignoreUnresolved := sectionOnly && !s.report.Config.Reusables.Resolver.ReportsUnresolvedIncludes()
	if e.section.JSONFreshnessAttribution != nil && e.section.DependencyEvidenceIncomplete &&
		!(ignoreUnresolved && e.section.unresolvedReferencesOnly) {
		return false
	}
	historyAvailable := e.file.HistoryStatus == "available" ||
		(sectionOnly && e.file.historyPartialBySupportOnly && !e.section.supportHistoryPartial)
	if e.file.AnalysisStatus != "analyzed" || !historyAvailable ||
		!completeHistory(s.repositories[optionalID(e.file.RepositoryID)]) {
		return false
	}
	for _, d := range e.section.Dependencies {
		// Deliberately skipped captures (such as code components) supply no
		// freshness evidence and the resolver does not expect them to.
		if d.Status == "skipped" && len(d.ReusableIDs) == 0 {
			continue
		}
		if ignoreUnresolved && d.Status == "unresolved" && len(d.ReusableIDs) == 0 {
			continue
		}
		if d.Status != "resolved" || len(d.ReusableIDs) == 0 {
			return false
		}
		for _, id := range d.ReusableIDs {
			r := s.reusables[id]
			if r == nil || r.HistoryStatus != "available" || r.ResolutionStatus != "resolved" ||
				r.LastChange.Date == nil || r.ContentFingerprint == "" ||
				!completeHistory(s.repositories[optionalID(r.RepositoryID)]) {
				return false
			}
		}
	}
	return true
}

func (s snapshotIndex) reviewRepository(revision string) string {
	for id, repo := range s.repositories {
		if id != "" && completeHistory(repo) && repo.Path == "." && *repo.Revision == revision {
			return id
		}
	}
	return ""
}

func reviewAbsences(before, after snapshotIndex) (removed, added map[fileKey]bool) {
	removed, added = map[fileKey]bool{}, map[fileKey]bool{}
	review := after.report.Review
	if review == nil {
		return removed, added
	}
	baseID, headID := before.reviewRepository(review.MergeBase), after.reviewRepository(review.Head)
	if baseID == "" || baseID != headID {
		return removed, added
	}
	for _, f := range review.Files {
		key := fileKey{repository: baseID, path: f.Path}
		switch f.Status {
		case "added":
			added[key] = true
		case "deleted":
			removed[key] = true
		case "renamed":
			old := fileKey{repository: baseID, path: f.OldPath}
			// A rename with both sides scanned establishes the old and new
			// paths. If a side was excluded the comparison is incomplete.
			if a, b := after.files[key], before.files[old]; a != nil && b != nil && a.AnalysisStatus == "analyzed" && b.AnalysisStatus == "analyzed" {
				removed[old], added[key] = true, true
			}
		}
	}
	return removed, added
}

func absenceReason(other snapshotIndex, present sectionEntry, compatible, knownReview bool) string {
	if !compatible {
		return "scan configuration may hide the section"
	}
	key := keyForFile(present.file)
	if file, found := other.files[key]; found {
		if file == nil || file.AnalysisStatus != "analyzed" {
			return "file analysis is unavailable or ambiguous"
		}
		return ""
	}
	if knownReview {
		return ""
	}
	if other.report.Review != nil {
		return reasonOutsideReviewScope
	}
	if other.report.Coverage.FailedFiles > 0 {
		return "failed analysis may hide the section"
	}
	if other.report.Coverage.GitIgnoredFiles > 0 {
		return "Git ignore rules may hide the file; the snapshot records only a count"
	}
	// Coverage lists directory names, so a matching ancestor makes the
	// missing path ambiguous even when its repository is still scanned.
	for ancestor := range strings.SplitSeq(path.Dir(present.file.ContentPath), "/") {
		if other.prunedDirs[ancestor] {
			return "a pruned ancestor directory may hide the file"
		}
	}
	if key.repository != "" && other.repositories[key.repository] == nil {
		return "repository is missing from the other snapshot"
	}
	return ""
}

func fingerprintChange(before, after *JSONSection) string {
	if before.ContentFingerprint == "" || after.ContentFingerprint == "" || before.DependencyFingerprint == "" || after.DependencyFingerprint == "" {
		return "unknown"
	}
	direct := before.ContentFingerprint != after.ContentFingerprint
	dependency := before.DependencyFingerprint != after.DependencyFingerprint
	switch {
	case direct && dependency:
		return "both"
	case direct:
		return "direct"
	case dependency:
		return "dependency_only"
	default:
		return "unchanged"
	}
}

func freshnessCause(before, after snapshotIndex, bs, as *JSONSection) string {
	if bs.AgeDays == nil || as.AgeDays == nil || bs.EffectiveLastChange.Date == nil || as.EffectiveLastChange.Date == nil {
		return "unknown"
	}
	bd, ad := *bs.EffectiveLastChange.Date, *as.EffectiveLastChange.Date
	if bs.IsStale == as.IsStale {
		if bd.Equal(ad) {
			return "unchanged"
		}
		return "date_changed"
	}
	if before.generatedAt.IsZero() || after.generatedAt.IsZero() {
		return "unknown"
	}

	// Evaluate the actual endpoints and each counterfactual with one input
	// switched. The strict cutoff matches the scan's staleness arithmetic.
	const (
		dateBit = 1 << iota
		clockBit
		thresholdBit
	)
	dates := [2]time.Time{bd, ad}
	clocks := [2]time.Time{before.generatedAt, after.generatedAt}
	thresholds := [2]int{before.report.Config.ThresholdDays, after.report.Config.ThresholdDays}
	var stale [8]bool
	for i := range stale {
		days := thresholds[(i&thresholdBit)>>2]
		stale[i] = dates[i&dateBit].Before(clocks[(i&clockBit)>>1].Add(-time.Duration(days) * 24 * time.Hour))
	}
	if stale[0] != bs.IsStale || stale[7] != as.IsStale {
		return "unknown"
	}
	// A factor contributes if switching it can change the classification
	// along any path between the endpoints.
	var contributing int
	for _, bit := range []int{dateBit, clockBit, thresholdBit} {
		for i := range stale {
			if stale[i] != stale[i^bit] {
				contributing |= bit
				break
			}
		}
	}
	switch contributing {
	case dateBit:
		return "date_changed"
	case clockBit:
		return "elapsed_time"
	case thresholdBit:
		return "threshold_changed"
	default:
		return "multiple_changes"
	}
}

func compareMatched(id string, before, after snapshotIndex, x, y sectionEntry, compatible bool) ComparisonSection {
	item := ComparisonSection{ID: id, Status: "matched", Before: x.evidence(), After: y.evidence()}
	bs, as := x.section, y.section
	item.Change = fingerprintChange(bs, as)
	item.FreshnessCause = freshnessCause(before, after, bs, as)

	switch {
	case item.Change == "unknown":
		item.Reason = "missing fingerprint evidence"
	case !before.evidenceComplete(x) || !after.evidenceComplete(y):
		item.Reason = reasonEvidenceIncomplete
		item.sectionEvidenceComplete = before.evidenceCompleteExcept(x, true) && after.evidenceCompleteExcept(y, true)
	case compatible && bs.IsStale && !as.IsStale &&
		item.Change != "unchanged" && item.FreshnessCause == "date_changed" &&
		as.EffectiveLastChange.Date.After(*bs.EffectiveLastChange.Date):
		if before.report.Config.ThresholdDays == after.report.Config.ThresholdDays {
			item.Resolved = true
		} else {
			item.Reason = "reporting threshold differs between snapshots"
		}
	}
	return item
}

func appendUnmatched(rows []ComparisonSection, id, reason string, before, after []sectionEntry) []ComparisonSection {
	for _, entry := range before {
		rows = append(rows, ComparisonSection{ID: id, Status: "unmatched", Reason: reason, Before: entry.evidence()})
	}
	for _, entry := range after {
		rows = append(rows, ComparisonSection{ID: id, Status: "unmatched", Reason: reason, After: entry.evidence()})
	}
	return rows
}

func comparisonConfig(s *JSONReport) JSONConfig {
	c := s.Config
	// These settings affect classification, its implementation, or how an
	// already-resolved profile was picked. They do not change section coverage.
	c.ThresholdDays = 0
	c.StalenessLevels = config.StalenessLevels{}
	c.GitLastModified = false
	c.ProfileAuto = false
	// A list a snapshot omits decodes as nil, and an empty one as []: both
	// mean "none". A snapshot written before a list existed (exclude_paths,
	// #103) must not read as a different configuration, so every list is
	// compared with nil and empty folded together.
	for _, list := range []*[]string{&c.ContentExtensions, &c.ExcludePatterns, &c.ExcludeDirs, &c.ExcludePaths,
		&c.Reusables.Patterns, &c.Reusables.Extensions} {
		if len(*list) == 0 {
			*list = nil
		}
	}
	return c
}

// Compare conservatively matches identity and never treats missing evidence as resolution.
func Compare(before, after *JSONReport) (*Comparison, error) {
	if before == nil || after == nil || before.Version != "2.0" || after.Version != "2.0" {
		return nil, fmt.Errorf("comparison requires two JSON 2.0 snapshots")
	}
	c := &Comparison{Version: "1.0", BeforeGeneratedAt: before.GeneratedAt, AfterGeneratedAt: after.GeneratedAt, Warnings: []string{}, Sections: []ComparisonSection{}}
	compatible := reflect.DeepEqual(comparisonConfig(before), comparisonConfig(after))
	if !compatible {
		c.Warnings = append(c.Warnings, "scan configuration differs; comparison may be incomplete")
	}
	if before.Coverage.FailedFiles > 0 || after.Coverage.FailedFiles > 0 {
		c.Warnings = append(c.Warnings, "some files failed analysis")
	}
	b, a := indexSnapshot(before), indexSnapshot(after)
	knownRemoved, knownAdded := reviewAbsences(b, a)

	keys := make([]string, 0, len(b.sections)+len(a.sections))
	for id := range b.sections {
		keys = append(keys, id)
	}
	for id := range a.sections {
		if _, found := b.sections[id]; !found {
			keys = append(keys, id)
		}
	}
	sort.Strings(keys)
	var ambiguous, uncertainAbsence bool
	for _, id := range keys {
		x, y := b.sections[id], a.sections[id]
		switch {
		case len(x) > 1 || len(y) > 1 || (len(x) == 1 && x[0].ambiguous) || (len(y) == 1 && y[0].ambiguous):
			c.Sections = appendUnmatched(c.Sections, id, reasonAmbiguousIdentity, x, y)
			ambiguous = true
		case len(x) == 1 && len(y) == 1:
			if keyForFile(x[0].file) == keyForFile(y[0].file) {
				c.Sections = append(c.Sections, compareMatched(id, b, a, x[0], y[0], compatible))
			} else {
				c.Sections = appendUnmatched(c.Sections, id, "section identity refers to different files", x, y)
				ambiguous = true
			}
		default:
			item := ComparisonSection{ID: id}
			if len(x) == 1 {
				item.Status = "removed"
				item.Before = x[0].evidence()
				item.Reason = absenceReason(a, x[0], compatible, knownRemoved[keyForFile(x[0].file)])
			} else {
				item.Status = "added"
				item.After = y[0].evidence()
				item.Reason = absenceReason(b, y[0], compatible, knownAdded[keyForFile(y[0].file)])
			}
			if item.Reason != "" {
				item.Status = "unmatched"
				uncertainAbsence = true
			}
			c.Sections = append(c.Sections, item)
		}
	}
	if ambiguous {
		c.Warnings = append(c.Warnings, warningAmbiguous)
	}
	if uncertainAbsence {
		c.Warnings = append(c.Warnings, warningUncertainAbsence)
	}
	return c, nil
}
