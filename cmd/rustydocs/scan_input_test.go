package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/config"
	"github.com/noemaforge/rustydocs/internal/testutil"
)

// With the output directory inside the content, a second run must not read
// the first run's reports as pages without history.
func TestScanSkipsItsOwnReports(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(time.Now(), "new", map[string]string{"a.md": "# A\n", "guides/stale-docs.md": "# About stale docs\n"})
	impact := config.SnippetImpactMarker + "\n# Snippet impact\n"
	if err := os.MkdirAll("reports", 0750); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		impact string
		status int
	}{{impact, 0}, {impact, 0}, {"# My notes\n", 1}} {
		if err := os.WriteFile("reports/snippet-impact.md", []byte(tt.impact), 0600); err != nil {
			t.Fatal(err)
		}
		run := runGitHub(t, "--content-dir", ".", "--fail-on", "critical")
		if exitStatus(run.err) != tt.status || tt.status == 0 && !strings.Contains(run.stdout, "Files scanned: 2") {
			t.Fatalf("status %d: %v\n%s", exitStatus(run.err), run.err, run.stdout)
		}
	}
}

// A committed report that the configuration excludes is still a match.
func TestScanExcludesItsOwnReport(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(time.Now(), "new", map[string]string{"docs/a.md": "# A\n", "docs/reports/stale-docs.md": "# Report\n"})
	run := runGitHub(t, "--content-dir", "docs", "--output-dir", "docs/reports", "--exclude-paths", "reports/stale-docs.md")
	if run.err != nil || !strings.Contains(run.stdout, "Files scanned: 1") || strings.Contains(run.stderr, "matched no file") {
		t.Fatalf("%v\n%s%s", run.err, run.stdout, run.stderr)
	}
}

func TestScanSymlinkedContentDir(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(time.Now().AddDate(0, 0, -400), "old", map[string]string{
		"site/docs.json":   `{"$schema": "https://mintlify.com/docs.json", "navigation": []}`,
		"site/pages/a.mdx": "# A\n",
		"hugo/hugo.toml":   "title = 'x'\n",
	})
	for link, target := range map[string]string{"link": "site/pages", "hugo/content": "../site/pages"} {
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	absolute, err := filepath.Abs("link")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ dir, profile string }{
		// Only the target has a marker above it.
		{"link", "mintlify"},
		{absolute, "mintlify"},
		// A trailing slash must not hide the link.
		{absolute + string(filepath.Separator), "mintlify"},
		// The link's own parents come first.
		{"hugo/content", "hugo"},
	} {
		run := runGitHub(t, "--content-dir", tt.dir, "--output-dir", t.TempDir(), "--fail-on", "critical")
		if exitStatus(run.err) != exitPolicyFailed || !strings.Contains(run.stdout, "Files scanned: 1") || !strings.Contains(run.stdout, "Profile: "+tt.profile) {
			t.Errorf("%s: %v\n%s%s", tt.dir, run.err, run.stdout, run.stderr)
		}
	}
}

// The link and its target share the directories above both, so a marker that
// cannot be used there is reported once.
func TestScanSymlinkedContentDirWarnsOnce(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(time.Now(), "new", map[string]string{"pages/docs/a.md": "# A\n"})
	if err := os.Symlink("pages/docs", "docs"); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.WriteFile("docs.json", []byte("{}"), 0000); err != nil {
		t.Fatal(err)
	}
	if f, err := os.Open("docs.json"); err == nil {
		_ = f.Close()
		t.Skip("file permissions are not enforced")
	}
	run := runGitHub(t, "--content-dir", "docs", "--output-dir", t.TempDir())
	if got := strings.Count(run.stderr, "candidate root marker"); run.err != nil || got != 1 {
		t.Fatalf("%v: %d warnings\n%s", run.err, got, run.stderr)
	}
}
