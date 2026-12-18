package main

import (
	"errors"
	"io"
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
	results       *analyzer.Results
	cfg           *config.Config
	review        *git.Review
	comparison    *report.Comparison
	impact        *report.SnippetImpact
	candidates    []git.ReviewFile
	excluded      map[string]int
	snippetImpact bool
}

func writeAgentContext(w io.Writer, in agentContextInput) error {
	contentDir := "."
	if rel, err := filepath.Rel(in.review.Root, in.cfg.ContentDir); err == nil && filepath.IsLocal(rel) {
		contentDir = filepath.ToSlash(rel)
	}
	selection := report.AgentSelection{
		ContentDir: contentDir, Profile: in.cfg.ResolvedProfile.Name,
		ContentExtensions: in.cfg.ContentExtensions,
		ChangedFiles:      len(in.candidates), SelectedFiles: len(in.review.Files),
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
	return report.WriteAgentContext(w, report.BuildAgentContext(report.AgentContextInput{
		Results: in.results, Config: in.cfg, Review: in.review, Selection: selection,
		Comparison: in.comparison, SnippetImpact: in.impact, SnippetSkipped: skipped,
	}))
}
