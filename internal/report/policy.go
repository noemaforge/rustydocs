package report

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// policyTiers are the staleness tiers a policy can fail on, mildest first.
var policyTiers = []string{"warning", "caution", "critical"}

// StalenessPolicy says which stale sections fail a full scan. A review has no
// policy: section age alone never fails one.
type StalenessPolicy struct {
	// FailOn is the mildest staleness tier that fails the scan, "" for none.
	FailOn string
	// MaxStaleSections is the number of stale sections a scan may have, nil
	// for no limit.
	MaxStaleSections *int
}

// Enabled reports whether the policy can fail a scan.
func (p StalenessPolicy) Enabled() bool { return p.FailOn != "" || p.MaxStaleSections != nil }

// Validate rejects an unknown tier and a negative limit.
func (p StalenessPolicy) Validate() error {
	if p.FailOn != "" && !slices.Contains(policyTiers, p.FailOn) {
		return fmt.Errorf("unknown --fail-on severity %q (valid: %s)", p.FailOn, strings.Join(policyTiers, ", "))
	}
	if p.MaxStaleSections != nil && *p.MaxStaleSections < 0 {
		return fmt.Errorf("--max-stale-sections must be non-negative, got %d", *p.MaxStaleSections)
	}
	return nil
}

// PolicyResult is a policy's answer for one scan. Incomplete lists why the
// scan's evidence cannot support an answer, and then Violations does not
// decide anything: a shallow clone dates every line to one commit, a page
// without history is not stale, an unusable list of commits to pass over
// dates lines by the reformatting, and a snippet that is not in the scanned
// commit is dated by the commit that removed it, so each could pass for a
// fresh tree. What can only make a page look older, such as a supporting file
// that is missing, is not a reason.
type PolicyResult struct {
	Incomplete []string
	Violations []string
}

// Evaluate applies the policy to a full scan. unusableIgnoreRevs is the scan's
// analyzer.Results.UnusableIgnoreRevs.
func (p StalenessPolicy) Evaluate(scan JSONReport, unusableIgnoreRevs []string) PolicyResult {
	var result PolicyResult
	if scan.Coverage.AnalyzedFiles == 0 {
		result.Incomplete = append(result.Incomplete, "no files were analyzed")
	}
	if failed := scan.Coverage.FailedFiles; failed > 0 {
		result.Incomplete = append(result.Incomplete, count(failed, "file")+" could not be analyzed")
	}
	for _, repo := range scan.Repositories {
		switch {
		case repo.Shallow == nil:
			result.Incomplete = append(result.Incomplete, fmt.Sprintf("the history depth of repository %q is unknown", repo.Path))
		case *repo.Shallow:
			result.Incomplete = append(result.Incomplete, fmt.Sprintf("repository %q is a shallow clone (fetch the full history, with fetch-depth: 0 in GitHub Actions)", repo.Path))
		}
	}
	for _, list := range unusableIgnoreRevs {
		result.Incomplete = append(result.Incomplete, fmt.Sprintf("%q could not be used", list))
	}
	partial, first := 0, ""
	for _, f := range scan.Files {
		if f.HistoryStatus != "available" && !f.historyPartialBySupportOnly {
			if partial++; first == "" || f.Path < first {
				first = f.Path
			}
		}
	}
	if partial > 0 {
		verb := "have"
		if partial == 1 {
			verb = "has"
		}
		result.Incomplete = append(result.Incomplete, fmt.Sprintf("%s %s missing or partial Git history, such as %q", count(partial, "file"), verb, first))
	}
	removed, removedFile := 0, ""
	for _, f := range scan.Files {
		for _, s := range f.Sections {
			if s.datedByRemoved != "" {
				removed++
				removedFile = cmp.Or(removedFile, s.datedByRemoved)
			}
		}
	}
	if removed > 0 {
		result.Incomplete = append(result.Incomplete, fmt.Sprintf("%s dated by a file that is not in the scanned commit, such as %q", count(removed, "section"), removedFile))
	}

	if p.FailOn != "" {
		floor, failing := slices.Index(policyTiers, p.FailOn), 0
		for _, f := range scan.Files {
			for _, s := range f.Sections {
				if s.IsStale && slices.Index(policyTiers, s.Level) >= floor {
					failing++
				}
			}
		}
		if failing > 0 {
			tier := p.FailOn
			if tier != policyTiers[len(policyTiers)-1] {
				tier += " or worse"
			}
			result.Violations = append(result.Violations, fmt.Sprintf("%s at severity %s", count(failing, "stale section"), tier))
		}
	}
	if limit := p.MaxStaleSections; limit != nil && scan.Summary.StaleSections > *limit {
		result.Violations = append(result.Violations, fmt.Sprintf("%s, more than the %d allowed", count(scan.Summary.StaleSections, "stale section"), *limit))
	}
	return result
}

// count renders n with its noun, adding an s unless n is 1.
func count(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}
