package analyzer

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/noemaforge/rustydocs/internal/config"
	"github.com/noemaforge/rustydocs/internal/parser"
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
// the configured reusables directory (the legacy resolver looks nowhere
// else), or the profile's resolver can resolve a capture to it. For the path
// resolver that is any file inside the project root whose extension
// parser.PathTargetExtension accepts under the profile's parser
// capabilities: a capture may name any file exactly, extension included,
// unless the profile restricts explicit extensions (GitBook allows only
// .md), and an extensionless capture also reaches files with a reusable
// extension. The path resolver rejects every candidate outside the root and
// resolves nothing without one. For the hugo resolver it is a path under the
// project root's layouts/, themes/ or data/. A file that a Hugo template
// reads with readFile from anywhere else is only seen when the scan observes
// it.
func ReviewSupportCandidate(cfg *config.Config, filePath string) bool {
	if len(cfg.Reusables.Patterns) == 0 {
		return false
	}
	filePath, err := filepath.Abs(filePath)
	if err != nil {
		return false
	}
	reusablesDir := cfg.Reusables.Dir
	if reusablesDir == "" {
		reusablesDir = cfg.ReusablesDir
	}
	if pathWithin(reusablesDir, filePath) != "" {
		return true
	}
	rel := pathWithin(cfg.ProjectRoot, filePath)
	switch cfg.ResolvedProfile.Resolver {
	case config.ResolverHugo:
		first, _, nested := strings.Cut(rel, string(filepath.Separator))
		return nested && slices.Contains(hugoSupportDirs, first)
	case config.ResolverPath:
		return rel != "" && parser.PathTargetExtension(cfg.ResolvedProfile.ParserCapabilities, cfg.Reusables.Extensions, filepath.Ext(filePath))
	default:
		return false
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
	if rel := localRel(base, path); rel != "" {
		return rel
	}
	// The same directory can be spelled through a symlink on one side only,
	// such as /var and /private/var on macOS.
	resolvedBase, errBase := filepath.EvalSymlinks(base)
	resolvedPath, errPath := resolveExistingPrefix(path)
	if errBase != nil || errPath != nil {
		return ""
	}
	return localRel(resolvedBase, resolvedPath)
}

func localRel(base, path string) string {
	rel, err := filepath.Rel(base, path)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return ""
	}
	return rel
}

// resolveExistingPrefix resolves the symlinks of the longest existing prefix
// of path and appends the rest, so a deleted file still has a physical path.
func resolveExistingPrefix(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return resolved, nil
	}
	parent := filepath.Dir(path)
	if parent == path {
		return "", err
	}
	resolvedParent, err := resolveExistingPrefix(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolvedParent, filepath.Base(path)), nil
}
