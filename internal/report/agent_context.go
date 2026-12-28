package report

import (
	"cmp"
	"encoding/json"
	"io"
	"math"
	"slices"
	"strings"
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
// The list fields are the effective selection (config.Selection), with the
// same names and normalisation as the JSON 2.0 config object.
type AgentSelection struct {
	ContentDir        string           `json:"content_dir"`
	Profile           string           `json:"profile"`
	ContentExtensions []string         `json:"content_extensions"`
	ExcludePaths      []string         `json:"exclude_paths"`
	ExcludeDirs       []string         `json:"exclude_dirs"`
	ExcludePatterns   []string         `json:"exclude_patterns"`
	NoDefaultExcludes bool             `json:"no_default_excludes"`
	ChangedFiles      int              `json:"changed_files"`
	SelectedFiles     int              `json:"selected_files"`
	Excluded          []AgentExclusion `json:"excluded"`
}

// AgentExclusion is an open-ended kind with a count.
type AgentExclusion struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

// AgentFile is one selected changed page. Deleted pages and pages moved out
// of the selection have no head sections; their merge-base sections appear in
// removed_sections.
type AgentFile struct {
	Path           string          `json:"path"`
	OldPath        string          `json:"old_path,omitempty"`
	Status         string          `json:"status"`
	FileID         *string         `json:"file_id"`
	AnalysisStatus string          `json:"analysis_status"`
	HistoryStatus  string          `json:"history_status"`
	ChangedLines   []git.LineRange `json:"changed_lines"`
	HunkLines      []git.LineRange `json:"hunk_lines"`
	// FrontmatterChanged is true when the diff changed or removed a page's
	// lead, at head or at the merge base: the frontmatter and the blank
	// lines before the first body line (ReviewFile's HeadLeadLines and
	// BaseLeadLines). A lead edit touches no section.
	FrontmatterChanged bool `json:"frontmatter_changed"`
	// ImportsChanged is true when the diff changed or removed an MDX import
	// declaration, or a line of the import block between the lead and the
	// first header (ReviewFile's HeadImportLines and BaseImportLines), or an
	// edit elsewhere changed which declarations MDX reads
	// (ImportDeclarationsChanged). The sections the edit reaches are touched
	// by "import_changed".
	ImportsChanged    bool                  `json:"imports_changed"`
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
	OwnAgeIsLowerBound           *bool         `json:"own_age_is_lower_bound"`
	AgeIsLowerBound              *bool         `json:"age_is_lower_bound"`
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
	BrokenConsumers []AgentConsumer    `json:"broken_consumers"`
	BrokenImports   []AgentImport      `json:"broken_imports"`
	Path            string             `json:"path"`
	OldPath         string             `json:"old_path,omitempty"`
	Status          string             `json:"status"`
	Head            *AgentSnippetUsage `json:"head"`
	Base            *AgentSnippetUsage `json:"base"`
}

// AgentImport is a head page still importing a removed path, with the
// locations of the imports.
type AgentImport struct {
	Path       string              `json:"path"`
	References []ReferenceLocation `json:"references"`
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
// Caveats use the same codes for limitations that cannot affect the evidence
// about this change; a code appears in at most one of the two lists.
type AgentCoverage struct {
	Complete                           bool     `json:"complete"`
	IncompleteReasons                  []string `json:"incomplete_reasons"`
	Caveats                            []string `json:"caveats"`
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

// AgentContextInput is the evidence a review run already collected. Review
// files carry the agent statuses: a rename across the selection boundary is
// AgentFileMovedIn or AgentFileMovedOut.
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
	// SupportingFileChanged reports that a changed path could be a supporting
	// file under the resolved profile (analyzer.ReviewSupportCandidate).
	SupportingFileChanged bool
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

// Agent file statuses beyond Git's added, modified, renamed and deleted. A
// rename across the selection boundary is reported from the reviewed scope's
// point of view: the page entered it or left it.
const (
	AgentFileMovedIn  = "moved_in"
	AgentFileMovedOut = "moved_out"
	// agentSectionRenamed marks a head section of a renamed page paired by
	// heading path with the same section at the page's old path.
	agentSectionRenamed = "renamed"
)

// BuildAgentContext projects the review evidence. It is pure over its input.
//
// Coverage separates gaps in the evidence about the change from limitations
// elsewhere. A gap becomes an incomplete reason only when it concerns what
// the change reached: a section the diff changed, a supporting file the
// change could have touched. Anything else is listed under caveats with the
// same code, so a limitation is never hidden and never mistaken for a gap.
func BuildAgentContext(in AgentContextInput) AgentContext {
	scan := buildJSON(in.Results, in.Config)
	scan.Review = in.Review
	out := AgentContext{
		Schema: AgentContextSchema, Version: AgentContextVersion,
		Tool:      &scan.Tool,
		Revisions: &AgentRevisions{Base: in.Review.Base, Head: in.Review.Head, MergeBase: in.Review.MergeBase},
		Analysis:  &AgentAnalysis{GeneratedAt: scan.GeneratedAt, ThresholdDays: in.Config.ThresholdDays},
		Files:     []AgentFile{}, Diagnostics: []AgentDiagnostic{},
		Coverage: &AgentCoverage{IncompleteReasons: []string{}, Caveats: []string{}},
	}
	selection := in.Selection
	selection.ContentExtensions = nonnil(selection.ContentExtensions)
	selection.ExcludePaths = nonnil(selection.ExcludePaths)
	selection.ExcludeDirs = nonnil(selection.ExcludeDirs)
	selection.ExcludePatterns = nonnil(selection.ExcludePatterns)
	selection.Excluded = nonnil(selection.Excluded)
	slices.SortFunc(selection.Excluded, func(a, b AgentExclusion) int { return cmp.Compare(a.Kind, b.Kind) })
	out.Selection = &selection

	reasons, caveats := map[string]bool{}, map[string]bool{}
	note := func(code string, gap bool) {
		if gap {
			reasons[code] = true
		} else {
			caveats[code] = true
		}
	}
	reportsUnresolved := in.Config.ResolvedProfile.Resolver.ReportsUnresolvedIncludes()
	reusablePaths := map[string]string{}
	for _, r := range scan.Reusables {
		reusablePaths[r.ID] = r.Name
	}
	headFiles := map[string]*JSONFile{}
	filePaths := map[string]string{}
	// headFirstLine is the start of each analyzed page's first section.
	headFirstLine := map[string]int{}
	for i := range scan.Files {
		headFiles[scan.Files[i].Path] = &scan.Files[i]
		filePaths[scan.Files[i].ID] = scan.Files[i].Path
		if sections := scan.Files[i].Sections; len(sections) > 0 {
			headFirstLine[scan.Files[i].Path] = sections[0].StartLine
		}
	}
	for _, repo := range scan.Repositories {
		if repo.Status != "available" {
			reasons["repository_metadata_unavailable"] = true
		}
	}

	// Each change is reachable from its head path and its merge-base path.
	changes := map[string]*git.ReviewFile{}
	baseChanges := map[string]*git.ReviewFile{}
	for i := range in.Review.Files {
		change := &in.Review.Files[i]
		switch change.Status {
		case "added", AgentFileMovedIn:
			changes[change.Path] = change
		case "deleted":
			baseChanges[change.Path] = change
		case "renamed", AgentFileMovedOut:
			changes[change.Path] = change
			baseChanges[change.OldPath] = change
		default:
			changes[change.Path] = change
			baseChanges[change.Path] = change
		}
	}

	type afterKey struct {
		path, id string
		line     int
	}
	afterRows := map[afterKey]*ComparisonSection{}
	baseRows := map[string][]*ComparisonSection{}
	paired := map[*ComparisonSection]*ComparisonSection{}
	if in.Comparison != nil {
		out.Comparison = summarizeComparison(in.Comparison)
		for i := range in.Comparison.Sections {
			row := &in.Comparison.Sections[i]
			if row.After != nil {
				afterRows[afterKey{row.After.Path, row.ID, row.After.Section.StartLine}] = row
			} else if row.Before != nil {
				baseRows[row.Before.Path] = append(baseRows[row.Before.Path], row)
			}
		}
		paired = pairRenamedSections(in.Review.Files, in.Comparison.Sections)
		for _, warning := range out.Comparison.Warnings {
			// Row-derived warnings are judged row by row below.
			if warning != warningAmbiguous && warning != warningUncertainAbsence {
				reasons["comparison_partial"] = true
			}
		}
		for i := range in.Comparison.Sections {
			row := &in.Comparison.Sections[i]
			if row.Reason == "" || rowExplainedByMove(row, changes, baseChanges) {
				continue
			}
			note("comparison_partial", !row.sectionEvidenceComplete && rowChanged(row, changes, baseChanges, headFirstLine))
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
		basePath := change.Path
		if change.OldPath != "" {
			basePath = change.OldPath
		}
		headHeadings := map[string]bool{}
		if change.Status == "deleted" || change.Status == AgentFileMovedOut {
			af.AnalysisStatus, af.HistoryStatus = "not_applicable", "not_applicable"
			af.ChangedLines, af.HunkLines = []git.LineRange{}, []git.LineRange{}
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
			// A page's history can be partial only because a supporting file
			// of one section is unavailable. That is a gap in this change's
			// evidence when the page's own history is partial or a touched
			// section uses the file, and a caveat otherwise.
			historyGap := false
			switch jf.HistoryStatus {
			case "missing":
				out.Coverage.FilesMissingHistory++
				reasons["history_missing"] = true
			case "partial":
				out.Coverage.FilesPartialHistory++
				historyGap = !jf.historyPartialBySupportOnly
			}
			af.FrontmatterChanged = len(intersectRanges(change.ChangedLines, 1, change.HeadLeadLines)) > 0
			bodyChanged := bodyLines(change.ChangedLines, change.HeadLeadLines, change.HeadImportLines)
			for _, js := range jf.Sections {
				headHeadings[strings.Join(js.HeadingPath, "\x00")] = true
				section := agentSection(js, reusablePaths)
				var row *ComparisonSection
				if in.Comparison != nil {
					row = afterRows[afterKey{jf.Path, js.ID, js.StartLine}]
					section.Comparison = agentSectionComparison(row, paired[row], change.Status)
				}
				touch := AgentTouch{By: []string{}, ChangedLines: intersectRanges(bodyChanged, js.StartLine, js.EndLine)}
				if len(touch.ChangedLines) > 0 {
					touch.By = append(touch.By, "changed_lines")
				}
				if c := section.Comparison; c != nil && (c.Status == "matched" || c.Status == agentSectionRenamed) && (c.Change == "direct" || c.Change == "both") {
					touch.By = append(touch.By, "content_changed")
				}
				if anchoredIn(bodyRemovalAnchors(&change, headFirstLine[jf.Path]), js.StartLine, js.EndLine) {
					touch.By = append(touch.By, "removed_lines")
				}
				if importChangeReaches(js.Dependencies, &change, section.Comparison) {
					touch.By = append(touch.By, "import_changed")
				}
				touched := len(touch.By) > 0
				if section.AgeEvidence.DependencyEvidenceIncomplete {
					gap := touched && (reportsUnresolved || !js.unresolvedReferencesOnly)
					if gap {
						out.Coverage.SectionsWithIncompleteDependencies++
					}
					note("dependency_evidence_incomplete", gap)
				}
				if touched && js.supportHistoryPartial {
					historyGap = true
				}
				if touched {
					section.Touch = &touch
					af.TouchedSections = append(af.TouchedSections, section)
				} else {
					af.UntouchedSections = append(af.UntouchedSections, section)
				}
			}
			if jf.HistoryStatus == "partial" {
				note("history_partial", historyGap)
			}
		}
		af.ImportsChanged = rangesIntersect(change.ChangedLines, change.HeadImportLines) || rangesIntersect(change.RemovedLines, change.BaseImportLines) ||
			change.ImportDeclarationsChanged
		if change.Status != "added" && change.Status != AgentFileMovedIn {
			if !af.FrontmatterChanged {
				af.FrontmatterChanged = len(intersectRanges(change.RemovedLines, 1, change.BaseLeadLines)) > 0
			}
			for _, row := range baseRows[basePath] {
				if paired[row] != nil {
					continue
				}
				s := row.Before.Section
				removed := AgentRemovedSection{
					ID: row.ID, Title: s.Title, HeadingPath: nonnil(s.HeadingPath),
					BaseStartLine: s.StartLine, BaseEndLine: s.EndLine, Status: row.Status, Reason: row.Reason,
				}
				switch {
				case rowExplainedByMove(row, changes, baseChanges):
					removed.Status, removed.Reason = "removed", ""
				case row.Status == "unmatched" && headHeadings[strings.Join(s.HeadingPath, "\x00")]:
					// The heading still exists at head; the section is not gone.
					continue
				}
				af.RemovedSections = append(af.RemovedSections, removed)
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
	// Snippet coverage matters only when a changed path could be a supporting
	// file; otherwise no consumer of this change can be missing.
	supporting := in.SupportingFileChanged || len(out.SnippetImpact.Snippets) > 0
	switch out.SnippetImpact.Status {
	case agentSnippetUnavailable:
		note("snippet_impact_unavailable", supporting)
	case agentSnippetCollected:
		for _, side := range []*SnippetImpactEvidence{&in.SnippetImpact.Head, in.SnippetImpact.Base} {
			if side != nil && side.Coverage.Status != "complete" {
				note("snippet_impact_partial", supporting && side.Coverage.mayHideConsumers())
			}
		}
	case AgentSnippetDisabled:
		if selection.ChangedFiles > 0 {
			note("snippet_impact_disabled", supporting)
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
		return cmp.Or(cmp.Compare(a.Code, b.Code), cmp.Compare(a.Severity, b.Severity), compareOptional(a.Path, b.Path),
			compareOptional(a.SectionID, b.SectionID), compareOptionalInt(a.Line, b.Line), compareOptional(a.Reference, b.Reference),
			cmp.Compare(a.Message, b.Message))
	})

	for reason := range reasons {
		out.Coverage.IncompleteReasons = append(out.Coverage.IncompleteReasons, reason)
	}
	for caveat := range caveats {
		if !reasons[caveat] {
			out.Coverage.Caveats = append(out.Coverage.Caveats, caveat)
		}
	}
	slices.Sort(out.Coverage.IncompleteReasons)
	slices.Sort(out.Coverage.Caveats)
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

// agentSectionComparison describes a head section's comparison row. A page
// that entered the selection has no merge-base side, so its sections are
// added. A renamed page's section paired with its old-path section carries
// the fingerprint change between the two.
func agentSectionComparison(row, pair *ComparisonSection, fileStatus string) *AgentSectionComparison {
	switch {
	case row == nil:
		return nil
	case pair != nil:
		change := "unknown"
		if pair.Before != nil && row.After != nil {
			change = fingerprintChange(&pair.Before.Section, &row.After.Section)
		}
		return &AgentSectionComparison{Status: agentSectionRenamed, Change: change}
	case fileStatus == AgentFileMovedIn && row.Before == nil && row.Reason == reasonOutsideReviewScope:
		return &AgentSectionComparison{Status: "added"}
	}
	return &AgentSectionComparison{Status: row.Status, Change: row.Change, FreshnessCause: row.FreshnessCause, Resolved: row.Resolved, Reason: row.Reason}
}

// pairRenamedSections pairs, for each renamed page, the merge-base sections
// of its old path with the head sections of its new path that share a heading
// path, when that heading path is unique on both sides. The map holds both
// directions of each pair.
func pairRenamedSections(changes []git.ReviewFile, rows []ComparisonSection) map[*ComparisonSection]*ComparisonSection {
	pairs := map[*ComparisonSection]*ComparisonSection{}
	type side struct {
		path, heading string
	}
	before, after := map[side][]*ComparisonSection{}, map[side][]*ComparisonSection{}
	for i := range rows {
		row := &rows[i]
		switch {
		case row.Status == "removed" && row.Before != nil && row.After == nil:
			key := side{row.Before.Path, strings.Join(row.Before.Section.HeadingPath, "\x00")}
			before[key] = append(before[key], row)
		case row.Status == "added" && row.After != nil && row.Before == nil:
			key := side{row.After.Path, strings.Join(row.After.Section.HeadingPath, "\x00")}
			after[key] = append(after[key], row)
		}
	}
	for _, change := range changes {
		if change.Status != "renamed" {
			continue
		}
		for key, olds := range before {
			if key.path != change.OldPath {
				continue
			}
			news := after[side{change.Path, key.heading}]
			if len(olds) == 1 && len(news) == 1 {
				pairs[olds[0]], pairs[news[0]] = news[0], olds[0]
			}
		}
	}
	return pairs
}

// rowExplainedByMove reports a one-sided row whose absence is only the page
// crossing the selection boundary: a page that left it has no head side and
// a page that entered it has no merge-base side.
func rowExplainedByMove(row *ComparisonSection, changes, baseChanges map[string]*git.ReviewFile) bool {
	if row.Reason != reasonOutsideReviewScope {
		return false
	}
	if row.Before != nil && row.After == nil {
		change := baseChanges[row.Before.Path]
		return change != nil && change.Status == AgentFileMovedOut
	}
	if row.After != nil && row.Before == nil {
		change := changes[row.After.Path]
		return change != nil && change.Status == AgentFileMovedIn
	}
	return false
}

// rowChanged reports whether the diff reached a comparison row's section on
// either side. A section outside every changed line, removal, removed
// merge-base line and changed import binding cannot have changed, so a gap in
// comparing it says nothing about the change. A row this review cannot place
// counts as changed.
func rowChanged(row *ComparisonSection, changes, baseChanges map[string]*git.ReviewFile, headFirstLine map[string]int) bool {
	placed := false
	if a := row.After; a != nil {
		if change := changes[a.Path]; change != nil {
			placed = true
			s := a.Section
			if change.Status == "added" || change.Status == AgentFileMovedIn ||
				len(intersectRanges(bodyLines(change.ChangedLines, change.HeadLeadLines, change.HeadImportLines), s.StartLine, s.EndLine)) > 0 ||
				anchoredIn(bodyRemovalAnchors(change, headFirstLine[a.Path]), s.StartLine, s.EndLine) ||
				importChangeReaches(s.Dependencies, change, nil) {
				return true
			}
		}
	}
	if b := row.Before; b != nil {
		if change := baseChanges[b.Path]; change != nil {
			placed = true
			s := b.Section
			if change.Status == "deleted" || change.Status == AgentFileMovedOut ||
				len(intersectRanges(bodyLines(change.RemovedLines, change.BaseLeadLines, change.BaseImportLines), s.StartLine, s.EndLine)) > 0 {
				return true
			}
		}
	}
	return !placed
}

// bodyRemovalAnchors returns the anchors of change's removal runs that can
// touch a section. A run lying entirely in the merge base's lead
// (BaseLeadLines) and import lines (BaseImportLines) removed only
// frontmatter, blank separator lines or import declarations, which
// frontmatter_changed and imports_changed report; it touches no section. A
// run that reaches the body but is anchored above first, the head page's
// first section, removed body text at the top of the page: like a run at the
// start of the file, it belongs to that section. For a change without
// RemovalRuns every anchor counts.
func bodyRemovalAnchors(change *git.ReviewFile, first int) []int {
	if len(change.RemovalRuns) != len(change.RemovalAnchors) {
		return change.RemovalAnchors
	}
	anchors := []int{}
	for i, anchor := range change.RemovalAnchors {
		run := change.RemovalRuns[i]
		if len(bodyLines([]git.LineRange{run}, change.BaseLeadLines, change.BaseImportLines)) == 0 {
			continue
		}
		anchors = append(anchors, max(anchor, first))
	}
	return anchors
}

// importChangeReaches reports whether an edit of change's import declarations
// reaches a section with these dependencies: the section uses a name a changed
// declaration binds, and its comparison, when there is one, does not show the
// section's dependencies unchanged.
func importChangeReaches(deps []JSONDependency, change *git.ReviewFile, c *AgentSectionComparison) bool {
	if c != nil && (c.Status == "matched" || c.Status == agentSectionRenamed) && (c.Change == "unchanged" || c.Change == "direct") {
		return false
	}
	for _, d := range deps {
		if _, found := slices.BinarySearch(change.ImportBindingsChanged, d.Reference); found {
			return true
		}
	}
	return false
}

// subtractRanges removes sorted inclusive ranges cut from sorted inclusive
// ranges.
func subtractRanges(ranges, cut []git.LineRange) []git.LineRange {
	out := []git.LineRange{}
	for _, r := range ranges {
		for _, c := range cut {
			if c.End < r.Start || c.Start > r.End {
				continue
			}
			if c.Start > r.Start {
				out = append(out, git.LineRange{Start: r.Start, End: c.Start - 1})
			}
			r.Start = c.End + 1
			if r.Start > r.End {
				break
			}
		}
		if r.Start <= r.End {
			out = append(out, r)
		}
	}
	return out
}

// rangesIntersect reports whether two sets of sorted inclusive ranges share a
// line.
func rangesIntersect(a, b []git.LineRange) bool {
	for _, r := range b {
		if len(intersectRanges(a, r.Start, r.End)) > 0 {
			return true
		}
	}
	return false
}

// bodyLines drops the lines of a page's lead, the first lead lines, and its
// import lines from sorted inclusive ranges: an edit there is reported by
// frontmatter_changed or imports_changed, not as a section's own text, which
// never includes an import declaration.
func bodyLines(ranges []git.LineRange, lead int, imports []git.LineRange) []git.LineRange {
	if lead > 0 {
		ranges = intersectRanges(ranges, lead+1, math.MaxInt)
	}
	return subtractRanges(ranges, imports)
}

// anchoredIn reports whether a removal anchor falls in [start, end]. Anchor
// 0, a removal at the start of the file, belongs to whatever begins on line 1.
// bodyRemovalAnchors has already moved an anchor above the first section onto
// it.
func anchoredIn(anchors []int, start, end int) bool {
	for _, a := range anchors {
		if a = max(a, 1); a >= start && a <= end {
			return true
		}
	}
	return false
}

func agentSection(js JSONSection, reusablePaths map[string]string) AgentSection {
	section := AgentSection{
		ID: js.ID, Title: js.Title, HeadingPath: nonnil(js.HeadingPath), StartLine: js.StartLine, EndLine: js.EndLine,
		AgeEvidence: AgentAgeEvidence{
			OwnAgeIsLowerBound: js.OwnAgeIsLowerBound, AgeIsLowerBound: js.AgeIsLowerBound,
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
		out.Snippets = append(out.Snippets, AgentSnippet{BrokenConsumers: agentConsumers(s.BrokenConsumers), BrokenImports: agentImports(s.BrokenImports), Path: s.Path, OldPath: s.OldPath, Status: s.Status, Head: agentUsage(s.Head), Base: agentUsage(s.Base)})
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
	return &AgentSnippetUsage{PageCount: usage.PageCount, SectionCount: usage.SectionCount, Consumers: agentConsumers(nonnil(usage.Consumers))}
}

func agentConsumers(consumers []ReusableConsumer) []AgentConsumer {
	if consumers == nil {
		return nil
	}
	out := make([]AgentConsumer, 0, len(consumers))
	for _, c := range consumers {
		out = append(out, AgentConsumer{
			Path: c.Path, SectionID: c.SectionID, Title: c.Title, HeadingPath: nonnil(c.HeadingPath),
			StartLine: c.StartLine, References: nonnil(c.References),
		})
	}
	return out
}

func agentImports(imports []ReusableImport) []AgentImport {
	if imports == nil {
		return nil
	}
	out := make([]AgentImport, 0, len(imports))
	for _, page := range imports {
		out = append(out, AgentImport{Path: page.Path, References: nonnil(page.References)})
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
