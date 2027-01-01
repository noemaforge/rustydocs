package main

import (
	"cmp"
	"errors"
	"flag"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/noemaforge/rustydocs/internal/analyzer"
	"github.com/noemaforge/rustydocs/internal/config"
	"github.com/noemaforge/rustydocs/internal/git"
	"github.com/noemaforge/rustydocs/internal/parser"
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

// agentContextRequested reports whether argv asks for agent context mode,
// reading it the way fs.Parse would: flags end at "--" or the first
// non-flag argument, a non-boolean flag without "=" consumes the next
// argument, and a later occurrence overrides an earlier one.
//
// fs.Parse stops at the first argument it rejects (an unknown flag, bad flag
// syntax such as "-=x", an invalid value, a non-boolean flag missing its
// value), so occurrences after that point never override the mode in effect
// there: the mode is requested when it was in effect where parsing stopped,
// or when the rest of the arguments request it, read the same way. A
// malformed --agent-context value counts as a request. Either way the
// argument error is reported as a document.
func agentContextRequested(fs *flag.FlagSet, argv []string) bool {
	requested, failed, atFailure := false, false, false
	fail := func() {
		if !failed {
			failed, atFailure, requested = true, requested, false
		}
	}
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		if len(arg) < 2 || arg[0] != '-' || arg == "--" {
			break
		}
		name := strings.TrimPrefix(arg[1:], "-")
		if name == "" || name[0] == '-' || name[0] == '=' {
			// "-=x", "--=x" and "---x" are bad flag syntax, which fs.Parse
			// rejects like an unknown flag.
			fail()
			continue
		}
		name, value, hasValue := strings.Cut(name, "=")
		if name == "agent-context" {
			v, err := strconv.ParseBool(value)
			if hasValue && err != nil {
				requested = true
				fail()
				continue
			}
			requested = !hasValue || v
			continue
		}
		f := fs.Lookup(name)
		if f == nil {
			fail()
			continue
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			if _, err := strconv.ParseBool(value); hasValue && err != nil {
				fail()
			}
			continue
		}
		if !hasValue {
			if i+1 == len(argv) {
				fail()
				break
			}
			i++
			value = argv[i]
		}
		if !flagValueValid(f, value) {
			fail()
		}
	}
	return atFailure || requested
}

// flagValueValid reports whether fs.Parse would accept value for a
// non-boolean flag of one of the standard numeric kinds. Any other flag
// accepts every value as far as the pre-scan can tell without setting it.
func flagValueValid(f *flag.Flag, value string) bool {
	getter, ok := f.Value.(flag.Getter)
	if !ok {
		return true
	}
	var err error
	switch getter.Get().(type) {
	case int, int64:
		_, err = strconv.ParseInt(value, 0, 64)
	case uint, uint64:
		_, err = strconv.ParseUint(value, 0, 64)
	case float64:
		_, err = strconv.ParseFloat(value, 64)
	case time.Duration:
		_, err = time.ParseDuration(value)
	}
	return err == nil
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
	movedOut []git.ReviewFile
	// excluded counts the other unselected changes by the kind
	// selection.Classify named.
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
		if err := setLeadLines(in.review, &f, in.cfg.ResolvedProfile); err != nil {
			return nil, err
		}
		review.Files = append(review.Files, f)
	}
	for _, f := range in.movedOut {
		f.Status = report.AgentFileMovedOut
		f.ChangedLines, f.HunkLines, f.RemovedLines, f.RemovalAnchors, f.RemovalRuns = nil, nil, nil, nil, nil
		review.Files = append(review.Files, f)
	}
	return &review, nil
}

// setLeadLines records, for each side of f the diff changed or removed lines
// on, how many lines at its top are frontmatter or the blank lines after it,
// so the agent context can tell a frontmatter edit from a body edit, and,
// under an import map, which lines are import declarations and which names
// the changed declarations bind. Under an import map a changed page's two
// sides are both read, since an edit outside the declarations can still
// change what MDX reads as one (importDeclarationsDiffer); otherwise only
// the sides the diff changed or removed lines on are.
func setLeadLines(review *git.Review, f *git.ReviewFile, profile config.Profile) error {
	hasImports := func(p string) bool {
		return profile.ImportMap && profile.ParserCapabilities.EvaluatesImports(filepath.Ext(p))
	}
	baseImports, headImports := hasImports(cmp.Or(f.OldPath, f.Path)), hasImports(f.Path)
	importMap := baseImports || headImports
	bindings := map[string]bool{}
	// A rename can turn a page's imports on or off without changing a line.
	changed := len(f.RemovedLines) > 0 || len(f.ChangedLines) > 0 || baseImports != headImports
	var baseLead, headLead parser.PageLeadInfo
	if len(f.RemovedLines) > 0 || importMap && changed {
		base, err := review.BaseContent(f)
		if err != nil {
			return err
		}
		baseLead = parser.PageLead(string(base), baseImports)
		if len(f.RemovedLines) > 0 {
			f.BaseLeadLines = baseLead.Lines
			f.BaseImportLines = importLines(baseLead, f.RemovedLines, bindings)
		}
	}
	if len(f.ChangedLines) > 0 || importMap && changed {
		head, err := review.HeadContent(f)
		if err != nil {
			return err
		}
		headLead = parser.PageLead(string(head), headImports)
		if len(f.ChangedLines) > 0 {
			f.HeadLeadLines = headLead.Lines
			f.HeadImportLines = importLines(headLead, f.ChangedLines, bindings)
		}
	}
	f.ImportDeclarationsChanged = importMap && changed && importDeclarationsDiffer(baseLead.Imports, headLead.Imports, bindings)
	f.ImportBindingsChanged = nil
	for name := range bindings {
		f.ImportBindingsChanged = append(f.ImportBindingsChanged, name)
	}
	slices.Sort(f.ImportBindingsChanged)
	return nil
}

// importDeclarationsDiffer compares the import declarations MDX reads at the
// merge base and at head, adds to bindings every name bound differently —
// bound on one side only, or to another module — and reports whether the
// two sides' declarations differ at all, a side-effect import included. A
// change to the lines around a declaration can make MDX read it differently
// without touching it: deleting the blank line above "import A …" makes it
// a paragraph's text. Moving or reformatting a declaration changes nothing.
func importDeclarationsDiffer(base, head []parser.ImportDeclaration, bindings map[string]bool) bool {
	bound := func(decls []parser.ImportDeclaration) (map[string]string, map[string]int) {
		names, signatures := map[string]string{}, map[string]int{}
		for _, d := range decls {
			for _, name := range d.Bindings {
				if _, ok := names[name]; !ok {
					names[name] = d.Specifier
				}
			}
			signatures[d.Specifier+"\x00"+strings.Join(d.Bindings, "\x00")]++
		}
		return names, signatures
	}
	baseNames, baseSignatures := bound(base)
	headNames, headSignatures := bound(head)
	for name, spec := range baseNames {
		if headSpec, ok := headNames[name]; !ok || headSpec != spec {
			bindings[name] = true
		}
	}
	for name := range headNames {
		if _, ok := baseNames[name]; !ok {
			bindings[name] = true
		}
	}
	return !maps.Equal(baseSignatures, headSignatures)
}

// importLines returns the sorted, merged line ranges of lead's import
// declarations and import block, and adds to bindings the names bound by each
// declaration that edited intersects.
func importLines(lead parser.PageLeadInfo, edited []git.LineRange, bindings map[string]bool) []git.LineRange {
	var ranges []git.LineRange
	if lead.ImportBlock.Start > 0 {
		ranges = append(ranges, lead.ImportBlock)
	}
	for _, d := range lead.Imports {
		ranges = append(ranges, git.LineRange{Start: d.StartLine, End: d.EndLine})
		for _, r := range edited {
			if r.Start <= d.EndLine && r.End >= d.StartLine {
				for _, name := range d.Bindings {
					bindings[name] = true
				}
				break
			}
		}
	}
	slices.SortFunc(ranges, func(a, b git.LineRange) int { return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(a.End, b.End)) })
	merged := []git.LineRange{}
	for _, r := range ranges {
		if n := len(merged); n > 0 && r.Start <= merged[n-1].End+1 {
			merged[n-1].End = max(merged[n-1].End, r.End)
			continue
		}
		merged = append(merged, r)
	}
	return merged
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

// agentContextEvidence prepares the collected evidence for the agent context
// document, which the GitHub Actions output is built from too.
func agentContextEvidence(in agentContextInput) (report.AgentContextInput, error) {
	contentDir := "."
	if rel, err := filepath.Rel(in.review.Root, in.cfg.ContentDir); err == nil && filepath.IsLocal(rel) {
		contentDir = filepath.ToSlash(rel)
	}
	review, err := agentReview(in)
	if err != nil {
		return report.AgentContextInput{}, err
	}
	// The effective selection, normalised as review.json's config echoes it
	// (#103). The selector was built from the same call, so it cannot fail.
	effective, err := in.cfg.Selection()
	if err != nil {
		return report.AgentContextInput{}, err
	}
	selection := report.AgentSelection{
		ContentDir: contentDir, Profile: in.cfg.ResolvedProfile.Name,
		ContentExtensions: effective.ContentExtensions, ExcludePaths: effective.ExcludePaths,
		ExcludeDirs: effective.ExcludeDirs, ExcludePatterns: effective.ExcludePatterns,
		NoDefaultExcludes: effective.NoDefaultExcludes,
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
	return report.AgentContextInput{
		Results: in.results, Config: in.cfg, Review: review, Selection: selection,
		Comparison: in.comparison, SnippetImpact: in.impact, SnippetSkipped: skipped,
		SupportingFileChanged: supportingFileChanged(in.cfg, in.review.Root, in.candidates),
	}, nil
}
