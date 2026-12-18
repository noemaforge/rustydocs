package analyzer

import (
	"os"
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
		// A file with a reusable extension may be included from anywhere in
		// the root.
		{"mintlify", "", "docs/guide.md", true},
		{"mintlify", "", "docs/shared/intro.mdx", true},
		// Under the conventional snippet directories any extension a capture
		// may name counts: <Snippet file="table.html" /> resolves there.
		{"mintlify", "", "snippets/table.html", true},
		{"mintlify", "", "_snippets/button.jsx", true},
		{"mintlify", "", "snippets/nested/LICENSE", true},
		// Elsewhere only plausible include targets count, so a code-only
		// change is not a possible snippet even with the root at the
		// repository root.
		{"mintlify", "", "main.go", false},
		{"mintlify", "", "cmd/tool/main.go", false},
		{"mintlify", "", "docs/table.html", false},
		{"mintlify", "", "LICENSE", false},
		{"mintlify", "", "docs/snippets/table.html", false},
		{"mintlify", "", "snippets", false},
		{"mintlify", "", "Snippets/table.html", false},
		{"mintlify", "", "docs/guide.MDX", false},
		// GitBook resolves captures against the page only, so it has no
		// snippet directories, and its only reusable extension is .md.
		{"gitbook", "", "includes/shared.md", true},
		{"gitbook", "", "snippets/shared.md", true},
		{"gitbook", "", "includes/shared", false},
		{"gitbook", "", "snippets/table.html", false},
		{"gitbook", "", "includes/table.html", false},
		{"gitbook", "", "includes/shared.MD", false},
		{"docusaurus", "", "docs/_partial.mdx", true},
		{"docusaurus", "", "snippets/table.html", false},
		{"starlight", "", "snippets/table.html", true},
		{"starlight", "", "src/components/Card.astro", false},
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

// The path resolver rejects every candidate outside the project root and
// resolves nothing without one, so a changed file there cannot be included.
func TestReviewSupportCandidateOutsideProjectRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0750); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.ContentDir = filepath.Join(root, "docs")
	cfg.ProjectRoot = filepath.Join(root, "docs")
	cfg.Profile = "mintlify"
	if err := cfg.ApplyProfile(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"docs/snippets/note.mdx", true},
		{"docs/snippets/table.html", true},
		{"docs/guide.md", true},
		{"docs/main.go", false},
		{"snippets/table.html", false},
		{"README.md", false},
		{"archive/old.mdx", false},
		{"docs/../README.mdx", false},
		{"docs", false},
	} {
		if got := ReviewSupportCandidate(cfg, filepath.Join(root, filepath.FromSlash(tc.path))); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.path, got, tc.want)
		}
	}
	noRoot := *cfg
	noRoot.ProjectRoot = ""
	if ReviewSupportCandidate(&noRoot, filepath.Join(root, "docs", "snippets", "note.mdx")) {
		t.Error("path candidate without a project root")
	}
	// A configured reusables directory outside the root still counts: the
	// legacy resolver looks there whatever the profile.
	legacy := noRoot
	legacy.Reusables.Dir = filepath.Join(root, "shared")
	if !ReviewSupportCandidate(&legacy, filepath.Join(root, "shared", "intro.md")) {
		t.Error("reusables directory candidate rejected")
	}
	// The legacy field is the fallback when Reusables.Dir is unset.
	legacy.Reusables.Dir, legacy.ReusablesDir = "", filepath.Join(root, "shared")
	if !ReviewSupportCandidate(&legacy, filepath.Join(root, "shared", "intro.md")) {
		t.Error("legacy reusables_dir candidate rejected")
	}
	// Without a path or hugo resolver only the reusables directory resolves.
	none := *cfg
	none.ResolvedProfile.Resolver = config.ResolverNone
	if ReviewSupportCandidate(&none, filepath.Join(root, "docs", "snippets", "note.mdx")) {
		t.Error("candidate under a resolver that resolves nothing")
	}
}

// A root and a changed path can name the same directory through a symlink
// on one side only, as /var and /private/var do on macOS, including a path
// that no longer exists because the change deleted it.
func TestReviewSupportCandidateSymlinkedRoot(t *testing.T) {
	physical := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(physical, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(physical, "snippets"), 0750); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.ContentDir = physical
	cfg.ProjectRoot = link
	cfg.Profile = "mintlify"
	if err := cfg.ApplyProfile(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		filepath.Join(physical, "snippets", "deleted.mdx"),
		filepath.Join(physical, "gone", "deeper", "deleted.mdx"),
	} {
		if !ReviewSupportCandidate(cfg, path) {
			t.Errorf("%s rejected through a symlinked root", path)
		}
	}
	if ReviewSupportCandidate(cfg, filepath.Join(filepath.Dir(physical), "outside.mdx")) {
		t.Error("path outside the symlinked root accepted")
	}
}
