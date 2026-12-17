package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
		// Git can warn about line endings on stderr even on success.
		cmd := exec.Command("git", args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		data, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, stderr.String())
		}
		return strings.TrimSpace(string(data))
	}
	runGit("config", "core.autocrlf", "true")
	runGit("config", "core.safecrlf", "warn")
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
	const unstaged = "# Another local edit\n"
	repo.Write("docs/page.mdx", unstaged)
	status := runGit("status", "--porcelain")
	trusted := filepath.Join(t.TempDir(), "trusted.json")
	if err := os.WriteFile(trusted, []byte(`{"profile":"mintlify","content_dir":"docs","exclude_dirs":["private"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	scan := func(from, to string) (report.JSONReport, report.Comparison) {
		t.Helper()
		out := t.TempDir()
		var stdout, stderr bytes.Buffer
		if err := runArgs([]string{"review", "--compare", "--config", trusted, "--base", from, "--head", to, "--output-dir", out}, &stdout, &stderr); err != nil {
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
		var comparison report.Comparison
		raw, err = os.ReadFile(filepath.Join(out, "comparison.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &comparison); err != nil {
			t.Fatalf("decode comparison: %v", err)
		}
		return result, comparison
	}
	result, comparison := scan("HEAD", "review-topic")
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
	// The newer base-only page is outside the merge-base diff. The edited
	// Use section became fresh, while the untouched Setup section stayed stale.
	seen := map[string]string{}
	for _, row := range comparison.Sections {
		if row.Before != nil && row.After != nil {
			if row.Before.Path != "docs/page.mdx" || row.After.Path != "docs/page.mdx" {
				t.Fatalf("unexpected matched comparison row: %+v", row)
			}
			seen[row.After.Section.Title] = row.Change
			if row.Resolved != (row.After.Section.Title == "Use") {
				t.Fatalf("unexpected resolution: %+v", row)
			}
		} else if row.Before != nil && row.Before.Path == "docs/remove.md" {
			seen["deleted"] = row.Status
		} else if row.After != nil && row.After.Path == "docs/new.md" {
			seen["added"] = row.Status
		}
	}
	if seen["Setup"] != "unchanged" || seen["Use"] != "direct" || seen["deleted"] != "removed" || seen["added"] != "added" ||
		comparison.BeforeGeneratedAt != comparison.AfterGeneratedAt || len(comparison.Warnings) != 0 {
		t.Fatalf("unexpected comparison: %+v", comparison)
	}
	if gotHead, gotStatus, gotIndex, gotDiff := runGit("rev-parse", "HEAD"), runGit("status", "--porcelain"), runGit("show", ":docs/page.mdx"), runGit("diff", "--name-only"); gotHead != base || gotStatus != status || gotIndex != "# Dirty local page" || gotDiff != "docs/page.mdx" {
		t.Fatalf("review modified caller checkout or index: head=%q (want %q) status=%q (want %q) index=%q diff=%q",
			gotHead, base, gotStatus, status, gotIndex, gotDiff)
	}
	if data, err := os.ReadFile(repo.Path("docs/page.mdx")); err != nil || string(data) != unstaged {
		t.Fatalf("unexpected working copy after review: %q, %v", data, err)
	}
	repo.Commit(time.Now(), "non-doc", map[string]string{"code.go": "package other\n", "docs/page.mdx": page})
	empty, emptyComparison := scan(base, "HEAD")
	if empty.Review.Files == nil || len(empty.Review.Files) != 0 || len(empty.Files) != 0 || len(emptyComparison.Sections) != 0 {
		t.Fatalf("not an empty selection: %+v", empty.Review)
	}
}

func TestReviewCheckoutPaths(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(time.Now(), "base", map[string]string{"docs/guide.md": "# Guide\nbase\n"})
	repo.Commit(time.Now(), "head", map[string]string{"docs/guide.md": "# Guide\nhead\n"})
	// A dirty checkout can have replaced docs with a symlink since committing head.
	if err := os.RemoveAll(repo.Path("docs")); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	if err := os.Symlink(external, repo.Path("docs")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	output := t.TempDir()
	if err := os.Symlink(external, repo.Path("reports")); err != nil {
		t.Fatal(err)
	}
	// The snapshot still sees head:docs, even though the source checkout
	// points somewhere else. Absolute CI output can be outside the checkout.
	args := []string{"review", "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs"}
	if err := runArgs(append(args, "--output-dir", output), &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(output, "review.json"))
	if err != nil {
		t.Fatal(err)
	}
	var result report.JSONReport
	if err := json.Unmarshal(raw, &result); err != nil || len(result.Files) != 1 || result.Files[0].Path != "docs/guide.md" {
		t.Fatalf("review did not analyze docs/guide.md: %v %s", err, raw)
	}
	sentinel := filepath.Join(external, "review.json")
	if err := os.WriteFile(sentinel, []byte("sentinel"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runArgs(args, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Fatal("accepted a symlink directory escaping the checkout")
	}
	if err := os.Remove(repo.Path("reports")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(repo.Path("other"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", repo.Path("reports")); err != nil {
		t.Fatal(err)
	}
	if err := runArgs(append(args, "--output-dir", "reports/subdir"), &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Fatal("accepted an in-checkout symlink directory")
	}
	if _, err := os.Lstat(repo.Path("other/subdir")); !os.IsNotExist(err) {
		t.Fatalf("created output through an in-checkout symlink: %v", err)
	}
	if err := os.Remove(repo.Path("reports")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(repo.Path("reports"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sentinel, repo.Path("reports/review.json")); err != nil {
		t.Fatal(err)
	}
	if err := runArgs(args, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(sentinel)
	if err != nil || string(data) != "sentinel" {
		t.Fatalf("external file was modified: %q, %v", data, err)
	}
	if info, err := os.Lstat(repo.Path("reports/review.json")); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("review report is not a regular file: %v %v", info, err)
	}
}

func TestReviewDeletedDirectory(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(time.Now(), "base", map[string]string{"docs/nested/page.md": "# Last page\n"})
	if err := os.RemoveAll(repo.Path("docs")); err != nil {
		t.Fatal(err)
	}
	repo.Commit(time.Now(), "head", nil)
	args := []string{"review", "--base", "HEAD^", "--head", "HEAD"}
	var repositoryID string
	for _, configData := range []string{
		`{"content_dir":"docs"}`,
		`{"content_dir":"docs","project_root":"docs/nested"}`,
	} {
		output := t.TempDir()
		config := filepath.Join(output, "config.json")
		if err := os.WriteFile(config, []byte(configData), 0600); err != nil {
			t.Fatal(err)
		}
		if err := runArgs(append(args, "--config", config, "--output-dir", output), &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(output, "review.json"))
		if err != nil {
			t.Fatal(err)
		}
		var result report.JSONReport
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		if result.Review == nil || len(result.Review.Files) != 1 ||
			result.Review.Files[0].Path != "docs/nested/page.md" || result.Review.Files[0].Status != "deleted" ||
			len(result.Files) != 0 || result.Config.ContentDir.Path != "docs" ||
			result.Config.ContentDir.RepositoryID == nil || bytes.Contains(raw, []byte("rustydocs-review-")) {
			t.Fatalf("unexpected deletion-only report: %s", raw)
		}
		if len(result.Repositories) != 1 || result.Repositories[0].Path != "." ||
			result.Repositories[0].ID != *result.Config.ContentDir.RepositoryID {
			t.Fatalf("unexpected repository metadata: %+v", result.Repositories)
		}
		if repositoryID != "" && repositoryID != *result.Config.ContentDir.RepositoryID {
			t.Fatal("temporary snapshots gave the same repository different identities")
		}
		repositoryID = *result.Config.ContentDir.RepositoryID
	}
	if err := runArgs(append(args, "--content-dir", "typo", "--output-dir", t.TempDir()), &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Fatal("accepted a content directory absent from base and head")
	}
}

func TestReviewMissingBlameHistory(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(time.Now(), "old", map[string]string{"page.md": "# Heading\noldest\n"})
	repo.Commit(time.Now(), "base", map[string]string{"page.md": "# Heading\nold\n"})
	repo.Commit(time.Now(), "head", map[string]string{"page.md": "# Heading\nnew\n"})
	raw, err := exec.Command("git", "rev-parse", "HEAD~2:page.md").Output()
	if err != nil {
		t.Fatal(err)
	}
	oid := strings.TrimSpace(string(raw))
	if err := os.Remove(repo.Path(".git/objects/" + oid[:2] + "/" + oid[2:])); err != nil {
		t.Fatal(err)
	}
	err = runArgs([]string{"review", "--base", "HEAD^", "--head", "HEAD", "--output-dir", t.TempDir()}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "incomplete Git history") {
		t.Fatalf("review returned %v for a missing historical blob", err)
	}
}

func TestReviewLiteralFileNamesAndEmptyFile(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(time.Now(), "base", map[string]string{"keep.txt": "base"})
	pages := map[string]string{"-option.md": "# Heading\n", "empty.md": ""}
	if runtime.GOOS != "windows" {
		pages[":name.md"] = "# Heading\n"
		pages[":empty.md"] = ""
	}
	repo.Commit(time.Now(), "head", pages)
	output := t.TempDir()
	if err := runArgs([]string{"review", "--base", "HEAD^", "--head", "HEAD", "--output-dir", output}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(output, "review.json"))
	if err != nil {
		t.Fatal(err)
	}
	var result report.JSONReport
	if err := json.Unmarshal(raw, &result); err != nil || len(result.Files) != len(pages) {
		t.Fatalf("unexpected review: %v %s", err, raw)
	}
	if result.Summary.FilesMissingHistory != 0 {
		t.Fatalf("tracked pages reported missing history: %+v", result.Summary)
	}
	for _, file := range result.Files {
		if file.HistoryStatus != "available" {
			t.Fatalf("%q history status = %q, want available", file.Path, file.HistoryStatus)
		}
		if pages[file.Path] == "" && len(file.Sections) != 0 {
			t.Fatalf("empty file %q has fabricated sections: %+v", file.Path, file.Sections)
		}
	}
}

func TestReviewComparisonWithOmittedMergeBaseContentDirectory(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	old := time.Now().AddDate(-1, 0, 0)
	repo.Commit(old, "base", map[string]string{"legacy/keep.md": "# Legacy\n"})
	if err := os.Symlink("legacy", repo.Path("docs")); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	repo.Commit(old, "legacy symlink", nil)
	if err := os.Remove(repo.Path("docs")); err != nil {
		t.Fatal(err)
	}
	repo.Commit(time.Now(), "head", map[string]string{"docs/new.md": "# New\n"})
	out := t.TempDir()
	args := []string{"review", "--compare", "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs", "--output-dir", out}
	if err := runArgs(args, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	comparison := readComparison(t, out)
	if len(comparison.Sections) != 1 || len(comparison.Warnings) != 0 {
		t.Fatalf("unexpected comparison: %+v", comparison)
	}
	row := comparison.Sections[0]
	if row.Status != "added" || row.Before != nil || row.After == nil || row.After.Path != "docs/new.md" {
		t.Fatalf("unexpected comparison row: %+v", row)
	}
}

func TestReviewComparisonReportsSnippetRefresh(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	old := time.Now().AddDate(-1, 0, 0)
	const guide = "# Shared instructions\n<Snippet file=\"text.mdx\" />\n\n## Local instructions\n"
	repo.Commit(old, "base", map[string]string{
		"docs.json":         `{"name":"Fixture","navigation":{"pages":["guide"]}}`,
		"guide.mdx":         guide + "Original prose\n",
		"snippets/text.mdx": "Previous snippet\n",
	})
	repo.Commit(time.Now(), "head", map[string]string{
		"guide.mdx":         guide + "Updated prose\n",
		"snippets/text.mdx": "Refreshed snippet\n",
	})
	trusted := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(trusted, []byte(`{"profile":"mintlify","exclude_dirs":["snippets"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	args := []string{"review", "--compare", "--base", "HEAD^", "--head", "HEAD", "--config", trusted, "--output-dir", out}
	if err := runArgs(args, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	comparison := readComparison(t, out)
	for _, row := range comparison.Sections {
		if row.After != nil && row.After.Section.Title == "Shared instructions" {
			if row.Change != "dependency_only" || row.FreshnessCause != "date_changed" || !row.Resolved || len(comparison.Warnings) != 0 {
				t.Fatalf("unexpected snippet refresh: %+v (warnings: %v)", row, comparison.Warnings)
			}
			return
		}
	}
	t.Fatal("missing snippet comparison")
}

func readComparison(t *testing.T, dir string) report.Comparison {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "comparison.json"))
	if err != nil {
		t.Fatal(err)
	}
	var comparison report.Comparison
	if err := json.Unmarshal(raw, &comparison); err != nil {
		t.Fatal(err)
	}
	return comparison
}

func TestReviewComparisonWithMissingReusableDirectory(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(time.Now().AddDate(-1, 0, 0), "base", map[string]string{"docs/page.md": "# Instructions\nOld prose\n"})
	repo.Commit(time.Now(), "head", map[string]string{"docs/page.md": "# Instructions\nUpdated prose\n"})
	trusted := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(trusted, []byte(`{"content_dir":"docs","reusables":{"dir":"absent/path"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	args := []string{"review", "--compare", "--base", "HEAD^", "--head", "HEAD", "--config", trusted, "--output-dir", out}
	if err := runArgs(args, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	comparison := readComparison(t, out)
	if len(comparison.Sections) != 1 || len(comparison.Warnings) != 0 {
		t.Fatalf("unexpected comparison: %+v", comparison)
	}
	row := comparison.Sections[0]
	if row.Change != "direct" || row.FreshnessCause != "date_changed" || !row.Resolved {
		t.Fatalf("direct edit not resolved: %+v", row)
	}
}
