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
// empty one, an absolute or volume-qualified one ("/docs/x.md", "C:\x.md",
// "\\server\share\x.md"), one that escapes the content directory once cleaned
// ("../x.md"), one naming the content directory itself ("."), and one ending in
// a separator — that names a directory, which is exclude_dirs' job.
func NormalizeExcludePath(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", errors.New("is empty")
	}
	p := strings.ReplaceAll(raw, `\`, "/")
	if strings.HasPrefix(p, "/") || hasVolumePrefix(p) {
		return "", errors.New("is absolute; entries are paths relative to the content directory")
	}
	if strings.HasSuffix(p, "/") {
		return "", errors.New("ends with a separator and so names a directory; " +
			"exclude_paths names files (use exclude_dirs or exclude_patterns for a directory)")
	}
	p = path.Clean(p)
	switch {
	case p == ".":
		return "", errors.New("names the content directory itself, not a file")
	case p == ".." || strings.HasPrefix(p, "../"):
		return "", errors.New("escapes the content directory")
	}
	return p, nil
}

// hasVolumePrefix reports whether a forward-slash path starts with a Windows
// drive letter ("C:/x", or the drive-relative "C:x"). It is checked on every OS
// so that a Windows-written configuration is rejected the same way everywhere.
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
// trimming the space around each entry and dropping empty ones (as
// --exclude-dirs does), and validates each with NormalizeExcludePath. An
// invalid entry is an error naming the flag. The entries are returned
// normalised but in their original order; NormalizeExcludePaths later merges
// them with the configuration file's list.
//
// A path containing a comma cannot be given on the command line; put it in
// the configuration file's "exclude_paths" instead.
func ParseExcludePathsFlag(value string) ([]string, error) {
	var out []string
	for _, entry := range strings.Split(value, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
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
