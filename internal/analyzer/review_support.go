package analyzer

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/noemaforge/rustydocs/internal/config"
)

// hugoSupportDirs are the project-root directories the hugo resolver reads
// supporting files from: shortcode templates and partials under layouts/
// (or a theme's), and the data files a template names with .Site.Data.
var hugoSupportDirs = []string{"layouts", "themes", "data"}

// ReviewSupportCandidate reports whether a changed path could be a supporting
// file under the resolved profile: a file whose content a page can include,
// so a change to it can reach pages the change did not touch. It is lexical
// and conservative. It never claims a path is used; observed consumers come
// from the dependency scan.
//
// A path qualifies when reusable detection is configured and the path is in
// the configured reusables directory, or the resolver can resolve a capture
// to it: an extension in Reusables.Extensions for the path resolver (and the
// legacy name resolver), or a path under the project root's layouts/,
// themes/ or data/ for the hugo resolver. A file that a Hugo template reads
// with readFile from anywhere else is only seen when the scan observes it.
func ReviewSupportCandidate(cfg *config.Config, filePath string) bool {
	if len(cfg.Reusables.Patterns) == 0 {
		return false
	}
	filePath, err := filepath.Abs(filePath)
	if err != nil {
		return false
	}
	if pathWithin(cfg.Reusables.Dir, filePath) != "" {
		return true
	}
	switch cfg.ResolvedProfile.Resolver {
	case config.ResolverHugo:
		rel := pathWithin(cfg.ProjectRoot, filePath)
		first, _, nested := strings.Cut(rel, string(filepath.Separator))
		return nested && slices.Contains(hugoSupportDirs, first)
	default:
		return slices.Contains(cfg.Reusables.Extensions, filepath.Ext(filePath))
	}
}

// pathWithin returns path relative to dir when path is strictly inside dir, or
// "" when dir is empty or path is not below it.
func pathWithin(dir, path string) string {
	if dir == "" {
		return ""
	}
	base, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(base, path)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return ""
	}
	return rel
}
