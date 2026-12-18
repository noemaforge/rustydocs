package config

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
)

// ExcludePathsKey and ExcludePathsFlag are the two spellings of the exact-path
// exclusion list, used to name the source of an invalid entry.
const (
	ExcludePathsKey  = "exclude_paths"
	ExcludePathsFlag = "--exclude-paths"
)

// NormalizeExcludePath canonicalises one exclude_paths entry into the form the
// content walk compares against: a clean, forward-slash path relative to the
// content directory (#103).
//
// The rules are the same on every operating system, so one configuration file
// selects the same files on Linux, macOS and Windows:
//
//   - Surrounding whitespace is trimmed, in the configuration file and on the
//     command line alike, so " index.mdx" is "index.mdx". Interior spaces are
//     kept. The price is that a file whose name begins or ends with whitespace
//     cannot be named.
//   - A backslash is a path separator, always. A Windows-written
//     "archive\intro.mdx" is "archive/intro.mdx" everywhere. The price is that
//     a POSIX file whose name contains a literal backslash cannot be named.
//   - The path is cleaned lexically: "./index.mdx" is "index.mdx" and
//     "a/../b.md" is "b.md". Nothing is resolved against the filesystem, and
//     symlinks are not followed.
//   - Matching is exact and case-sensitive, never by base name and never as a
//     glob: "index.mdx" names the root page only, and "*.mdx" names a file
//     called "*.mdx".
//
// It rejects an entry that cannot name a file under the content directory: an
// empty one; an absolute or volume-qualified one ("/docs/x.md", "C:\x.md",
// "\\server\share\x.md", and the Windows drive-relative "C:x.md" — so a
// POSIX file literally named "a:notes.md" at the content root cannot be named
// either, on any OS); one that escapes the content directory once cleaned
// ("../x.md"); one naming the content directory itself ("."); one that only
// cleaning turns into a rejected form ("./C:x.md", "./ x.md"), so that the
// result is always a fixed point; and one that names a directory — a trailing separator ("guides/") or a final "." or ".."
// segment ("guides/.", "guides/x/..") — which is exclude_dirs' job.
func NormalizeExcludePath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", errors.New("is empty")
	}
	p = strings.ReplaceAll(p, `\`, "/")
	if strings.HasPrefix(p, "/") || hasVolumePrefix(p) {
		return "", errors.New("is absolute; entries are paths relative to the content directory")
	}
	last := p[strings.LastIndex(p, "/")+1:]
	cleaned := path.Clean(p)
	switch {
	case cleaned == ".":
		return "", errors.New("names the content directory itself, not a file")
	case cleaned == ".." || strings.HasPrefix(cleaned, "../"):
		return "", errors.New("escapes the content directory")
	case last == "" || last == "." || last == "..":
		return "", errors.New("names a directory; " +
			"exclude_paths names files (use exclude_dirs or exclude_patterns for a directory)")
	// Cleaning can expose a form the checks above reject in raw input
	// ("./C:x.md" is "C:x.md", "./ x.md" is " x.md"). Judge the cleaned
	// path too, so every accepted entry normalises to itself.
	case hasVolumePrefix(cleaned):
		return "", errors.New("is absolute; entries are paths relative to the content directory")
	case cleaned != strings.TrimSpace(cleaned):
		return "", errors.New("begins with whitespace once cleaned; " +
			"surrounding whitespace is trimmed, so such a name cannot be given")
	}
	return cleaned, nil
}

// hasVolumePrefix reports whether a forward-slash path starts with a Windows
// drive letter ("C:/x", or the drive-relative "C:x"). It is checked on every OS
// so that a Windows-written configuration is rejected the same way everywhere;
// on Linux and macOS that also rejects a root-level file literally named like
// "a:notes.md", deliberately, so the same entry never means two things.
func hasVolumePrefix(p string) bool {
	if len(p) < 2 || p[1] != ':' {
		return false
	}
	c := p[0]
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// NormalizeExcludePaths canonicalises an exclude_paths list with
// NormalizeExcludePath and returns it sorted and de-duplicated: entries that
// normalise to the same path ("index.mdx", "./index.mdx", ".\index.mdx") are
// one exclusion, silently. The result is never nil. The first invalid entry is
// an error naming the "exclude_paths" key.
func NormalizeExcludePaths(raw []string) ([]string, error) {
	return normalizeExcludePaths(ExcludePathsKey, raw)
}

// ParseExcludePathsFlag splits a comma-separated --exclude-paths value,
// dropping blank entries (as --exclude-dirs does), and validates each with
// NormalizeExcludePath, which trims surrounding whitespace exactly as it does
// for a configuration-file entry. An
// invalid entry is an error naming the flag. The entries are returned
// normalised but in their original order; NormalizeExcludePaths later merges
// them with the configuration file's list.
//
// A path containing a comma cannot be given on the command line; put it in
// the configuration file's "exclude_paths" instead.
func ParseExcludePathsFlag(value string) ([]string, error) {
	var out []string
	for _, entry := range strings.Split(value, ",") {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		p, err := NormalizeExcludePath(entry)
		if err != nil {
			return nil, fmt.Errorf("%s: %q %w", ExcludePathsFlag, entry, err)
		}
		out = append(out, p)
	}
	return out, nil
}

func normalizeExcludePaths(source string, raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	for i, entry := range raw {
		p, err := NormalizeExcludePath(entry)
		if err != nil {
			return nil, fmt.Errorf("%s[%d]: %q %w", source, i, entry, err)
		}
		out = append(out, p)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// Selection is a run's effective file selection: which files under the content
// directory are candidates for analysis. Every list is non-nil and, for
// ExcludePaths, normalised, sorted and de-duplicated, so it can be serialised
// as-is; the JSON field names match the scan report's "config" object.
//
// The selection belongs to one configuration. A review run that loads a
// different configuration file from the weekly scan gets that file's
// selection, never the weekly one's.
type Selection struct {
	ContentExtensions []string `json:"content_extensions"`
	ExcludePaths      []string `json:"exclude_paths"`
	ExcludeDirs       []string `json:"exclude_dirs"`
	ExcludePatterns   []string `json:"exclude_patterns"`
	NoDefaultExcludes bool     `json:"no_default_excludes"`
}

// Selection returns the configuration's effective file selection. Call it
// after ApplyProfile, which settles ContentExtensions. The only error is an
// invalid exclude_paths entry.
func (c *Config) Selection() (Selection, error) {
	paths, err := NormalizeExcludePaths(c.ExcludePaths)
	if err != nil {
		return Selection{}, err
	}
	return Selection{
		ContentExtensions: append([]string{}, c.ContentExtensions...),
		ExcludePaths:      paths,
		ExcludeDirs:       append([]string{}, c.ExcludeDirs...),
		ExcludePatterns:   append([]string{}, c.ExcludePatterns...),
		NoDefaultExcludes: c.NoDefaultExcludes,
	}, nil
}
