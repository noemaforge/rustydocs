package analyzer

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/config"
	"github.com/noemaforge/rustydocs/internal/testutil"
)

func TestReviewSelectionAndExclusions(t *testing.T) {
	repo := testutil.NewRepo(t)
	root := repo.Dir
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
	page := "# One\nbody\n\n## Two\nbody\n\n"
	repo.Commit(time.Now(), "docs", map[string]string{"one.md": page, "two.md": page})
	res, err := AnalyzeSelected(cfg, []string{filepath.Join(root, "one.md")})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 1 || res.Files[0].RelativePath != "one.md" || len(res.Files[0].Sections) != 2 {
		t.Fatalf("unexpected selection: %+v", res.Files)
	}
	if end := res.Files[0].Sections[1].EndLine; end != 6 {
		t.Fatalf("section ended on %d instead of the final blank line 6", end)
	}
	res, err = AnalyzeSelected(cfg, nil)
	if err != nil || len(res.Files) != 0 {
		t.Fatalf("empty selection: %+v %v", res, err)
	}
}

func TestReviewMissingContentDirectory(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.ContentDir = filepath.Join(t.TempDir(), "deleted")
	if _, err := AnalyzeSelected(cfg, nil); err == nil {
		t.Fatal("accepted unknown content directory")
	}
}
