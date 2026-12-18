package analyzer

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/config"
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
		unmatched []string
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
			name:     "alongside exclude_patterns",
			paths:    []string{"index.mdx"},
			patterns: []string{"index.mdx"},
			want:     []string{"archive/intro.mdx", "archive/old/intro.mdx"},
			excluded: 1,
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
	cfg.ExcludeDirs = []string{"private"}
	cfg.ExcludePatterns = []string{"drafts/**"}
	cfg.ExcludePaths = []string{"index.mdx", `archive\intro.mdx`, "private/x.md", "drafts/a.md", "node_modules/x.md"}
	if err := cfg.ApplyProfile(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path             string
		included, byPath bool
	}{
		{"index.mdx", false, true},
		{"guides/index.mdx", true, false},
		{"api/index.mdx", true, false},
		{"archive/intro.mdx", false, true},
		{"archive/old/intro.mdx", true, false},
		// A directory rule decides first, as in the walk.
		{"private/x.md", false, false},
		{"node_modules/x.md", false, false},
		// The exact path is checked before the patterns.
		{"drafts/a.md", false, true},
		{"drafts/b.md", false, false},
	} {
		p := filepath.Join(root, filepath.FromSlash(tc.path))
		if got := ReviewFileIncluded(cfg, p); got != tc.included {
			t.Errorf("ReviewFileIncluded(%s) = %v, want %v", tc.path, got, tc.included)
		}
		if got := ReviewFileExcludedByPath(cfg, p); got != tc.byPath {
			t.Errorf("ReviewFileExcludedByPath(%s) = %v, want %v", tc.path, got, tc.byPath)
		}
	}

	// An omitted tree entry exclude_paths names could not hide a consumer.
	omitted := []string{"index.mdx", "guides/index.mdx"}
	if got := ReviewOmittedPaths(cfg, root, omitted); got != 1 {
		t.Errorf("ReviewOmittedPaths = %d, want 1", got)
	}
}

func TestResultsAddPathExcludedFiles(t *testing.T) {
	var r Results
	r.AddPathExcludedFiles(0)
	r.AddPathExcludedFiles(-1)
	r.AddPathExcludedFiles(2)
	if r.FilesPathExcluded() != 2 {
		t.Errorf("FilesPathExcluded = %d, want 2", r.FilesPathExcluded())
	}
}

func TestExcludePathSetSkipsInvalid(t *testing.T) {
	cfg := config.DefaultConfig()
	if excludePathSet(cfg) != nil {
		t.Error("excludePathSet of an empty list should be nil")
	}
	cfg.ExcludePaths = []string{"/abs.md", "./ok.md"}
	if got := excludePathSet(cfg); !reflect.DeepEqual(got, map[string]bool{"ok.md": true}) {
		t.Errorf("excludePathSet = %v", got)
	}
}
