package analyzer

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/config"
	"github.com/noemaforge/rustydocs/internal/git"
	"github.com/noemaforge/rustydocs/internal/testutil"
)

// indexRepo builds the #103 verification tree under prefix ("" for the
// repository root): three pages that share the base name index.mdx, plus a
// nested page, a dot-directory page and an image.
func indexRepo(t *testing.T, prefix string, when time.Time) *testutil.Repo {
	t.Helper()
	repo := testutil.NewRepo(t)
	page := "# Page\nbody\n"
	files := map[string]string{}
	for _, rel := range []string{
		"index.mdx", "guides/index.mdx", "api/index.mdx",
		"archive/intro.mdx", "archive/old/intro.mdx", ".hidden/index.mdx",
	} {
		files[prefix+rel] = page
	}
	files[prefix+"logo.png"] = "png"
	repo.Commit(when, "docs", files)
	return repo
}

func analyzeExcluding(t *testing.T, contentDir string, mutate func(*config.Config)) *Results {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.ContentDir = contentDir
	cfg.Profile = "mintlify"
	if mutate != nil {
		mutate(cfg)
	}
	res, err := Analyze(cfg)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	return res
}

// TestAnalyze_ExcludePathsRootIndexOnly is the issue's verification case:
// excluding index.mdx drops the root page and keeps every nested index.mdx.
func TestAnalyze_ExcludePathsRootIndexOnly(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	pinNow(t, now)
	repo := indexRepo(t, "", now.AddDate(0, 0, -10))

	res := analyzeExcluding(t, repo.Dir, func(c *config.Config) { c.ExcludePaths = []string{"index.mdx"} })
	want := []string{"api/index.mdx", "archive/intro.mdx", "archive/old/intro.mdx", "guides/index.mdx"}
	if got := paths(res); !reflect.DeepEqual(got, want) {
		t.Errorf("analyzed = %v, want %v", got, want)
	}
	if res.FilesPathExcluded() != 1 || res.FilesExcluded() != 0 {
		t.Errorf("FilesPathExcluded = %d, FilesExcluded = %d; want 1 and 0 (distinct counters)",
			res.FilesPathExcluded(), res.FilesExcluded())
	}
	if got := res.UnmatchedExcludePaths(); len(got) != 0 {
		t.Errorf("UnmatchedExcludePaths = %v, want none", got)
	}
}

func TestAnalyze_ExcludePathsSelection(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	pinNow(t, now)
	repo := indexRepo(t, "", now.AddDate(0, 0, -10))

	tests := []struct {
		name      string
		paths     []string
		noDefault bool
		patterns  []string
		want      []string
		excluded  int
		// patternExcluded is FilesExcluded: what exclude_patterns dropped
		// that exclude_paths did not name first.
		patternExcluded int
		unmatched       []string
	}{
		{
			name:     "nested path, not its base name",
			paths:    []string{"archive/intro.mdx"},
			want:     []string{"api/index.mdx", "archive/old/intro.mdx", "guides/index.mdx", "index.mdx"},
			excluded: 1,
		},
		{
			name:     "windows separators and duplicates",
			paths:    []string{`guides\index.mdx`, "./guides/index.mdx", "guides/index.mdx", `api\index.mdx`},
			want:     []string{"archive/intro.mdx", "archive/old/intro.mdx", "index.mdx"},
			excluded: 2,
		},
		{
			name:      "case-sensitive, no globbing, a directory is not a file",
			paths:     []string{"Index.mdx", "*.mdx", "archive", "missing.mdx"},
			want:      []string{"api/index.mdx", "archive/intro.mdx", "archive/old/intro.mdx", "guides/index.mdx", "index.mdx"},
			unmatched: []string{"*.mdx", "Index.mdx", "archive", "missing.mdx"},
		},
		{
			name:      "a file under a pruned directory is never visited",
			paths:     []string{".hidden/index.mdx"},
			want:      []string{"api/index.mdx", "archive/intro.mdx", "archive/old/intro.mdx", "guides/index.mdx", "index.mdx"},
			unmatched: []string{".hidden/index.mdx"},
		},
		{
			name:      "still applies under no_default_excludes",
			paths:     []string{"index.mdx", ".hidden/index.mdx"},
			noDefault: true,
			want:      []string{"api/index.mdx", "archive/intro.mdx", "archive/old/intro.mdx", "guides/index.mdx"},
			excluded:  2,
		},
		{
			// The exact path wins the attribution; the pattern still drops
			// what it matched before (backward compatible).
			name:            "alongside exclude_patterns",
			paths:           []string{"index.mdx"},
			patterns:        []string{"index.mdx"},
			want:            []string{"archive/intro.mdx", "archive/old/intro.mdx"},
			excluded:        1,
			patternExcluded: 2, // guides/index.mdx and api/index.mdx, by base name
		},
		{
			// A non-content file still counts as matched, but is not a
			// content exclusion.
			name:  "non-content file",
			paths: []string{"logo.png"},
			want:  []string{"api/index.mdx", "archive/intro.mdx", "archive/old/intro.mdx", "guides/index.mdx", "index.mdx"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := analyzeExcluding(t, repo.Dir, func(c *config.Config) {
				c.ExcludePaths = tt.paths
				c.NoDefaultExcludes = tt.noDefault
				c.ExcludePatterns = tt.patterns
			})
			if got := paths(res); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("analyzed = %v, want %v", got, tt.want)
			}
			if res.FilesPathExcluded() != tt.excluded {
				t.Errorf("FilesPathExcluded = %d, want %d", res.FilesPathExcluded(), tt.excluded)
			}
			if res.FilesExcluded() != tt.patternExcluded {
				t.Errorf("FilesExcluded = %d, want %d", res.FilesExcluded(), tt.patternExcluded)
			}
			if got := res.UnmatchedExcludePaths(); !reflect.DeepEqual(got, tt.unmatched) &&
				(len(got) != 0 || len(tt.unmatched) != 0) {
				t.Errorf("UnmatchedExcludePaths = %q, want %q", got, tt.unmatched)
			}
		})
	}
}

// TestAnalyze_ExcludePathsNonRootContentDir: entries are relative to the
// content directory, not to the repository root.
func TestAnalyze_ExcludePathsNonRootContentDir(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	pinNow(t, now)
	repo := indexRepo(t, "site/docs/", now.AddDate(0, 0, -10))

	res := analyzeExcluding(t, repo.Path("site/docs"), func(c *config.Config) {
		c.ExcludePaths = []string{"index.mdx", "site/docs/guides/index.mdx"}
	})
	want := []string{"api/index.mdx", "archive/intro.mdx", "archive/old/intro.mdx", "guides/index.mdx"}
	if got := paths(res); !reflect.DeepEqual(got, want) {
		t.Errorf("analyzed = %v, want %v", got, want)
	}
	if got := res.UnmatchedExcludePaths(); !reflect.DeepEqual(got, []string{"site/docs/guides/index.mdx"}) {
		t.Errorf("UnmatchedExcludePaths = %q, want the repository-relative spelling", got)
	}
}

func TestAnalyze_ExcludePathsInvalid(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.ContentDir = t.TempDir()
	cfg.ExcludePaths = []string{"../outside.md"}
	_, err := Analyze(cfg)
	if err == nil || !strings.Contains(err.Error(), "exclude_paths[0]") {
		t.Fatalf("Analyze error = %v, want one naming exclude_paths", err)
	}
}

func TestReviewSelection_ExcludePaths(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.ContentDir = root
	cfg.Profile = "mintlify"
	cfg.ExcludeDirs = []string{"private", "own.mdx"}
	cfg.ExcludePatterns = []string{"drafts/**"}
	cfg.ExcludePaths = []string{"index.mdx", `archive\intro.mdx`, "private/x.md", "drafts/a.md",
		"node_modules/x.md", "own.mdx", "logo.png", "renamed/old.mdx", "missing.mdx"}
	if err := cfg.ApplyProfile(); err != nil {
		t.Fatal(err)
	}
	type decision struct {
		path     string
		included bool
		want     reviewDecision
	}
	cases := []decision{
		{"index.mdx", false, reviewPathExcluded},
		{"guides/index.mdx", true, reviewIncluded},
		{"api/index.mdx", true, reviewIncluded},
		{"archive/intro.mdx", false, reviewPathExcluded},
		{"archive/old/intro.mdx", true, reviewIncluded},
		// A directory rule decides first, as in the walk, and counts no file.
		{"private/x.md", false, reviewDirExcluded},
		{"node_modules/x.md", false, reviewDirExcluded},
		// The exact path is checked before the patterns.
		{"drafts/a.md", false, reviewPathExcluded},
		{"drafts/b.md", false, reviewPatternExcluded},
		// A file whose own name is an exclude_dirs entry is not under a
		// pruned directory: the walk visits it and exclude_paths wins.
		{"own.mdx", false, reviewPathExcluded},
		{"x/own.mdx", false, reviewPatternExcluded},
		// Not on the allowlist: no exclusion, but the entry matched.
		{"logo.png", false, reviewOutside},
		{"../escape.md", false, reviewOutside},
	}
	s, err := NewReviewSelector(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		p := filepath.Join(root, filepath.FromSlash(tc.path))
		if got := ReviewFileIncluded(cfg, p); got != tc.included {
			t.Errorf("ReviewFileIncluded(%s) = %v, want %v", tc.path, got, tc.included)
		}
		if got := s.decide(p, false); got != tc.want {
			t.Errorf("decide(%s) = %v, want %v", tc.path, got, tc.want)
		}
		if got := s.Select(p); got != tc.included {
			t.Errorf("Select(%s) = %v, want %v", tc.path, got, tc.included)
		}
	}
	s.Note(filepath.Join(root, "renamed", "old.mdx"))

	// The selector's counts and matched entries reach the results. The walk
	// left every entry it could not visit unmatched; ApplyTo keeps only the
	// ones no candidate named.
	r := &Results{filesExcluded: 1, filesPathExcluded: 1, unmatchedExcludePaths: []string{
		"drafts/a.md", "index.mdx", "missing.mdx", "node_modules/x.md", "private/x.md", "renamed/old.mdx",
	}}
	s.ApplyTo(r)
	if r.FilesPathExcluded() != 1+4 || r.FilesExcluded() != 1+2 {
		t.Errorf("FilesPathExcluded = %d, FilesExcluded = %d; want 5 and 3", r.FilesPathExcluded(), r.FilesExcluded())
	}
	// Entries under a pruned directory stay unmatched, as in the walk.
	if want := []string{"missing.mdx", "node_modules/x.md", "private/x.md"}; !reflect.DeepEqual(r.UnmatchedExcludePaths(), want) {
		t.Errorf("UnmatchedExcludePaths = %q, want %q", r.UnmatchedExcludePaths(), want)
	}
	r = &Results{unmatchedExcludePaths: []string{"index.mdx"}}
	s.ApplyTo(r)
	if r.UnmatchedExcludePaths() != nil {
		t.Errorf("UnmatchedExcludePaths = %q, want none", r.UnmatchedExcludePaths())
	}

	// An omitted symlink exclude_paths names could not hide a consumer.
	omitted := []git.OmittedEntry{{Path: "index.mdx", Symlink: true}, {Path: "guides/index.mdx", Symlink: true}}
	if got := ReviewOmittedPaths(cfg, root, omitted); got != 1 {
		t.Errorf("ReviewOmittedPaths = %d, want 1", got)
	}
}

// TestReviewOmittedPaths_ExcludePathsNeverNameASubmodule: exclude_paths
// names files, and a full scan walks into a submodule whatever the list
// says, so an entry spelling a submodule's path must not hide the snapshot's
// omission of it (#103). The same spelling of a symlink does.
func TestReviewOmittedPaths_ExcludePathsNeverNameASubmodule(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.ContentDir = filepath.Join(root, "docs")
	cfg.Profile = "mintlify"
	if err := cfg.ApplyProfile(); err != nil {
		t.Fatal(err)
	}
	submodule := []git.OmittedEntry{{Path: "docs/sub"}}
	symlink := []git.OmittedEntry{{Path: "docs/sub", Symlink: true}}
	if got := ReviewOmittedPaths(cfg, root, submodule); got != 1 {
		t.Fatalf("ReviewOmittedPaths without exclude_paths = %d, want 1", got)
	}
	cfg.ExcludePaths = []string{"sub"}
	if got := ReviewOmittedPaths(cfg, root, submodule); got != 1 {
		t.Errorf("ReviewOmittedPaths(submodule named by exclude_paths) = %d, want 1", got)
	}
	if got := ReviewOmittedPaths(cfg, root, symlink); got != 0 {
		t.Errorf("ReviewOmittedPaths(symlink named by exclude_paths) = %d, want 0", got)
	}
}

// TestReviewSelector_NoteOmitted: an exclude_paths entry naming a symlink the
// pinned snapshot left out counts as matched, as it does in a full scan
// (which visits the symlink as a file), while one naming a submodule, an
// entry under a pruned directory, or nothing stays unmatched (#103).
func TestReviewSelector_NoteOmitted(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.ContentDir = filepath.Join(root, "docs")
	cfg.Profile = "mintlify"
	cfg.ExcludePaths = []string{"link.mdx", "sub", "node_modules/link.mdx", "missing.mdx"}
	if err := cfg.ApplyProfile(); err != nil {
		t.Fatal(err)
	}
	s, err := NewReviewSelector(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s.NoteOmitted(root, []git.OmittedEntry{
		{Path: "docs/link.mdx", Symlink: true},
		{Path: "docs/sub"},
		{Path: "docs/node_modules/link.mdx", Symlink: true},
		{Path: "outside/link.mdx", Symlink: true},
	})
	r := &Results{unmatchedExcludePaths: []string{"link.mdx", "missing.mdx", "node_modules/link.mdx", "sub"}}
	s.ApplyTo(r)
	if want := []string{"missing.mdx", "node_modules/link.mdx", "sub"}; !reflect.DeepEqual(r.UnmatchedExcludePaths(), want) {
		t.Errorf("UnmatchedExcludePaths = %q, want %q", r.UnmatchedExcludePaths(), want)
	}
	if r.FilesPathExcluded() != 0 {
		t.Errorf("FilesPathExcluded = %d, want 0: noting an omitted entry counts no file", r.FilesPathExcluded())
	}
}

// TestAnalyze_ExcludePathsMatchesSymlink pins the full-scan behaviour the
// review mirrors: the walk visits a symlinked page as a file, so an
// exclude_paths entry naming it matches and excludes it.
func TestAnalyze_ExcludePathsMatchesSymlink(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	pinNow(t, now)
	repo := indexRepo(t, "", now.AddDate(0, 0, -10))
	if err := os.Symlink("index.mdx", repo.Path("link.mdx")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	res := analyzeExcluding(t, repo.Dir, func(c *config.Config) {
		c.ExcludePaths = []string{"link.mdx"}
	})
	if got := res.UnmatchedExcludePaths(); len(got) != 0 {
		t.Errorf("UnmatchedExcludePaths = %q, want none", got)
	}
	if res.FilesPathExcluded() != 1 {
		t.Errorf("FilesPathExcluded = %d, want 1", res.FilesPathExcluded())
	}
	if slices.Contains(paths(res), "link.mdx") {
		t.Errorf("analyzed %v, want link.mdx excluded", paths(res))
	}
}

func TestReviewSelection_InvalidExcludePaths(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.ContentDir = t.TempDir()
	cfg.ExcludePaths = []string{"/abs.md"}
	if _, err := NewReviewSelector(cfg); err == nil {
		t.Error("NewReviewSelector accepted an absolute exclude_paths entry")
	}
	if ReviewFileIncluded(cfg, filepath.Join(cfg.ContentDir, "x.md")) {
		t.Error("an invalid exclude_paths list should select nothing")
	}
	// ReviewOmittedPaths trusts no entry of an invalid list.
	if got := ReviewOmittedPaths(cfg, cfg.ContentDir, []git.OmittedEntry{{Path: "abs.md", Symlink: true}}); got != 1 {
		t.Errorf("ReviewOmittedPaths = %d, want 1", got)
	}
}
