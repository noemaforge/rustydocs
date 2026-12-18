package analyzer

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/noemaforge/rustydocs/internal/config"
	"github.com/noemaforge/rustydocs/internal/git"
)

// reviewDecision is what one configuration's selection did with one review
// candidate. The values follow the content walk's order of decisions.
type reviewDecision int

const (
	// reviewOutside: not under the content directory, or not a file the
	// extension allowlist accepts. Not an exclusion, so it is counted nowhere.
	reviewOutside reviewDecision = iota
	// reviewDirExcluded: an ancestor directory is pruned, by exclude_dirs or
	// by a default exclusion. The walk never visits such a file, so it lands
	// in no file counter; the directory counters describe the walked tree.
	reviewDirExcluded
	// reviewPathExcluded: exclude_paths names the file exactly.
	reviewPathExcluded
	// reviewPatternExcluded: exclude_patterns, or an exclude_dirs entry that
	// matches the file's own path, dropped it (shouldExclude).
	reviewPatternExcluded
	// reviewIncluded: the file is selected for analysis.
	reviewIncluded
)

// ReviewSelector applies one configuration's file selection to the candidates
// of a pull-request review, deciding in the content walk's order — ancestor
// directories top-down (exclude_dirs, then the default exclusions, at each
// level), then exclude_paths, then exclude_patterns — so a candidate is
// attributed to the same rule a full scan would attribute it to (#103).
//
// The review walk only counts files that are already selected, so the
// changed files the selection dropped would otherwise vanish from coverage.
// Select counts them instead, one per review candidate, deletions included:
// exclude_paths into FilesPathExcluded and exclude_patterns into
// FilesExcluded, exactly as the walk counts a visited file. A candidate under
// a pruned directory is counted in no file counter, as in a full scan.
//
// It also remembers which exclude_paths entries named a candidate, so that an
// entry naming a page the pull request deleted or renamed away — which the
// walk of the head tree cannot visit — is not reported as unmatched.
//
// The exclude_paths set is normalised once from Config.Selection. A selector
// is not safe for concurrent use.
type ReviewSelector struct {
	cfg    *config.Config
	base   string
	extSet map[string]struct{}
	// exact maps each normalised exclude_paths entry to whether it has named
	// a candidate.
	exact map[string]bool

	pathExcluded, patternExcluded int
}

// NewReviewSelector prepares cfg's selection for review candidates. Call it
// after ApplyProfile, which settles the content extensions. The only error is
// an invalid exclude_paths entry or an unresolvable content directory.
func NewReviewSelector(cfg *config.Config) (*ReviewSelector, error) {
	sel, err := cfg.Selection()
	if err != nil {
		return nil, err
	}
	base, err := filepath.Abs(cfg.ContentDir)
	if err != nil {
		return nil, err
	}
	return &ReviewSelector{
		cfg:    cfg,
		base:   base,
		extSet: contentExtensionSet(sel.ContentExtensions),
		exact:  exactPathSet(sel.ExcludePaths),
	}, nil
}

// exactPathSet turns a normalised exclude_paths list into a set whose values
// record whether the entry matched something; every value starts false.
func exactPathSet(paths []string) map[string]bool {
	set := make(map[string]bool, len(paths))
	for _, p := range paths {
		set[p] = false
	}
	return set
}

// Select decides whether a review candidate is analyzed, and records the
// decision in the selector's coverage counts and matched entries.
func (s *ReviewSelector) Select(filePath string) bool {
	switch s.decide(filePath, true) {
	case reviewIncluded:
		return true
	case reviewPathExcluded:
		s.pathExcluded++
	case reviewPatternExcluded:
		s.patternExcluded++
	}
	return false
}

// Note marks the exclude_paths entry naming filePath, if any, as matched
// without counting a file: it is for the other side of a rename, a path the
// review lists but does not select on.
func (s *ReviewSelector) Note(filePath string) {
	s.decide(filePath, true)
}

// NoteOmitted marks the exclude_paths entries naming a symlink the pinned
// snapshot under root left out (#103). A full scan visits a symlink as a
// file, so its entry matches there; the snapshot walk never sees it, and
// without this the entry would be reported unmatched in review only. A
// submodule is a directory, which no entry can match, so it is not marked.
func (s *ReviewSelector) NoteOmitted(root string, entries []git.OmittedEntry) {
	for _, e := range entries {
		if e.Symlink {
			s.Note(filepath.Join(root, filepath.FromSlash(e.Path)))
		}
	}
}

// Included reports whether a candidate is analyzed, recording nothing.
func (s *ReviewSelector) Included(filePath string) bool {
	return s.decide(filePath, false) == reviewIncluded
}

// ApplyTo adds the counts Select recorded to r's coverage and drops from
// r.UnmatchedExcludePaths every entry that named a candidate.
func (s *ReviewSelector) ApplyTo(r *Results) {
	r.filesPathExcluded += s.pathExcluded
	r.filesExcluded += s.patternExcluded
	r.unmatchedExcludePaths = slices.DeleteFunc(r.unmatchedExcludePaths, func(p string) bool {
		return s.exact[p]
	})
	if len(r.unmatchedExcludePaths) == 0 {
		r.unmatchedExcludePaths = nil
	}
}

// decide classifies one candidate. With mark set, an exclude_paths entry that
// reaches the exact-path stage is marked matched whatever the file's
// extension, as the walk marks any visited file.
func (s *ReviewSelector) decide(filePath string, mark bool) reviewDecision {
	abs, err := filepath.Abs(filePath)
	if err != nil {
		return reviewOutside
	}
	// Lexical containment only: filepath.IsLocal would also reject a
	// Windows reserved name such as "con.md", which a tree can still hold.
	rel, err := filepath.Rel(s.base, abs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return reviewOutside
	}
	slashRel := filepath.ToSlash(rel)
	parts := strings.Split(slashRel, "/")
	dir := s.base
	for i, part := range parts[:len(parts)-1] {
		dir = filepath.Join(dir, part)
		if matchesExcludeDirs(strings.Join(parts[:i+1], "/"), s.cfg.ExcludeDirs) {
			return reviewDirExcluded
		}
		if !s.cfg.NoDefaultExcludes && isDefaultExcludedDir(dir, part) {
			return reviewDirExcluded
		}
	}
	_, named := s.exact[slashRel]
	if named && mark {
		s.exact[slashRel] = true
	}
	switch {
	case !isContentFile(abs, s.extSet):
		return reviewOutside
	case named:
		return reviewPathExcluded
	case shouldExclude(abs, s.cfg, s.base):
		return reviewPatternExcluded
	}
	return reviewIncluded
}

// ReviewFileIncluded applies cfg's selection rules to one candidate, including
// a deleted path. It builds a selector per call; a caller deciding many
// candidates should use NewReviewSelector. An invalid exclude_paths list
// selects nothing.
func ReviewFileIncluded(cfg *config.Config, filePath string) bool {
	s, err := NewReviewSelector(cfg)
	if err != nil {
		return false
	}
	return s.Included(filePath)
}
