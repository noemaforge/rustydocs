package main

import (
	"os"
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

func TestScanSymlinkedContentDir(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(time.Now(), "new", map[string]string{"docs/a.md": "# A\n"})
	if err := os.Symlink("docs", "link"); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	run := runGitHub(t, "--content-dir", "link", "--output-dir", t.TempDir(), "--fail-on", "critical")
	if run.err != nil || !strings.Contains(run.stdout, "Files scanned: 1") {
		t.Fatalf("%v\n%s", run.err, run.stdout)
	}
}
