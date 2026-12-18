package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/config"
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
	cfg := config.DefaultConfig()
	cfg.ContentDir = "docs"
	if got := describeUnmatchedExcludePaths(cfg, nil); got != "" {
		t.Errorf("no unmatched entries should print nothing, got %q", got)
	}
	got := describeUnmatchedExcludePaths(cfg, []string{"a", "b", "c", "d", "e", "f", "g"})
	for _, want := range []string{"7 exclude_paths entr(y/ies)", `"a", "b", "c", "d", "e" and 2 more`, "case-sensitive", "exclude_dirs"} {
		if !strings.Contains(got, want) {
			t.Errorf("note missing %q:\n%s", want, got)
		}
	}
}

// TestReview_ExcludePathsFollowTheReviewConfig: a review run applies the
// exclude_paths of the configuration it loads, so a weekly configuration's
// exclusion does not carry into a review that uses a different file, and the
// review report shows the effective selection and counts what it dropped.
func TestReview_ExcludePathsFollowTheReviewConfig(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", args...).Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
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

	review := func(extra ...string) report.JSONReport {
		t.Helper()
		out := t.TempDir()
		args := append([]string{"review", "--base", base, "--head", head, "--output-dir", out}, extra...)
		var stdout, stderr bytes.Buffer
		if err := runArgs(args, &stdout, &stderr); err != nil {
			t.Fatalf("review %v: %v\n%s", extra, err, stderr.String())
		}
		r := readScanJSON(t, filepath.Join(out, "review.json"))
		if r.Review == nil {
			t.Fatal("review.json has no review object")
		}
		return r
	}
	changed := func(r report.JSONReport) []string {
		var out []string
		for _, f := range r.Review.Files {
			out = append(out, f.Path)
		}
		return out
	}
	all := []string{"docs/api/index.mdx", "docs/guides/index.mdx", "docs/index.mdx"}

	// The PR configuration has no exclude_paths: every changed page is reviewed.
	r := review("--config", pr)
	if !reflect.DeepEqual(changed(r), all) || len(r.Files) != 3 {
		t.Errorf("PR config reviewed %v (%d files), want %v", changed(r), len(r.Files), all)
	}
	if len(r.Config.ExcludePaths) != 0 || r.Coverage.PathExcludedFiles != 0 {
		t.Errorf("PR config selection = %q, path_excluded_files %d; want none", r.Config.ExcludePaths, r.Coverage.PathExcludedFiles)
	}

	// The weekly configuration drops only the root page, in both revisions.
	want := []string{"docs/api/index.mdx", "docs/guides/index.mdx"}
	for _, extra := range [][]string{{"--config", weekly}, {"--config", weekly, "--compare"}, {"--config", pr, "--exclude-paths", "index.mdx"}} {
		r = review(extra...)
		if !reflect.DeepEqual(changed(r), want) || len(r.Files) != 2 {
			t.Errorf("%v reviewed %v (%d files), want %v", extra, changed(r), len(r.Files), want)
		}
		if !reflect.DeepEqual(r.Config.ExcludePaths, []string{"index.mdx"}) || r.Coverage.PathExcludedFiles != 1 {
			t.Errorf("%v selection = %q, path_excluded_files %d; want [index.mdx] and 1",
				extra, r.Config.ExcludePaths, r.Coverage.PathExcludedFiles)
		}
	}

	var stdout, stderr bytes.Buffer
	err := runArgs([]string{"review", "--base", base, "--head", head, "--output-dir", t.TempDir(),
		"--exclude-paths", "/abs.mdx"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "--exclude-paths") {
		t.Errorf("review with an absolute --exclude-paths = %v, want an error naming the flag", err)
	}
}
