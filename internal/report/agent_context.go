package report

import (
	"cmp"
	"encoding/json"
	"io"
	"slices"
	"time"

	"github.com/noemaforge/rustydocs/internal/analyzer"
	"github.com/noemaforge/rustydocs/internal/config"
	"github.com/noemaforge/rustydocs/internal/git"
)

// Agent context identifies a compact review document. Its version is
// independent of the JSON 2.0 scan contract and of the CLI release.
const (
	AgentContextSchema  = "rustydocs.agent-context"
	AgentContextVersion = "1.0"
)

// Agent context statuses. Age never changes the status: it is evidence for
// the reviewer, not a verdict.
const (
	AgentStatusReviewed       = "reviewed"
	AgentStatusNoChanges      = "no_documentation_changes"
	AgentStatusIncomplete     = "incomplete"
	AgentStatusFailed         = "failed"
	agentSnippetCollected     = "collected"
	agentSnippetUnavailable   = "unavailable"
	AgentSnippetNotConfigured = "not_configured"
	AgentSnippetDisabled      = "disabled"
	AgentSnippetNoChanges     = "no_changes"
)

// AgentContext is one compact, deterministic description of a review for
// a reviewer agent. Paths are repository-relative. It carries no document
// bodies, commit authors or checkout locations.
type AgentContext struct {
	Schema        string              `json:"schema"`
	Version       string              `json:"version"`
	Status        string              `json:"status"`
	Error         *AgentError         `json:"error"`
	Tool          *JSONTool           `json:"tool"`
	Revisions     *AgentRevisions     `json:"revisions"`
	Analysis      *AgentAnalysis      `json:"analysis"`
	Selection     *AgentSelection     `json:"selection"`
	Files         []AgentFile         `json:"files"`
	Comparison    *AgentComparison    `json:"comparison"`
	SnippetImpact *AgentSnippetImpact `json:"snippet_impact"`
	Coverage      *AgentCoverage      `json:"coverage"`
	Diagnostics   []AgentDiagnostic   `json:"diagnostics"`
}

// AgentError explains a failed review with a stable code. The message is
// fixed per code so it never carries runner paths; stderr has the details.
type AgentError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// AgentRevisions are resolved commit IDs. Selection diffs merge_base to head.
type AgentRevisions struct {
	Base      string `json:"base"`
	Head      string `json:"head"`
	MergeBase string `json:"merge_base"`
}

// AgentAnalysis records the run-specific instant all ages are measured from.
type AgentAnalysis struct {
	GeneratedAt   string `json:"generated_at"`
	ThresholdDays int    `json:"threshold_days"`
}

// AgentSelection summarizes which changed paths were reviewed as pages.
// Excluded counts each unselected path once, under the first rule that
// rejected it, so changed_files = selected_files + sum(excluded[].count).
type AgentSelection struct {
	ContentDir        string           `json:"content_dir"`
	Profile           string           `json:"profile"`
	ContentExtensions []string         `json:"content_extensions"`
	ChangedFiles      int              `json:"changed_files"`
	SelectedFiles     int              `json:"selected_files"`
	Excluded          []AgentExclusion `json:"excluded"`
}

// AgentExclusion is an open-ended kind with a count.
type AgentExclusion struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

// AgentFile is one selected changed page. Deleted pages have no head
// sections; their merge-base sections appear in removed_sections.
type AgentFile struct {
	Path              string                `json:"path"`
	OldPath           string                `json:"old_path,omitempty"`
	Status            string                `json:"status"`
	FileID            *string               `json:"file_id"`
	AnalysisStatus    string                `json:"analysis_status"`
	HistoryStatus     string                `json:"history_status"`
	ChangedLines      []git.LineRange       `json:"changed_lines"`
	HunkLines         []git.LineRange       `json:"hunk_lines"`
	TouchedSections   []AgentSection        `json:"touched_sections"`
	UntouchedSections []AgentSection        `json:"untouched_sections"`
	RemovedSections   []AgentRemovedSection `json:"removed_sections"`
}

// AgentSection is a head section. Touch is present only on touched sections.
type AgentSection struct {
	ID           string                  `json:"id"`
	Title        string                  `json:"title"`
	HeadingPath  []string                `json:"heading_path"`
	StartLine    int                     `json:"start_line"`
	EndLine      int                     `json:"end_line"`
	Touch        *AgentTouch             `json:"touch,omitempty"`
	AgeEvidence  AgentAgeEvidence        `json:"age_evidence"`
	Dependencies []AgentDependency       `json:"dependencies,omitempty"`
	Comparison   *AgentSectionComparison `json:"comparison"`
}

// AgentTouch says how the change reached the section. ChangedLines is the
// part of the file's changed lines inside the section and can be empty when
// the only edit removed text.
type AgentTouch struct {
	By           []string        `json:"by"`
	ChangedLines []git.LineRange `json:"changed_lines"`
}

// AgentAgeEvidence separates the section's own prose from the effective
// date that supporting snippets can supply. Null means unknown, not fresh.
type AgentAgeEvidence struct {
	OwnLastChange                *time.Time    `json:"own_last_change"`
	OwnAgeDays                   *int          `json:"own_age_days"`
	OwnIsStale                   *bool         `json:"own_is_stale"`
	EffectiveLastChange          *time.Time    `json:"effective_last_change"`
	EffectiveAgeDays             *int          `json:"effective_age_days"`
	EffectiveIsStale             bool          `json:"effective_is_stale"`
	MadeFreshByReusables         bool          `json:"made_fresh_by_reusables"`
	DependencyEvidenceIncomplete bool          `json:"dependency_evidence_incomplete"`
	FreshnessSources             []AgentSource `json:"freshness_sources"`
}

// AgentSource is "own" or a "reusable" with its repository-relative path.
type AgentSource struct {
	Kind string `json:"kind"`
	Path string `json:"path,omitempty"`
}

// AgentDependency is one captured reference and the supporting paths it resolved to.
type AgentDependency struct {
	Reference string   `json:"reference"`
	Line      int      `json:"line"`
	Status    string   `json:"status"`
	Paths     []string `json:"paths"`
}

// AgentSectionComparison is the merge-base comparison row for a head section.
type AgentSectionComparison struct {
	Status         string `json:"status"`
	Change         string `json:"change,omitempty"`
	FreshnessCause string `json:"freshness_cause,omitempty"`
	Resolved       bool   `json:"resolved"`
	Reason         string `json:"reason,omitempty"`
}

// AgentRemovedSection is a merge-base section with no head counterpart.
// Line numbers refer to the merge-base revision.
type AgentRemovedSection struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	HeadingPath   []string `json:"heading_path"`
	BaseStartLine int      `json:"base_start_line"`
	BaseEndLine   int      `json:"base_end_line"`
	Status        string   `json:"status"`
	Reason        string   `json:"reason,omitempty"`
}

// AgentComparison summarizes the merge-base to head section comparison.
type AgentComparison struct {
	Status   string                `json:"status"`
	Counts   AgentComparisonCounts `json:"counts"`
	Warnings []string              `json:"warnings"`
}

// AgentComparisonCounts counts comparison rows by status and matched changes.
type AgentComparisonCounts struct {
	Matched        int `json:"matched"`
	Added          int `json:"added"`
	Removed        int `json:"removed"`
	Unmatched      int `json:"unmatched"`
	Resolved       int `json:"resolved"`
	ContentChanged int `json:"content_changed"`
	DependencyOnly int `json:"dependency_only"`
}

// AgentSnippetImpact lists consumers of changed snippets, separately from
// the selected pages. Consumers can be pages the change did not touch.
type AgentSnippetImpact struct {
	Status   string               `json:"status"`
	Head     *AgentImpactCoverage `json:"head"`
	Base     *AgentImpactCoverage `json:"base"`
	Snippets []AgentSnippet       `json:"snippets"`
}

// AgentImpactCoverage qualifies the consumer lookup at one revision.
type AgentImpactCoverage struct {
	Scope                string   `json:"scope"`
	Status               string   `json:"status"`
	AnalyzedFiles        int      `json:"analyzed_files"`
	FailedFiles          int      `json:"failed_files"`
	UnresolvedReferences int      `json:"unresolved_references"`
	PartialReferences    int      `json:"partial_references"`
	Limitations          []string `json:"limitations"`
}

// AgentSnippet is a changed supporting file with consumers on either side.
type AgentSnippet struct {
	Path    string             `json:"path"`
	OldPath string             `json:"old_path,omitempty"`
	Status  string             `json:"status"`
	Head    *AgentSnippetUsage `json:"head"`
	Base    *AgentSnippetUsage `json:"base"`
}

// AgentSnippetUsage counts distinct consuming pages and sections.
type AgentSnippetUsage struct {
	PageCount    int             `json:"page_count"`
	SectionCount int             `json:"section_count"`
	Consumers    []AgentConsumer `json:"consumers"`
}

// AgentConsumer is a consuming section and its reference locations.
type AgentConsumer struct {
	Path        string              `json:"path"`
	SectionID   string              `json:"section_id"`
	Title       string              `json:"title"`
	HeadingPath []string            `json:"heading_path"`
	StartLine   int                 `json:"start_line"`
	References  []ReferenceLocation `json:"references"`
}

// AgentCoverage lets a consumer tell a complete review from one whose
// evidence is missing. IncompleteReasons is sorted and empty when complete.
type AgentCoverage struct {
	Complete                           bool     `json:"complete"`
	IncompleteReasons                  []string `json:"incomplete_reasons"`
	AnalyzedFiles                      int      `json:"analyzed_files"`
	FailedFiles                        int      `json:"failed_files"`
	FilesMissingHistory                int      `json:"files_missing_history"`
	FilesPartialHistory                int      `json:"files_partial_history"`
	SectionsWithIncompleteDependencies int      `json:"sections_with_incomplete_dependencies"`
}

// AgentDiagnostic is a scan diagnostic for a selected page, located by path.
type AgentDiagnostic struct {
	Code      string  `json:"code"`
	Severity  string  `json:"severity"`
	Message   string  `json:"message"`
	Path      *string `json:"path"`
	SectionID *string `json:"section_id"`
	Reference *string `json:"reference"`
	Line      *int    `json:"line"`
}

// AgentContextInput is the evidence a review run already collected.
type AgentContextInput struct {
	Results    *analyzer.Results
	Config     *config.Config
	Review     *git.Review
	Selection  AgentSelection
	Comparison *Comparison
	// SnippetImpact is nil when the dependency scan did not run, and
	// SnippetSkipped then names why (AgentSnippet* constants).
	SnippetImpact  *SnippetImpact
	SnippetSkipped string
}

// agentErrorMessages are fixed so a failure document never echoes paths.
var agentErrorMessages = map[string]string{
	"invalid_arguments":            "The review arguments are invalid.",
	"repository_unavailable":       "The working directory is not inside a Git repository.",
	"configuration_invalid":        "The review configuration is invalid or names an unavailable path.",
	git.ReviewShallowHistory:       "The repository is a shallow clone. Fetch full history (fetch-depth: 0) and rerun.",
	git.ReviewRevisionUnresolved:   "A base or head revision could not be resolved to a commit.",
	git.ReviewMergeBaseUnavailable: "The base and head revisions have no merge base.",
	"analysis_failed":              "Documentation analysis failed.",
	"comparison_failed":            "The merge-base comparison failed.",
	"output_failed":                "Review reports could not be written.",
	"review_failed":                "The review failed.",
}

// AgentContextFailure is the document for a review that produced no evidence.
// The tool fields are nullable as in JSON 2.0.
func AgentContextFailure(code, toolVersion, buildRevision string) AgentContext {
	message, ok := agentErrorMessages[code]
	if !ok {
		code, message = "review_failed", agentErrorMessages["review_failed"]
	}
	return AgentContext{
		Schema: AgentContextSchema, Version: AgentContextVersion, Status: AgentStatusFailed,
		Tool:  &JSONTool{Version: stringPointer(toolVersion), BuildRevision: stringPointer(buildRevision)},
		Error: &AgentError{Code: code, Message: message + " See stderr for details."},
		Files: []AgentFile{}, Diagnostics: []AgentDiagnostic{},
	}
}

// excludedFromAgentDiagnostics describe the content walk rather than the
// changed paths; the selection summary replaces them.
var excludedFromAgentDiagnostics = map[string]bool{
	"zero_matched_files": true, "extension_skipped": true, "scan_exclusions": true,
}

// BuildAgentContext projects the review evidence. It is pure over its input.
func BuildAgentContext(in AgentContextInput) AgentContext {
	scan := buildJSON(in.Results, in.Config)
	scan.Review = in.Review
	out := AgentContext{
		Schema: AgentContextSchema, Version: AgentContextVersion,
		Tool:      &scan.Tool,
		Revisions: &AgentRevisions{Base: in.Review.Base, Head: in.Review.Head, MergeBase: in.Review.MergeBase},
		Analysis:  &AgentAnalysis{GeneratedAt: scan.GeneratedAt, ThresholdDays: in.Config.ThresholdDays},
		Files:     []AgentFile{}, Diagnostics: []AgentDiagnostic{},
		Coverage: &AgentCoverage{IncompleteReasons: []string{}},
	}
	selection := in.Selection
	selection.ContentExtensions = nonnil(selection.ContentExtensions)
	selection.Excluded = nonnil(selection.Excluded)
	slices.SortFunc(selection.Excluded, func(a, b AgentExclusion) int { return cmp.Compare(a.Kind, b.Kind) })
	out.Selection = &selection

	reasons := map[string]bool{}
	reusablePaths := map[string]string{}
	for _, r := range scan.Reusables {
		reusablePaths[r.ID] = r.Name
	}
	headFiles := map[string]*JSONFile{}
	filePaths := map[string]string{}
	for i := range scan.Files {
		headFiles[scan.Files[i].Path] = &scan.Files[i]
		filePaths[scan.Files[i].ID] = scan.Files[i].Path
	}
	for _, repo := range scan.Repositories {
		if repo.Status != "available" {
			reasons["repository_metadata_unavailable"] = true
		}
	}

	type afterKey struct {
		path, id string
		line     int
	}
	afterRows := map[afterKey]*ComparisonSection{}
	removedRows := map[string][]*ComparisonSection{}
	if in.Comparison != nil {
		out.Comparison = summarizeComparison(in.Comparison)
		if out.Comparison.Status != "complete" {
			reasons["comparison_partial"] = true
		}
		for i := range in.Comparison.Sections {
			row := &in.Comparison.Sections[i]
			if row.After != nil {
				afterRows[afterKey{row.After.Path, row.ID, row.After.Section.StartLine}] = row
			} else if row.Before != nil {
				removedRows[row.Before.Path] = append(removedRows[row.Before.Path], row)
			}
		}
	} else {
		out.Comparison = &AgentComparison{Status: "unavailable", Warnings: []string{}}
		reasons["comparison_unavailable"] = true
	}

	for _, change := range in.Review.Files {
		af := AgentFile{
			Path: change.Path, OldPath: change.OldPath, Status: change.Status,
			ChangedLines: nonnil(change.ChangedLines), HunkLines: nonnil(change.HunkLines),
			TouchedSections: []AgentSection{}, UntouchedSections: []AgentSection{}, RemovedSections: []AgentRemovedSection{},
		}
		if change.Status == "deleted" {
			af.AnalysisStatus, af.HistoryStatus = "not_applicable", "not_applicable"
		} else if jf := headFiles[change.Path]; jf == nil {
			af.AnalysisStatus, af.HistoryStatus = "missing", "missing"
			reasons["file_not_analyzed"] = true
		} else {
			id := jf.ID
			af.FileID = &id
			af.AnalysisStatus, af.HistoryStatus = jf.AnalysisStatus, jf.HistoryStatus
			switch {
			case jf.AnalysisStatus != "analyzed":
				out.Coverage.FailedFiles++
				reasons["analysis_failed"] = true
			default:
				out.Coverage.AnalyzedFiles++
			}
			switch jf.HistoryStatus {
			case "missing":
				out.Coverage.FilesMissingHistory++
				reasons["history_missing"] = true
			case "partial":
				out.Coverage.FilesPartialHistory++
				reasons["history_partial"] = true
			}
			for _, js := range jf.Sections {
				section := agentSection(js, reusablePaths)
				if section.AgeEvidence.DependencyEvidenceIncomplete {
					out.Coverage.SectionsWithIncompleteDependencies++
					reasons["dependency_evidence_incomplete"] = true
				}
				var row *ComparisonSection
				if in.Comparison != nil {
					row = afterRows[afterKey{jf.Path, js.ID, js.StartLine}]
					if row != nil {
						section.Comparison = &AgentSectionComparison{Status: row.Status, Change: row.Change, FreshnessCause: row.FreshnessCause, Resolved: row.Resolved, Reason: row.Reason}
					}
				}
				touch := AgentTouch{By: []string{}, ChangedLines: intersectRanges(change.ChangedLines, js.StartLine, js.EndLine)}
				if len(touch.ChangedLines) > 0 {
					touch.By = append(touch.By, "changed_lines")
				}
				if row != nil && row.Status == "matched" && (row.Change == "direct" || row.Change == "both") {
					touch.By = append(touch.By, "content_changed")
				}
				if len(touch.By) > 0 {
					section.Touch = &touch
					af.TouchedSections = append(af.TouchedSections, section)
				} else {
					af.UntouchedSections = append(af.UntouchedSections, section)
				}
			}
		}
		for _, side := range []string{change.Path, change.OldPath} {
			if side == "" || (side == change.Path && change.Status == "renamed") {
				continue
			}
			for _, row := range removedRows[side] {
				s := row.Before.Section
				af.RemovedSections = append(af.RemovedSections, AgentRemovedSection{
					ID: row.ID, Title: s.Title, HeadingPath: nonnil(s.HeadingPath),
					BaseStartLine: s.StartLine, BaseEndLine: s.EndLine, Status: row.Status, Reason: row.Reason,
				})
			}
		}
		slices.SortFunc(af.RemovedSections, func(a, b AgentRemovedSection) int {
			return cmp.Or(cmp.Compare(a.BaseStartLine, b.BaseStartLine), cmp.Compare(a.ID, b.ID))
		})
		out.Files = append(out.Files, af)
	}
	slices.SortFunc(out.Files, func(a, b AgentFile) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.OldPath, b.OldPath), cmp.Compare(a.Status, b.Status))
	})

	out.SnippetImpact = agentSnippetImpact(in.SnippetImpact, in.SnippetSkipped)
	switch out.SnippetImpact.Status {
	case agentSnippetUnavailable:
		reasons["snippet_impact_unavailable"] = true
	case agentSnippetCollected:
		for _, side := range []*AgentImpactCoverage{out.SnippetImpact.Head, out.SnippetImpact.Base} {
			if side != nil && side.Status != "complete" {
				reasons["snippet_impact_partial"] = true
			}
		}
	case AgentSnippetDisabled:
		if selection.ChangedFiles > 0 {
			reasons["snippet_impact_disabled"] = true
		}
	}

	for _, d := range scan.Diagnostics {
		if excludedFromAgentDiagnostics[d.Code] {
			continue
		}
		ad := AgentDiagnostic{Code: d.Code, Severity: d.Severity, Message: d.Message, SectionID: d.SectionID, Reference: d.Reference, Line: d.Line}
		if d.FileID != nil {
			if p, ok := filePaths[*d.FileID]; ok {
				ad.Path = &p
			}
		}
		out.Diagnostics = append(out.Diagnostics, ad)
	}
	slices.SortFunc(out.Diagnostics, func(a, b AgentDiagnostic) int {
		return cmp.Or(cmp.Compare(a.Code, b.Code), compareOptional(a.Path, b.Path), compareOptional(a.SectionID, b.SectionID),
			compareOptionalInt(a.Line, b.Line), compareOptional(a.Reference, b.Reference), cmp.Compare(a.Message, b.Message))
	})

	for reason := range reasons {
		out.Coverage.IncompleteReasons = append(out.Coverage.IncompleteReasons, reason)
	}
	slices.Sort(out.Coverage.IncompleteReasons)
	out.Coverage.Complete = len(reasons) == 0
	switch {
	case !out.Coverage.Complete:
		out.Status = AgentStatusIncomplete
	case len(out.Files) == 0 && len(out.SnippetImpact.Snippets) == 0:
		out.Status = AgentStatusNoChanges
	default:
		out.Status = AgentStatusReviewed
	}
	return out
}

func agentSection(js JSONSection, reusablePaths map[string]string) AgentSection {
	section := AgentSection{
		ID: js.ID, Title: js.Title, HeadingPath: nonnil(js.HeadingPath), StartLine: js.StartLine, EndLine: js.EndLine,
		AgeEvidence: AgentAgeEvidence{
			OwnLastChange: js.OwnLastChange.Date, EffectiveLastChange: js.EffectiveLastChange.Date,
			EffectiveAgeDays: js.AgeDays, EffectiveIsStale: js.IsStale, FreshnessSources: []AgentSource{},
		},
	}
	if attribution := js.JSONFreshnessAttribution; attribution != nil {
		section.AgeEvidence.OwnAgeDays = attribution.OwnAgeDays
		section.AgeEvidence.OwnIsStale = attribution.OwnIsStale
		section.AgeEvidence.MadeFreshByReusables = attribution.MadeFreshByReusables
		section.AgeEvidence.DependencyEvidenceIncomplete = attribution.DependencyEvidenceIncomplete
	}
	for _, source := range js.FreshnessSources {
		as := AgentSource{Kind: source.Kind}
		if source.ReusableID != nil {
			as.Path = reusablePaths[*source.ReusableID]
		}
		section.AgeEvidence.FreshnessSources = append(section.AgeEvidence.FreshnessSources, as)
	}
	slices.SortFunc(section.AgeEvidence.FreshnessSources, func(a, b AgentSource) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Path, b.Path))
	})
	for _, d := range js.Dependencies {
		// A skipped capture (such as an unimported component) was never an
		// include and supplies no evidence; review.json keeps it.
		if d.Status == "skipped" && len(d.ReusableIDs) == 0 {
			continue
		}
		ad := AgentDependency{Reference: d.Reference, Line: d.Line, Status: d.Status, Paths: []string{}}
		for _, id := range d.ReusableIDs {
			if p, ok := reusablePaths[id]; ok {
				ad.Paths = append(ad.Paths, p)
			}
		}
		slices.Sort(ad.Paths)
		section.Dependencies = append(section.Dependencies, ad)
	}
	return section
}

func summarizeComparison(c *Comparison) *AgentComparison {
	out := &AgentComparison{Status: "complete", Warnings: nonnil(c.Warnings)}
	for _, row := range c.Sections {
		switch row.Status {
		case "matched":
			out.Counts.Matched++
			switch row.Change {
			case "direct", "both":
				out.Counts.ContentChanged++
			case "dependency_only":
				out.Counts.DependencyOnly++
			}
		case "added":
			out.Counts.Added++
		case "removed":
			out.Counts.Removed++
		default:
			out.Counts.Unmatched++
		}
		if row.Resolved {
			out.Counts.Resolved++
		}
		if row.Reason != "" {
			out.Status = "partial"
		}
	}
	if len(out.Warnings) > 0 {
		out.Status = "partial"
	}
	return out
}

func agentSnippetImpact(impact *SnippetImpact, skipped string) *AgentSnippetImpact {
	out := &AgentSnippetImpact{Snippets: []AgentSnippet{}}
	if impact == nil {
		out.Status = skipped
		if out.Status == "" {
			out.Status = AgentSnippetNotConfigured
		}
		return out
	}
	out.Status = agentSnippetCollected
	out.Head = agentImpactCoverage(impact.Head.Coverage)
	if impact.Base != nil {
		out.Base = agentImpactCoverage(impact.Base.Coverage)
	}
	for _, side := range []*AgentImpactCoverage{out.Head, out.Base} {
		if side != nil && side.Status == "unavailable" {
			out.Status = agentSnippetUnavailable
		}
	}
	for _, s := range impact.Snippets {
		out.Snippets = append(out.Snippets, AgentSnippet{Path: s.Path, OldPath: s.OldPath, Status: s.Status, Head: agentUsage(s.Head), Base: agentUsage(s.Base)})
	}
	return out
}

func agentImpactCoverage(c DependencyCoverage) *AgentImpactCoverage {
	return &AgentImpactCoverage{
		Scope: c.Scope, Status: c.Status, AnalyzedFiles: c.AnalyzedFiles, FailedFiles: c.FailedFiles,
		UnresolvedReferences: c.UnresolvedReferences, PartialReferences: c.PartialReferences,
		Limitations: nonnil(c.Limitations),
	}
}

func agentUsage(usage *ReusableUsage) *AgentSnippetUsage {
	if usage == nil {
		return nil
	}
	out := &AgentSnippetUsage{PageCount: usage.PageCount, SectionCount: usage.SectionCount, Consumers: []AgentConsumer{}}
	for _, c := range usage.Consumers {
		out.Consumers = append(out.Consumers, AgentConsumer{
			Path: c.Path, SectionID: c.SectionID, Title: c.Title, HeadingPath: nonnil(c.HeadingPath),
			StartLine: c.StartLine, References: nonnil(c.References),
		})
	}
	return out
}

// intersectRanges clips sorted inclusive ranges to [start, end].
func intersectRanges(ranges []git.LineRange, start, end int) []git.LineRange {
	out := []git.LineRange{}
	for _, r := range ranges {
		lo, hi := max(r.Start, start), min(r.End, end)
		if lo <= hi {
			out = append(out, git.LineRange{Start: lo, End: hi})
		}
	}
	return out
}

func compareOptional(a, b *string) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	return cmp.Compare(*a, *b)
}

func compareOptionalInt(a, b *int) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	return cmp.Compare(*a, *b)
}

// WriteAgentContext writes exactly one indented JSON document.
func WriteAgentContext(w io.Writer, c AgentContext) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(c)
}
