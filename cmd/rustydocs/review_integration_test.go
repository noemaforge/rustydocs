package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/git"
	"github.com/noemaforge/rustydocs/internal/report"
	"github.com/noemaforge/rustydocs/internal/testutil"
)

// Review the PR while checked out on a diverged, dirty base branch. This
// catches two-dot comparisons, reads of the working copy and hunk-only scans.
func TestReviewDivergedHead(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	runGit := func(args ...string) string {
		t.Helper()
		data, err := exec.Command("git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, data)
		}
		return strings.TrimSpace(string(data))
	}
	before := time.Now().AddDate(-2, 0, 0)
	page := "# Setup\nOld instructions\n\n## Use\nfirst\nsecond\nthird\nfourth\nfifth\nold text\nlast\n"
	repo.Commit(before, "common", map[string]string{
		"docs/page.mdx": page, "docs/old.md": "# Name\nmove me\n",
		"docs/remove.md": "# Remove\n", "docs/untouched.md": "# Untouched\n",
	})
	common := runGit("rev-parse", "HEAD")
	runGit("checkout", "-qb", "review-topic")
	runGit("mv", "docs/old.md", "docs/new name.md")
	runGit("rm", "-q", "docs/remove.md")
	repo.Commit(time.Now(), "topic", map[string]string{
		"docs/page.mdx": strings.Replace(page, "old text", "edited", 1),
		"docs/new.md":   "# Added\nbody\n", "docs/private/other.md": "# Private\n",
		"docs/wrong.markdown": "# Wrong extension\n", "code.go": "package main\n",
		".rustydocs.json": "{invalid PR config",
	})
	head := runGit("rev-parse", "HEAD")
	runGit("checkout", "-q", "--detach", common)
	repo.Commit(time.Now(), "base-only", map[string]string{"docs/base-only.md": "# Base\n"})
	base := runGit("rev-parse", "HEAD")
	repo.Write("docs/page.mdx", "# Dirty local page\n")
	runGit("add", "docs/page.mdx")
	repo.Write("docs/page.mdx", "# Another local edit\n")
	status := runGit("status", "--porcelain")
	trusted := filepath.Join(t.TempDir(), "trusted.json")
	if err := os.WriteFile(trusted, []byte(`{"profile":"mintlify","content_dir":"docs","exclude_dirs":["private"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	scan := func(from, to string) report.JSONReport {
		t.Helper()
		out := t.TempDir()
		var stdout, stderr bytes.Buffer
		if err := runArgs([]string{"review", "--config", trusted, "--base", from, "--head", to, "--output-dir", out}, &stdout, &stderr); err != nil {
			t.Fatalf("review: %v %s", err, stderr.String())
		}
		raw, err := os.ReadFile(filepath.Join(out, "review.json"))
		if err != nil {
			t.Fatal(err)
		}
		var result report.JSONReport
		if err := json.Unmarshal(raw, &result); err != nil || result.Review == nil {
			t.Fatalf("decode review: %v %s", err, raw)
		}
		return result
	}
	result := scan("HEAD", "review-topic")
	r := result.Review
	if r.Base != base || r.Head != head || r.MergeBase != common || len(r.Files) != 4 || len(result.Files) != 3 {
		t.Fatalf("unexpected selection: %+v, summary %+v", r, result.Summary)
	}
	changes := map[string]git.ReviewFile{}
	for _, f := range r.Files {
		changes[f.Path] = f
	}
	if f := changes["docs/page.mdx"]; f.Status != "modified" ||
		!slices.Equal(f.ChangedLines, []git.LineRange{{Start: 10, End: 10}}) ||
		!slices.Equal(f.HunkLines, []git.LineRange{{Start: 7, End: 11}}) {
		t.Fatalf("edit: %+v", f)
	}
	if f := changes["docs/new name.md"]; f.Status != "renamed" || f.OldPath != "docs/old.md" || len(f.ChangedLines) != 0 {
		t.Fatalf("rename: %+v", f)
	}
	if f := changes["docs/remove.md"]; f.Status != "deleted" || len(f.ChangedLines)+len(f.HunkLines) != 0 {
		t.Fatalf("deletion: %+v", f)
	}
	if f := changes["docs/new.md"]; f.Status != "added" || !slices.Equal(f.ChangedLines, []git.LineRange{{Start: 1, End: 2}}) {
		t.Fatalf("addition: %+v", f)
	}
	var sections []report.JSONSection
	for _, f := range result.Files {
		if f.Path == "docs/page.mdx" {
			sections = f.Sections
		}
		if changes[f.Path].Status == "" || changes[f.Path].Status == "deleted" || len(f.Sections) == 0 {
			t.Fatalf("unexpected analyzed file: %+v", f)
		}
	}
	if len(sections) != 2 || sections[0].StartLine != 1 || !sections[0].IsStale ||
		sections[1].StartLine != 4 || sections[1].EndLine != 11 || sections[1].IsStale {
		t.Fatalf("expected full head page including stale first section: %+v", sections)
	}
	if runGit("rev-parse", "HEAD") != base || runGit("status", "--porcelain") != status ||
		runGit("show", ":docs/page.mdx") != "# Dirty local page" || runGit("diff", "--name-only") != "docs/page.mdx" {
		t.Fatal("review modified caller checkout or index")
	}
	repo.Commit(time.Now(), "non-doc", map[string]string{"code.go": "package other\n", "docs/page.mdx": page})
	empty := scan(base, "HEAD")
	if empty.Review.Files == nil || len(empty.Review.Files) != 0 || len(empty.Files) != 0 {
		t.Fatalf("not an empty selection: %+v", empty.Review)
	}
}
