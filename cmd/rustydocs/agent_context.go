package main

import (
	"errors"
	"path/filepath"

	"github.com/noemaforge/rustydocs/internal/analyzer"
	"github.com/noemaforge/rustydocs/internal/config"
	"github.com/noemaforge/rustydocs/internal/git"
	"github.com/noemaforge/rustydocs/internal/report"
)

// reviewFailure attaches an agent context error code to a review error
// without changing the message printed on stderr.
type reviewFailure struct {
	code string
	err  error
}

func (f *reviewFailure) Error() string { return f.err.Error() }
func (f *reviewFailure) Unwrap() error { return f.err }

func reviewFailed(code string, err error) error {
	return &reviewFailure{code: code, err: err}
}

// reviewFailureCode classifies an error for the failure document. Revision
// failures come from the git package; everything else is tagged here.
func reviewFailureCode(err error) string {
	var failure *reviewFailure
	if errors.As(err, &failure) {
		return failure.code
	}
	var revision *git.ReviewError
	if errors.As(err, &revision) {
		return revision.Code
	}
	return "review_failed"
}

// agentContextInput is what runReview has already collected.
type agentContextInput struct {
	results    *analyzer.Results
	cfg        *config.Config
	review     *git.Review
	comparison *report.Comparison
	impact     *report.SnippetImpact
	candidates []git.ReviewFile
	// selection is the review's one selection authority; agentReview asks it,
	// without recording, whether a rename's old path was selectable.
	selection *analyzer.ReviewSelector
	// movedOut are renames from a selected page to an unselected path.
	movedOut      []git.ReviewFile
	excluded      map[string]int
	snippetImpact bool
}

// agentReview reports the selected changes from the reviewed scope's point of
// view. A rename whose old path was not selectable entered the scope and is
// reviewed like an added page; one whose new path is not selectable left it.
func agentReview(in agentContextInput) (*git.Review, error) {
	review := *in.review
	review.Files = make([]git.ReviewFile, 0, len(in.review.Files)+len(in.movedOut))
	for _, f := range in.review.Files {
		if f.Status == "renamed" && !in.selection.Included(filepath.Join(in.review.Root, filepath.FromSlash(f.OldPath))) {
			f.Status = report.AgentFileMovedIn
			if err := in.review.WholeFileRanges(&f); err != nil {
				return nil, err
			}
		}
		review.Files = append(review.Files, f)
	}
	for _, f := range in.movedOut {
		f.Status = report.AgentFileMovedOut
		f.ChangedLines, f.HunkLines, f.RemovalAnchors = nil, nil, nil
		review.Files = append(review.Files, f)
	}
	return &review, nil
}

// supportingFileChanged reports whether any changed path, on either side of
// a rename, could be a supporting file under the resolved profile.
func supportingFileChanged(cfg *config.Config, root string, changes []git.ReviewFile) bool {
	for _, f := range changes {
		for _, p := range []string{f.Path, f.OldPath} {
			if p != "" && analyzer.ReviewSupportCandidate(cfg, filepath.Join(root, filepath.FromSlash(p))) {
				return true
			}
		}
	}
	return false
}

// agentContextDocument builds the document from the collected evidence.
func agentContextDocument(in agentContextInput) (report.AgentContext, error) {
	contentDir := "."
	if rel, err := filepath.Rel(in.review.Root, in.cfg.ContentDir); err == nil && filepath.IsLocal(rel) {
		contentDir = filepath.ToSlash(rel)
	}
	review, err := agentReview(in)
	if err != nil {
		return report.AgentContext{}, err
	}
	selection := report.AgentSelection{
		ContentDir: contentDir, Profile: in.cfg.ResolvedProfile.Name,
		ContentExtensions: in.cfg.ContentExtensions,
		ChangedFiles:      len(in.candidates), SelectedFiles: len(review.Files),
	}
	for kind, count := range in.excluded {
		selection.Excluded = append(selection.Excluded, report.AgentExclusion{Kind: kind, Count: count})
	}
	skipped := ""
	switch {
	case in.impact != nil:
	case len(in.cfg.Reusables.Patterns) == 0:
		skipped = report.AgentSnippetNotConfigured
	case !in.snippetImpact:
		skipped = report.AgentSnippetDisabled
	default:
		skipped = report.AgentSnippetNoChanges
	}
	return report.BuildAgentContext(report.AgentContextInput{
		Results: in.results, Config: in.cfg, Review: review, Selection: selection,
		Comparison: in.comparison, SnippetImpact: in.impact, SnippetSkipped: skipped,
		SupportingFileChanged: supportingFileChanged(in.cfg, in.review.Root, in.candidates),
	}), nil
}
