package analyzer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/noemaforge/rustydocs/internal/config"
)

func TestReviewSelectionAndExclusions(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.ContentDir = root
	cfg.Profile = "starlight"
	cfg.ExcludeDirs = []string{"private"}
	cfg.ExcludePatterns = []string{"drafts/**"}
	if err := cfg.ApplyProfile(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"guide.mdoc", true}, {"x/guide.mdx", true}, {"private/x.md", false},
		{"drafts/deleted.md", false}, {"node_modules/x.md", false}, {"image.png", false}, {"../escape.md", false},
	} {
		if got := ReviewFileIncluded(cfg, filepath.Join(root, tc.path)); got != tc.want {
			t.Errorf("%s: got %v", tc.path, got)
		}
	}
	for _, p := range []string{"one.md", "two.md"} {
		if err := os.WriteFile(filepath.Join(root, p), []byte("# One\nbody\n\n## Two\nbody\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	res, err := AnalyzeSelected(cfg, []string{filepath.Join(root, "one.md")})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 1 || res.Files[0].RelativePath != "one.md" || len(res.Files[0].Sections) != 2 {
		t.Fatalf("unexpected selection: %+v", res.Files)
	}
	res, err = AnalyzeSelected(cfg, nil)
	if err != nil || len(res.Files) != 0 {
		t.Fatalf("empty selection: %+v %v", res, err)
	}
}

func TestReviewMissingContentDirectory(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.ContentDir = filepath.Join(t.TempDir(), "deleted")
	if _, err := AnalyzeSelected(cfg, nil); err != nil {
		t.Fatal(err)
	}
}
