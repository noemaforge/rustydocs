package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/noemaforge/rustydocs/internal/analyzer"
	"github.com/noemaforge/rustydocs/internal/report"
	"github.com/noemaforge/rustydocs/internal/testutil"
)

// exclusionCount returns the count selection.excluded records for kind.
func exclusionCount(doc report.AgentContext, kind string) int {
	for _, e := range doc.Selection.Excluded {
		if e.Kind == kind {
			return e.Count
		}
	}
	return 0
}

// TestAgentContextExcludePaths: exact-path exclusions (#103) reach the agent
// context (#104) from the same selector decision that fills review.json's
// coverage. One run covers an excluded edit, a page renamed onto an excluded
// path (moved_out), a page renamed from an excluded path (moved_in), a
// pattern exclusion and an entry naming nothing. Stdout stays one document;
// the unmatched-entry note goes to stderr only.
func TestAgentContextExcludePaths(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(agentOld, "base", map[string]string{
		"docs/index.md":        "# Home\nWelcome.\n",
		"docs/guides/index.md": "# Guides\nStart here.\n",
		"docs/legacy.md":       "# Legacy\nOld feature.\n\n## Details\nMore about it.\n",
		"docs/draft.md":        "# Draft\nNot ready.\n\n## Plan\nThe plan.\n",
		"docs/notes.draft.md":  "# Notes\nScratch.\n",
	})
	moveFile(t, repo, "docs/legacy.md", "docs/retired.md")
	moveFile(t, repo, "docs/draft.md", "docs/published.md")
	repo.Commit(agentRecent, "edit", map[string]string{
		"docs/index.md":        "# Home\nWelcome back.\n",
		"docs/guides/index.md": "# Guides\nStart over here.\n",
		"docs/notes.draft.md":  "# Notes\nMore scratch.\n",
	})
	config := writeTrusted(t, `{"content_dir":"docs","profile":"markdown","exclude_patterns":["*.draft.md"]}`)
	output := t.TempDir()
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--config", config, "--output-dir", output,
		"--exclude-paths", "index.md,retired.md,draft.md,missing.md")
	if run.err != nil {
		t.Fatalf("review: %v\n%s", run.err, run.stderr)
	}
	doc := run.doc

	// The effective list is normalised and sorted, as review.json echoes it.
	if want := []string{"draft.md", "index.md", "missing.md", "retired.md"}; !slices.Equal(doc.Selection.ExcludePaths, want) {
		t.Errorf("selection.exclude_paths = %q, want %q", doc.Selection.ExcludePaths, want)
	}
	if want := []string{"*.draft.md"}; !slices.Equal(doc.Selection.ExcludePatterns, want) {
		t.Errorf("selection.exclude_patterns = %q, want %q", doc.Selection.ExcludePatterns, want)
	}

	// Five changes: the root index.md is excluded by exclude_paths and the
	// draft notes by exclude_patterns; the nested index.md is selected, the
	// page renamed onto retired.md left the selection and the page renamed
	// from draft.md entered it.
	sum := 0
	for _, e := range doc.Selection.Excluded {
		sum += e.Count
	}
	if doc.Selection.ChangedFiles != 5 || doc.Selection.SelectedFiles != 3 ||
		doc.Selection.ChangedFiles != doc.Selection.SelectedFiles+sum ||
		exclusionCount(doc, analyzer.ExclusionPaths) != 1 || exclusionCount(doc, analyzer.ExclusionPatterns) != 1 ||
		len(doc.Selection.Excluded) != 2 {
		t.Fatalf("unexpected selection: %+v", *doc.Selection)
	}
	agentFile(t, run, "docs/guides/index.md")
	if f := agentFile(t, run, "docs/retired.md"); f.Status != report.AgentFileMovedOut || f.OldPath != "docs/legacy.md" {
		t.Errorf("rename onto an excluded path: status %q old_path %q, want moved_out from docs/legacy.md", f.Status, f.OldPath)
	}
	if f := agentFile(t, run, "docs/published.md"); f.Status != report.AgentFileMovedIn || f.OldPath != "docs/draft.md" {
		t.Errorf("rename from an excluded path: status %q old_path %q, want moved_in from docs/draft.md", f.Status, f.OldPath)
	}
	for _, f := range doc.Files {
		if f.Path == "docs/index.md" || f.Path == "docs/notes.draft.md" {
			t.Errorf("excluded page %s listed in files", f.Path)
		}
	}

	// Only the entry that named nothing is unmatched: retired.md named the
	// head path of a rename and draft.md its old path.
	var unmatched []string
	for _, d := range doc.Diagnostics {
		if d.Code == "exclude_path_unmatched" && d.Reference != nil {
			unmatched = append(unmatched, *d.Reference)
		}
	}
	if want := []string{"missing.md"}; !slices.Equal(unmatched, want) {
		t.Errorf("exclude_path_unmatched references = %q, want %q", unmatched, want)
	}
	if !bytes.Contains(run.stderr, []byte("Note:")) || !bytes.Contains(run.stderr, []byte(`"missing.md"`)) ||
		bytes.Contains(run.stderr, []byte(`"retired.md"`)) || bytes.Contains(run.stderr, []byte(`"draft.md"`)) {
		t.Errorf("stderr should carry the unmatched note for missing.md only:\n%s", run.stderr)
	}
	if bytes.Contains(run.stdout, []byte("Note:")) {
		t.Errorf("the unmatched note leaked into stdout:\n%s", run.stdout)
	}

	// review.json's coverage comes from the same decisions. It counts every
	// head-side candidate a rule dropped, so a page moved out onto an
	// excluded path is counted there and listed as moved_out here.
	data, err := os.ReadFile(filepath.Join(output, "review.json"))
	if err != nil {
		t.Fatal(err)
	}
	var scan struct {
		Config struct {
			ExcludePaths []string `json:"exclude_paths"`
		} `json:"config"`
		Coverage struct {
			ExcludedFiles     int `json:"excluded_files"`
			PathExcludedFiles int `json:"path_excluded_files"`
		} `json:"coverage"`
	}
	if err := json.Unmarshal(data, &scan); err != nil {
		t.Fatal(err)
	}
	movedOut := 0
	for _, f := range doc.Files {
		if f.Status == report.AgentFileMovedOut {
			movedOut++
		}
	}
	if scan.Coverage.PathExcludedFiles != exclusionCount(doc, analyzer.ExclusionPaths)+movedOut ||
		scan.Coverage.ExcludedFiles != exclusionCount(doc, analyzer.ExclusionPatterns) {
		t.Errorf("review.json coverage %+v disagrees with selection %+v (moved_out %d)", scan.Coverage, doc.Selection.Excluded, movedOut)
	}
	if !slices.Equal(scan.Config.ExcludePaths, doc.Selection.ExcludePaths) {
		t.Errorf("review.json exclude_paths %q, agent context %q", scan.Config.ExcludePaths, doc.Selection.ExcludePaths)
	}
	checkGolden(t, "exclude-paths", run)
}

// TestAgentContextInvalidExcludePaths: an invalid --exclude-paths entry is an
// argument error, reported as a failure document on stdout with the detail on
// stderr.
func TestAgentContextInvalidExcludePaths(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(agentOld, "base", map[string]string{"docs/index.md": "# Home\n"})
	run := runAgentContext(t, "--base", "HEAD", "--head", "HEAD", "--content-dir", "docs", "--exclude-paths", "../outside.md")
	if run.err == nil || run.doc.Status != report.AgentStatusFailed || run.doc.Error.Code != "invalid_arguments" {
		t.Fatalf("err=%v, stdout:\n%s", run.err, run.stdout)
	}
	if !strings.Contains(run.err.Error(), "--exclude-paths") {
		t.Errorf("error should name the flag: %v", run.err)
	}
}
