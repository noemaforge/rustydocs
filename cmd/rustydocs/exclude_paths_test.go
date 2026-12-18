package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/report"
	"github.com/noemaforge/rustydocs/internal/testutil"
)

func writeJSONConfig(t *testing.T, doc map[string]any) string {
	t.Helper()
	// json.Marshal so a Windows path's backslashes are escaped correctly.
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func readScanJSON(t *testing.T, path string) report.JSONReport {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out report.JSONReport
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	return out
}

func scannedPaths(r report.JSONReport) []string {
	var out []string
	for _, f := range r.Files {
		out = append(out, f.ContentPath)
	}
	return out
}

// TestRunArgs_ExcludePaths runs a full scan of a non-root content directory
// with exclude_paths from the config file and --exclude-paths appended, and
// checks what the JSON report and stderr say about the selection (#103).
func TestRunArgs_ExcludePaths(t *testing.T) {
	repo := testutil.NewRepo(t)
	page := "# Page\nbody\n"
	repo.Commit(time.Now().AddDate(0, 0, -10), "docs", map[string]string{
		"docs/index.mdx": page, "docs/guides/index.mdx": page, "docs/api/index.mdx": page,
	})
	outDir := filepath.Join(t.TempDir(), "reports")
	cfgPath := writeJSONConfig(t, map[string]any{
		"content_dir":   repo.Path("docs"),
		"profile":       "mintlify",
		"exclude_paths": []string{"index.mdx", "./index.mdx", "missing.mdx"},
	})
	var out, errb bytes.Buffer
	if err := runArgs([]string{"--config", cfgPath, "--output-dir", outDir,
		"--exclude-paths", `api\index.mdx`, "--no-default-excludes"}, &out, &errb); err != nil {
		t.Fatalf("runArgs: %v\nstderr: %s", err, errb.String())
	}
	got := readScanJSON(t, filepath.Join(outDir, "stale-docs.json"))
	if want := []string{"guides/index.mdx"}; !reflect.DeepEqual(scannedPaths(got), want) {
		t.Errorf("scanned = %v, want %v", scannedPaths(got), want)
	}
	if want := []string{"api/index.mdx", "index.mdx", "missing.mdx"}; !reflect.DeepEqual(got.Config.ExcludePaths, want) {
		t.Errorf("config.exclude_paths = %q, want the normalised, de-duplicated %q", got.Config.ExcludePaths, want)
	}
	if got.Coverage.PathExcludedFiles != 2 || got.Coverage.ExcludedFiles != 0 {
		t.Errorf("coverage = %+v, want path_excluded_files 2 and excluded_files 0", got.Coverage)
	}
	codes := map[string]string{}
	for _, d := range got.Diagnostics {
		ref := ""
		if d.Reference != nil {
			ref = *d.Reference
		}
		codes[d.Code] = ref
	}
	if codes["exclude_path_unmatched"] != "missing.mdx" {
		t.Errorf("diagnostics = %+v, want exclude_path_unmatched for missing.mdx", got.Diagnostics)
	}
	if _, ok := codes["scan_exclusions"]; !ok {
		t.Errorf("diagnostics = %+v, want scan_exclusions", got.Diagnostics)
	}
	if !strings.Contains(errb.String(), `Note: 1 exclude_paths entr(y/ies) matched no file under `) ||
		!strings.Contains(errb.String(), `"missing.mdx"`) {
		t.Errorf("stderr should name the unmatched entry:\n%s", errb.String())
	}
}

func TestRunArgs_ExcludePathsInvalid(t *testing.T) {
	dir := t.TempDir()
	var out, errb bytes.Buffer
	err := runArgs([]string{"--content-dir", dir, "--exclude-paths", "index.md,../up.md"}, &out, &errb)
	if err == nil || !strings.Contains(err.Error(), `--exclude-paths: "../up.md" escapes the content directory`) {
		t.Errorf("flag error = %v, want one naming the flag and entry", err)
	}
	cfgPath := writeJSONConfig(t, map[string]any{"content_dir": dir, "exclude_paths": []string{"", "x.md"}})
	err = runArgs([]string{"--config", cfgPath}, &out, &errb)
	if err == nil || !strings.Contains(err.Error(), `exclude_paths[0]: "" is empty`) {
		t.Errorf("config error = %v, want one naming the key", err)
	}
}

// TestRunArgs_ExcludePathsZeroFiles: when exclude_paths removed every match,
// the zero-files warning blames the exclusions, not the allowlist.
func TestRunArgs_ExcludePathsZeroFiles(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.Commit(time.Now(), "docs", map[string]string{"docs/index.md": "# Page\n"})
	var out, errb bytes.Buffer
	if err := runArgs([]string{"--content-dir", repo.Path("docs"), "--output-dir", t.TempDir(),
		"--exclude-paths", "index.md"}, &out, &errb); err != nil {
		t.Fatalf("runArgs: %v", err)
	}
	if !strings.Contains(errb.String(), "were skipped by exclude_dirs / exclude_patterns / exclude_paths") {
		t.Errorf("stderr should blame the exclusions:\n%s", errb.String())
	}
	if strings.Contains(errb.String(), "matched no file") {
		t.Errorf("a matched entry must not be reported as unmatched:\n%s", errb.String())
	}
}

func TestDescribeUnmatchedExcludePaths(t *testing.T) {
	if got := describeUnmatchedExcludePaths("docs", nil); got != "" {
		t.Errorf("no unmatched entries should print nothing, got %q", got)
	}
	got := describeUnmatchedExcludePaths("docs", []string{"a", "b", "c", "d", "e", "f", "g"})
	for _, want := range []string{"7 exclude_paths entr(y/ies) matched no file under docs", `"a", "b", "c", "d", "e" and 2 more`, "case-sensitive", "exclude_dirs"} {
		if !strings.Contains(got, want) {
			t.Errorf("note missing %q:\n%s", want, got)
		}
	}
}

// reviewRun is one review's outputs: review.json, comparison.json (when the
// run compared) and both streams.
type reviewRun struct {
	report         report.JSONReport
	comparison     *report.Comparison
	stdout, stderr string
}

// runReviewIn runs `rustydocs review` in the current directory and decodes
// what it wrote.
func runReviewIn(t *testing.T, base, head string, extra ...string) reviewRun {
	t.Helper()
	out := t.TempDir()
	args := append([]string{"review", "--base", base, "--head", head, "--output-dir", out}, extra...)
	var stdout, stderr bytes.Buffer
	if err := runArgs(args, &stdout, &stderr); err != nil {
		t.Fatalf("review %v: %v\n%s", extra, err, stderr.String())
	}
	run := reviewRun{report: readScanJSON(t, filepath.Join(out, "review.json")), stdout: stdout.String(), stderr: stderr.String()}
	if run.report.Review == nil {
		t.Fatal("review.json has no review object")
	}
	if raw, err := os.ReadFile(filepath.Join(out, "comparison.json")); err == nil {
		run.comparison = &report.Comparison{}
		if err := json.Unmarshal(raw, run.comparison); err != nil {
			t.Fatalf("decode comparison: %v", err)
		}
	}
	return run
}

// comparedPaths returns the file paths a comparison's sections came from, per
// side.
func comparedPaths(c *report.Comparison) (before, after []string) {
	for _, s := range c.Sections {
		if s.Before != nil && !slices.Contains(before, s.Before.Path) {
			before = append(before, s.Before.Path)
		}
		if s.After != nil && !slices.Contains(after, s.After.Path) {
			after = append(after, s.After.Path)
		}
	}
	slices.Sort(before)
	slices.Sort(after)
	return before, after
}

func diagnosticRefs(r report.JSONReport, code string) []string {
	var out []string
	for _, d := range r.Diagnostics {
		if d.Code == code && d.Reference != nil {
			out = append(out, *d.Reference)
		}
	}
	return out
}

func gitIn(t *testing.T) func(args ...string) string {
	return func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", args...).Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
}

// TestReview_ExcludePathsFollowTheReviewConfig: a review run applies the
// exclude_paths of the configuration it loads, so a weekly configuration's
// exclusion does not carry into a review that uses a different file, and the
// review report shows the effective selection and counts what it dropped.
func TestReview_ExcludePathsFollowTheReviewConfig(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	git := gitIn(t)
	page := "# Page\nold\n"
	repo.Commit(time.Now().AddDate(-1, 0, 0), "base", map[string]string{
		"docs/index.mdx": page, "docs/guides/index.mdx": page, "docs/api/index.mdx": page,
	})
	base := git("rev-parse", "HEAD")
	edited := "# Page\nnew\n"
	repo.Commit(time.Now(), "edit", map[string]string{
		"docs/index.mdx": edited, "docs/guides/index.mdx": edited, "docs/api/index.mdx": edited,
	})
	head := git("rev-parse", "HEAD")

	weekly := writeJSONConfig(t, map[string]any{"content_dir": "docs", "profile": "mintlify", "exclude_paths": []string{"index.mdx"}})
	pr := writeJSONConfig(t, map[string]any{"content_dir": "docs", "profile": "mintlify"})

	changed := func(r report.JSONReport) []string {
		var out []string
		for _, f := range r.Review.Files {
			out = append(out, f.Path)
		}
		return out
	}
	all := []string{"docs/api/index.mdx", "docs/guides/index.mdx", "docs/index.mdx"}

	// The PR configuration has no exclude_paths: every changed page is reviewed.
	r := runReviewIn(t, base, head, "--config", pr).report
	if !reflect.DeepEqual(changed(r), all) || len(r.Files) != 3 {
		t.Errorf("PR config reviewed %v (%d files), want %v", changed(r), len(r.Files), all)
	}
	if len(r.Config.ExcludePaths) != 0 || r.Coverage.PathExcludedFiles != 0 {
		t.Errorf("PR config selection = %q, path_excluded_files %d; want none", r.Config.ExcludePaths, r.Coverage.PathExcludedFiles)
	}

	// The weekly configuration drops only the root page, in both revisions.
	want := []string{"docs/api/index.mdx", "docs/guides/index.mdx"}
	for _, extra := range [][]string{{"--config", weekly}, {"--config", weekly, "--compare"}, {"--config", pr, "--exclude-paths", "index.mdx"}} {
		run := runReviewIn(t, base, head, extra...)
		r = run.report
		if !reflect.DeepEqual(changed(r), want) || len(r.Files) != 2 {
			t.Errorf("%v reviewed %v (%d files), want %v", extra, changed(r), len(r.Files), want)
		}
		if !reflect.DeepEqual(r.Config.ExcludePaths, []string{"index.mdx"}) || r.Coverage.PathExcludedFiles != 1 {
			t.Errorf("%v selection = %q, path_excluded_files %d; want [index.mdx] and 1",
				extra, r.Config.ExcludePaths, r.Coverage.PathExcludedFiles)
		}
		if refs := diagnosticRefs(r, "exclude_path_unmatched"); len(refs) != 0 || strings.Contains(run.stderr, "matched no file") {
			t.Errorf("%v: a matched entry was reported unmatched: %q\n%s", extra, refs, run.stderr)
		}
		if slices.Contains(extra, "--compare") {
			if run.comparison == nil {
				t.Fatalf("%v wrote no comparison.json", extra)
			}
			before, after := comparedPaths(run.comparison)
			if !reflect.DeepEqual(before, want) || !reflect.DeepEqual(after, want) {
				t.Errorf("comparison covered before %v, after %v; want %v on both sides", before, after, want)
			}
			if len(run.comparison.Warnings) != 0 {
				t.Errorf("comparison warnings = %q, want none", run.comparison.Warnings)
			}
		}
	}

	var stdout, stderr bytes.Buffer
	err := runArgs([]string{"review", "--base", base, "--head", head, "--output-dir", t.TempDir(),
		"--exclude-paths", "/abs.mdx"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "--exclude-paths") {
		t.Errorf("review with an absolute --exclude-paths = %v, want an error naming the flag", err)
	}
}

// TestReview_ExcludePathsCoverage pins the review's coverage rule (#103): each
// changed file the selection drops is counted once, by its head path (a
// deletion by the deleted path), in its rule's own counter — exclude_paths in
// path_excluded_files, exclude_patterns in excluded_files — and an
// exclude_paths entry that names any changed path, including a deleted page
// or a rename's old path, is not reported unmatched. An entry naming nothing
// gets the same stderr note as a full scan, and stdout stays clean.
func TestReview_ExcludePathsCoverage(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	git := gitIn(t)
	page := func(title string) string {
		return "# " + title + "\n" + strings.Repeat("A line that keeps renames similar.\n", 8)
	}
	repo.Commit(time.Now().AddDate(-1, 0, 0), "base", map[string]string{
		"docs/index.mdx":      page("Root"),
		"docs/kept.mdx":       page("Kept"),
		"docs/old-name.mdx":   page("Old name"),
		"docs/moved.mdx":      page("Moved"),
		"docs/drafts/a.mdx":   page("Draft"),
		"docs/private/p.mdx":  page("Private"),
		"docs/unchanged.mdx":  page("Unchanged"),
		"docs/to-delete.mdx":  page("To delete"),
		"docs/excluded-x.mdx": page("Excluded x"),
	})
	base := git("rev-parse", "HEAD")
	for _, rel := range []string{"docs/index.mdx", "docs/to-delete.mdx"} {
		if err := os.Remove(repo.Path(rel)); err != nil {
			t.Fatal(err)
		}
	}
	// old-name.mdx is renamed away (the old path is excluded); moved.mdx is
	// renamed onto an excluded path.
	if err := os.Rename(repo.Path("docs/old-name.mdx"), repo.Path("docs/new-name.mdx")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(repo.Path("docs/moved.mdx"), repo.Path("docs/landing.mdx")); err != nil {
		t.Fatal(err)
	}
	repo.Commit(time.Now(), "head", map[string]string{
		"docs/kept.mdx":       page("Kept") + "edited\n",
		"docs/drafts/a.mdx":   page("Draft") + "edited\n",
		"docs/private/p.mdx":  page("Private") + "edited\n",
		"docs/excluded-x.mdx": page("Excluded x") + "edited\n",
	})
	head := git("rev-parse", "HEAD")

	cfg := writeJSONConfig(t, map[string]any{
		"content_dir":      "docs",
		"profile":          "mintlify",
		"exclude_patterns": []string{"drafts/**", "excluded-*"},
		"exclude_dirs":     []string{"private"},
		"exclude_paths":    []string{"index.mdx", "old-name.mdx", "landing.mdx", "unchanged.mdx", "missing.mdx"},
	})
	for _, compare := range []bool{false, true} {
		extra := []string{"--config", cfg}
		if compare {
			extra = append(extra, "--compare")
		}
		run := runReviewIn(t, base, head, extra...)
		r := run.report
		var reviewed []string
		for _, f := range r.Review.Files {
			reviewed = append(reviewed, f.Status+" "+f.Path)
		}
		wantReviewed := []string{"modified docs/kept.mdx", "renamed docs/new-name.mdx", "deleted docs/to-delete.mdx"}
		if !reflect.DeepEqual(reviewed, wantReviewed) {
			t.Errorf("compare=%v reviewed %q, want %q", compare, reviewed, wantReviewed)
		}
		// index.mdx (deleted) and landing.mdx (renamed onto) by exact path;
		// drafts/a.mdx and excluded-x.mdx by pattern. private/p.mdx is under
		// a pruned directory, which counts the directory, not the file.
		cov := r.Coverage
		if cov.PathExcludedFiles != 2 || cov.ExcludedFiles != 2 || cov.ExcludedDirectories != 1 {
			t.Errorf("compare=%v coverage = %+v; want path_excluded_files 2, excluded_files 2, excluded_directories 1", compare, cov)
		}
		// unchanged.mdx is in the head tree, index.mdx and old-name.mdx were
		// changed paths; only missing.mdx named nothing.
		if refs := diagnosticRefs(r, "exclude_path_unmatched"); !reflect.DeepEqual(refs, []string{"missing.mdx"}) {
			t.Errorf("compare=%v exclude_path_unmatched = %q, want [missing.mdx]", compare, refs)
		}
		if !strings.Contains(run.stderr, `Note: 1 exclude_paths entr(y/ies) matched no file under docs: "missing.mdx"`) {
			t.Errorf("compare=%v stderr should carry the unmatched note:\n%s", compare, run.stderr)
		}
		if strings.Contains(run.stdout, "exclude_paths") {
			t.Errorf("compare=%v the note leaked onto stdout:\n%s", compare, run.stdout)
		}
		if compare {
			// The merge-base side drops index.mdx and old-name.mdx (now
			// excluded by their own paths) and the drafts; moved.mdx is
			// compared on that side, landing.mdx is not on the head side.
			before, after := comparedPaths(run.comparison)
			wantBefore := []string{"docs/kept.mdx", "docs/moved.mdx", "docs/to-delete.mdx"}
			wantAfter := []string{"docs/kept.mdx", "docs/new-name.mdx"}
			if !reflect.DeepEqual(before, wantBefore) || !reflect.DeepEqual(after, wantAfter) {
				t.Errorf("comparison covered before %v, after %v; want %v and %v", before, after, wantBefore, wantAfter)
			}
		}
	}
}

// TestReview_ExcludePathsNamingAnOmittedSymlink: the pinned review snapshot
// leaves symlinks out, but a full scan visits a symlinked page as a file and
// so matches an exclude_paths entry naming it. Review must agree with the
// scan and not report that entry unmatched, with or without --compare. Only
// the head side is observable: comparison.json carries no diagnostics (#103).
func TestReview_ExcludePathsNamingAnOmittedSymlink(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	git := gitIn(t)
	page := "# Page\nold\n"
	if err := os.MkdirAll(repo.Path("docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("index.mdx", repo.Path("docs/link.mdx")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	repo.Commit(time.Now().AddDate(-1, 0, 0), "base", map[string]string{
		"docs/index.mdx": page, "docs/guide.mdx": page,
	})
	if mode := git("ls-files", "--stage", "docs/link.mdx"); !strings.HasPrefix(mode, "120000 ") {
		t.Skipf("git did not record a symlink: %q", mode)
	}
	base := git("rev-parse", "HEAD")
	repo.Commit(time.Now(), "edit", map[string]string{"docs/guide.mdx": "# Page\nnew\n"})
	head := git("rev-parse", "HEAD")

	cfg := writeJSONConfig(t, map[string]any{
		"content_dir": "docs", "profile": "mintlify", "exclude_paths": []string{"link.mdx", "missing.mdx"},
	})
	for _, extra := range [][]string{{"--config", cfg}, {"--config", cfg, "--compare"}} {
		run := runReviewIn(t, base, head, extra...)
		if refs := diagnosticRefs(run.report, "exclude_path_unmatched"); !reflect.DeepEqual(refs, []string{"missing.mdx"}) {
			t.Errorf("%v exclude_path_unmatched = %q, want [missing.mdx]", extra, refs)
		}
		if strings.Contains(run.stderr, `"link.mdx"`) {
			t.Errorf("%v stderr reports the symlink's entry unmatched:\n%s", extra, run.stderr)
		}
		if run.report.Coverage.PathExcludedFiles != 0 {
			t.Errorf("%v path_excluded_files = %d, want 0: the symlink is not a changed file", extra, run.report.Coverage.PathExcludedFiles)
		}
	}
}
