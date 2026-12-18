package analyzer

import (
	"path/filepath"
	"testing"

	"github.com/noemaforge/rustydocs/internal/config"
)

func TestReviewSupportCandidate(t *testing.T) {
	root := t.TempDir()
	configure := func(profile, reusablesDir string) *config.Config {
		t.Helper()
		cfg := config.DefaultConfig()
		cfg.ContentDir = filepath.Join(root, "docs")
		cfg.ProjectRoot = root
		cfg.Profile = profile
		if reusablesDir != "" {
			cfg.Reusables.Dir = filepath.Join(root, reusablesDir)
		}
		if err := cfg.ApplyProfile(); err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	for _, tc := range []struct {
		profile, dir, path string
		want               bool
	}{
		{"markdown", "", "snippets/setup.md", false},
		{"mintlify", "", "snippets/setup.mdx", true},
		{"mintlify", "", "docs/guide.md", true},
		{"mintlify", "", "main.go", false},
		{"mintlify", "", "snippets/button.jsx", false},
		{"starlight", "", "src/partials/note.mdoc", true},
		{"hugo", "", "layouts/shortcodes/note.html", true},
		{"hugo", "", "themes/base/layouts/partials/x.html", true},
		{"hugo", "", "data/versions.yaml", true},
		{"hugo", "", "content/page.mdx", false},
		{"hugo", "", "main.go", false},
		{"hugo", "", "layouts", false},
		{"hugo", "shared", "shared/intro.md", true},
	} {
		cfg := configure(tc.profile, tc.dir)
		if got := ReviewSupportCandidate(cfg, filepath.Join(root, filepath.FromSlash(tc.path))); got != tc.want {
			t.Errorf("%s %s: got %v, want %v", tc.profile, tc.path, got, tc.want)
		}
	}
	// Without a project root the hugo directories cannot be located.
	cfg := configure("hugo", "")
	cfg.ProjectRoot = ""
	if ReviewSupportCandidate(cfg, filepath.Join(root, "layouts", "shortcodes", "note.html")) {
		t.Error("hugo candidate without a project root")
	}
}
