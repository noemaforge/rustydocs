package analyzer

import (
	"path/filepath"
	"testing"

	"github.com/noemaforge/rustydocs/internal/config"
)

// kindOf names the rule a fresh selector applies to path, recording nothing.
func kindOf(t *testing.T, cfg *config.Config, path string) string {
	t.Helper()
	s, err := NewReviewSelector(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, kind := s.classify(path, false)
	return kind
}

func TestReviewSelector_ExclusionKind(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.ContentDir = filepath.Join(root, "docs")
	cfg.Profile = "markdown"
	cfg.ExcludeDirs = []string{"private"}
	cfg.ExcludePatterns = []string{"drafts/**", "*.draft.md"}
	cfg.ExcludePaths = []string{"index.md", "drafts/named.md", "private/named.md", "logo.png"}
	if err := cfg.ApplyProfile(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, want string }{
		{"docs/guide.md", ""},
		{"main.go", ExclusionOutsideContentDir},
		{"docs", ExclusionOutsideContentDir},
		{"docs/image.png", ExclusionExtension},
		{"docs/page.mdx", ExclusionExtension},
		{"docs/drafts/plan.md", ExclusionPatterns},
		{"docs/idea.draft.md", ExclusionPatterns},
		{"docs/guides/private/x.md", ExclusionDirs},
		{"docs/node_modules/pkg/readme.md", ExclusionDefault},
		{"docs/.vitepress/notes.md", ExclusionDefault},
		// exclude_paths names the root page only, and is tried after the
		// directory rules and the extension, and before the patterns, in the
		// content walk's order (#103).
		{"docs/index.md", ExclusionPaths},
		{"docs/guides/index.md", ""},
		{"docs/drafts/named.md", ExclusionPaths},
		{"docs/private/named.md", ExclusionDirs},
		{"docs/logo.png", ExclusionExtension},
		// A directory rule decides before the extension, as the walk prunes
		// a directory before it looks at the files inside.
		{"docs/node_modules/logo.png", ExclusionDefault},
	} {
		if got := kindOf(t, cfg, filepath.Join(root, filepath.FromSlash(tc.path))); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.path, got, tc.want)
		}
	}
	// With the default rules off, a vendored path is selected again.
	cfg.NoDefaultExcludes = true
	if got := kindOf(t, cfg, filepath.Join(root, "docs", "node_modules", "readme.md")); got != "" {
		t.Errorf("no-default-excludes: got %q", got)
	}
}

// TestReviewSelector_ClassifyAgreesWithSelect: the exclusion kind and the
// coverage counters come from one decision, so Classify and Select record the
// same counts and the kind is empty exactly when the candidate is selected
// (#104 on top of #103).
func TestReviewSelector_ClassifyAgreesWithSelect(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.ContentDir = root
	cfg.Profile = "mintlify"
	cfg.ExcludeDirs = []string{"private", "own.mdx"}
	cfg.ExcludePatterns = []string{"drafts/**"}
	cfg.ExcludePaths = []string{"index.mdx", "drafts/a.md", "own.mdx"}
	if err := cfg.ApplyProfile(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path string
		want string
		dec  reviewDecision
	}{
		{"index.mdx", ExclusionPaths, reviewPathExcluded},
		{"guides/index.mdx", "", reviewIncluded},
		{"private/x.md", ExclusionDirs, reviewDirExcluded},
		{"node_modules/x.md", ExclusionDefault, reviewDirExcluded},
		{"drafts/a.md", ExclusionPaths, reviewPathExcluded},
		{"drafts/b.md", ExclusionPatterns, reviewPatternExcluded},
		{"own.mdx", ExclusionPaths, reviewPathExcluded},
		// exclude_dirs matching the file's own path is a shouldExclude
		// rejection, counted with the patterns but named exclude_dirs.
		{"x/own.mdx", ExclusionDirs, reviewPatternExcluded},
		{"logo.png", ExclusionExtension, reviewOutside},
		{"../escape.md", ExclusionOutsideContentDir, reviewOutside},
	} {
		p := filepath.Join(root, filepath.FromSlash(tc.path))
		classifier, err := NewReviewSelector(cfg)
		if err != nil {
			t.Fatal(err)
		}
		selector, err := NewReviewSelector(cfg)
		if err != nil {
			t.Fatal(err)
		}
		dec, kind := classifier.classify(p, false)
		if kind != tc.want || dec != tc.dec {
			t.Errorf("classify(%s) = %v, %q; want %v, %q", tc.path, dec, kind, tc.dec, tc.want)
		}
		if got := classifier.Classify(p); got != tc.want {
			t.Errorf("Classify(%s) = %q, want %q", tc.path, got, tc.want)
		}
		if got := selector.Select(p); got != (tc.want == "") {
			t.Errorf("Select(%s) = %v, want %v", tc.path, got, tc.want == "")
		}
		if classifier.pathExcluded != selector.pathExcluded || classifier.patternExcluded != selector.patternExcluded {
			t.Errorf("%s: Classify counted %d/%d, Select %d/%d", tc.path,
				classifier.pathExcluded, classifier.patternExcluded, selector.pathExcluded, selector.patternExcluded)
		}
	}
}
