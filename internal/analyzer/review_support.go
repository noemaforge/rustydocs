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
// else), or it is a plausible include target of the profile's resolver.
//
// For the path resolver that is a file inside the project root (the resolver
// rejects every candidate outside it and resolves nothing without one) that
// either has one of the reusable extensions, anywhere in the root, or lies
// under a directory the resolver searches for bare captures by convention
// (parser.SnippetDirNames: <root>/snippets/ and <root>/_snippets/ for
// Mintlify and Starlight, none for GitBook and Docusaurus, which resolve
// against the page) with any extension parser.PathTargetExtension accepts
// under the profile's parser capabilities. The rule is deliberately narrower
// than resolution: a capture may name any file in the root exactly, so
// counting every file would make every code-only change a possible snippet
// once the project root is the repository root. An explicit include of a
// non-content file outside the snippet directories, such as
// <Snippet file="main.go" />, is therefore not anticipated; the dependency
// scan still observes it when the file has consumers.
//
// For the hugo resolver it is a path under the project root's layouts/,
// themes/ or data/. A file that a Hugo template reads with readFile from
// anywhere else is only seen when the scan observes it.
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
		if rel == "" {
			return false
		}
		ext := filepath.Ext(filePath)
		if slices.Contains(cfg.Reusables.Extensions, ext) {
			return true
		}
		caps := cfg.ResolvedProfile.ParserCapabilities
		first, _, nested := strings.Cut(rel, string(filepath.Separator))
		return nested && slices.Contains(parser.SnippetDirNames(caps), first) &&
			parser.PathTargetExtension(caps, cfg.Reusables.Extensions, ext)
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
