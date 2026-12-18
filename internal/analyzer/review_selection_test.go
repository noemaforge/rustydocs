package analyzer

import (
	"path/filepath"
	"testing"

	"github.com/noemaforge/rustydocs/internal/config"
)

func TestReviewExclusionKind(t *testing.T) {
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
		if got := ReviewExclusionKind(cfg, filepath.Join(root, filepath.FromSlash(tc.path))); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.path, got, tc.want)
		}
	}
	// With the default rules off, a vendored path is selected again.
	cfg.NoDefaultExcludes = true
	if got := ReviewExclusionKind(cfg, filepath.Join(root, "docs", "node_modules", "readme.md")); got != "" {
		t.Errorf("no-default-excludes: got %q", got)
	}
}
