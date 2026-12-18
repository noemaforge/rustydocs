package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/report"
	"github.com/noemaforge/rustydocs/internal/testutil"
)

var updateGolden = flag.Bool("update", false, "rewrite agent context golden files")

// agentNow pins the review clock so ages in golden files are stable.
var agentNow = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

func pinReviewClock(t *testing.T) {
	t.Helper()
	previous := reviewNow
	reviewNow = func() time.Time { return agentNow }
	t.Cleanup(func() { reviewNow = previous })
}

type agentRun struct {
	stdout, stderr []byte
	err            error
	doc            report.AgentContext
}

// runAgentContext drives the real command path and keeps the two streams apart.
func runAgentContext(t *testing.T, args ...string) agentRun {
	t.Helper()
	var stdout, stderr bytes.Buffer
	argv := append([]string{"review", "--agent-context", "--output-dir", t.TempDir()}, args...)
	err := runArgs(argv, &stdout, &stderr)
	run := agentRun{stdout: stdout.Bytes(), stderr: stderr.Bytes(), err: err}
	decoder := json.NewDecoder(bytes.NewReader(run.stdout))
	decoder.DisallowUnknownFields()
	if decodeErr := decoder.Decode(&run.doc); decodeErr != nil {
		t.Fatalf("stdout is not one agent context document: %v\nstdout:\n%s\nstderr:\n%s", decodeErr, run.stdout, run.stderr)
	}
	var extra json.RawMessage
	if extraErr := decoder.Decode(&extra); !errors.Is(extraErr, io.EOF) {
		t.Fatalf("stdout has more than one JSON value: %v\n%s", extraErr, run.stdout)
	}
	if run.doc.Schema != report.AgentContextSchema || run.doc.Version != report.AgentContextVersion {
		t.Fatalf("unexpected schema %q version %q", run.doc.Schema, run.doc.Version)
	}
	if bytes.Contains(run.stderr, []byte(report.AgentContextSchema)) {
		t.Fatalf("agent context leaked into stderr:\n%s", run.stderr)
	}
	for _, notice := range []string{"report generated", "Warning:", "Error:"} {
		if bytes.Contains(run.stdout, []byte(notice)) {
			t.Fatalf("stdout carries a status message %q:\n%s", notice, run.stdout)
		}
	}
	assertPortableStrings(t, run.stdout)
	return run
}

// assertPortableStrings rejects any absolute or runner-specific path in the
// document, whatever field it appears in.
func assertPortableStrings(t *testing.T, data []byte) {
	t.Helper()
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	windowsAbs := regexp.MustCompile(`^[A-Za-z]:[\\/]`)
	roots := []string{os.TempDir(), t.TempDir()}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, home)
	}
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for _, child := range v {
				walk(child)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		case string:
			if strings.HasPrefix(v, "/") || strings.HasPrefix(v, `\`) || windowsAbs.MatchString(v) || filepath.IsAbs(v) {
				t.Errorf("absolute path in agent context: %q", v)
			}
			for _, root := range roots {
				if root != "" && strings.Contains(v, root) {
					t.Errorf("runner path %q in agent context value %q", root, v)
				}
			}
		}
	}
	walk(value)
}

var (
	commitField = regexp.MustCompile(`"(base|head|merge_base)": "[0-9a-f]{40,64}"`)
	toolField   = regexp.MustCompile(`(?s)"tool": (null|\{.*?\})`)
)

// normalizeAgentContext removes the commit IDs and build metadata that
// differ between machines; everything else must match byte for byte.
func normalizeAgentContext(data []byte) []byte {
	data = commitField.ReplaceAll(data, []byte(`"$1": "<commit>"`))
	return toolField.ReplaceAll(data, []byte(`"tool": "<tool>"`))
}

func checkGolden(t *testing.T, name string, run agentRun) {
	t.Helper()
	// A second run of the same review must be byte-identical.
	got := normalizeAgentContext(run.stdout)
	path := filepath.Join(goldenDir, name+".json")
	if *updateGolden {
		if err := os.MkdirAll(goldenDir, 0750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update to create): %v", err)
	}
	want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
	if !bytes.Equal(got, want) {
		t.Fatalf("agent context differs from %s (run go test -run %s -update):\n%s", path, t.Name(), got)
	}
}

var goldenDir string

func init() {
	wd, err := os.Getwd()
	if err == nil {
		goldenDir = filepath.Join(wd, "testdata", "agent-context")
	}
}

// reviewTwice runs the review twice and requires identical stdout bytes.
func reviewTwice(t *testing.T, args ...string) agentRun {
	t.Helper()
	first := runAgentContext(t, args...)
	second := runAgentContext(t, args...)
	if !bytes.Equal(first.stdout, second.stdout) {
		t.Fatalf("agent context is not deterministic:\nfirst:\n%s\nsecond:\n%s", first.stdout, second.stdout)
	}
	return first
}

func writeTrusted(t *testing.T, config string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "trusted.json")
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

var (
	agentOld    = time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)
	agentRecent = time.Date(2026, 5, 30, 12, 0, 0, 0, time.UTC)
)

func TestAgentContextOneLineEdit(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	page := "# Install\nDownload the archive.\n\n## Configure\nSet the token.\nRestart the service.\n\n## Upgrade\nRun the installer again.\n"
	repo.Commit(agentOld, "base", map[string]string{"docs/guide.md": page, "docs/other.md": "# Other\nUnrelated.\n"})
	repo.Commit(agentRecent, "edit", map[string]string{
		"docs/guide.md": strings.Replace(page, "Restart the service.", "Reload the service.", 1),
		"main.go":       "package main\n",
	})
	config := writeTrusted(t, `{"content_dir":"docs","profile":"markdown"}`)
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--config", config)
	if run.err != nil {
		t.Fatalf("review: %v\n%s", run.err, run.stderr)
	}
	doc := run.doc
	if doc.Status != report.AgentStatusReviewed || len(doc.Files) != 1 {
		t.Fatalf("unexpected review: %s", run.stdout)
	}
	file := doc.Files[0]
	if len(file.TouchedSections) != 1 || file.TouchedSections[0].Title != "Configure" ||
		len(file.UntouchedSections) != 2 || !file.UntouchedSections[0].AgeEvidence.EffectiveIsStale {
		t.Fatalf("touched and untouched sections are not separated: %+v", file)
	}
	if !bytes.Contains(run.stderr, []byte("Review report generated")) {
		t.Fatalf("status messages should go to stderr, got:\n%s", run.stderr)
	}
	checkGolden(t, "one-line-edit", run)
}

func TestAgentContextSnippetOnlyChange(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(agentOld, "base", map[string]string{
		"docs.json":           `{"name":"Fixture","navigation":{"pages":["docs/guide"]}}`,
		"docs/guide.mdx":      "# Guide\nIntro.\n\n## Setup\n<Snippet file=\"setup.mdx\" />\n",
		"docs/reference.mdx":  "import Setup from \"/snippets/setup.mdx\";\n\n# Reference\n<Setup />\n",
		"snippets/setup.mdx":  "Install version 1.\n",
		"snippets/unused.mdx": "Nobody includes this.\n",
	})
	repo.Commit(agentRecent, "update snippet", map[string]string{
		"snippets/setup.mdx":  "Install version 2.\n",
		"snippets/unused.mdx": "Still unused.\n",
	})
	config := writeTrusted(t, `{"content_dir":"docs","profile":"mintlify"}`)
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--config", config)
	if run.err != nil {
		t.Fatalf("review: %v\n%s", run.err, run.stderr)
	}
	doc := run.doc
	if doc.Status != report.AgentStatusReviewed || len(doc.Files) != 0 || doc.SnippetImpact.Status != "collected" ||
		len(doc.SnippetImpact.Snippets) != 1 || doc.SnippetImpact.Snippets[0].Head.PageCount != 2 {
		t.Fatalf("unexpected snippet-only review: %s", run.stdout)
	}
	checkGolden(t, "snippet-only", run)
}

func TestAgentContextDeletion(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(agentOld, "base", map[string]string{
		"docs/legacy.md": "# Legacy API\nDeprecated.\n\n## Migration\nUse the new API.\n",
		"docs/keep.md":   "# Keep\nStays.\n",
	})
	if err := os.Remove(repo.Path("docs/legacy.md")); err != nil {
		t.Fatal(err)
	}
	repo.Commit(agentRecent, "remove legacy page", nil)
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs")
	if run.err != nil {
		t.Fatalf("review: %v\n%s", run.err, run.stderr)
	}
	doc := run.doc
	if doc.Status != report.AgentStatusReviewed || len(doc.Files) != 1 || doc.Files[0].Status != "deleted" ||
		doc.Files[0].FileID != nil || len(doc.Files[0].RemovedSections) != 2 || doc.Comparison.Counts.Removed != 2 {
		t.Fatalf("unexpected deletion review: %s", run.stdout)
	}
	checkGolden(t, "deletion", run)
}

// History that the review can see only in part makes it incomplete. A Hugo
// shortcode that reads build-generated data is the common real case: the
// data file is not committed, so the page's history is partial and the
// section's effective date is unproven.
func TestAgentContextIncompleteHistory(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	page := "# Install\nDownload the archive.\n\n## Versions\n{{< versions >}}\n"
	repo.Commit(agentOld, "base", map[string]string{
		"hugo.toml":                        "title = \"Fixture\"\n",
		"layouts/shortcodes/versions.html": "<p>Latest: {{ .Site.Data.versions.latest }}</p>\n",
		"content/install.md":               page,
	})
	repo.Commit(agentRecent, "edit", map[string]string{
		"content/install.md": strings.Replace(page, "{{< versions >}}", "Pick a release.\n{{< versions >}}", 1),
	})
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "content")
	if run.err != nil {
		t.Fatalf("review: %v\n%s", run.err, run.stderr)
	}
	doc := run.doc
	if doc.Status != report.AgentStatusIncomplete || doc.Selection.Profile != "hugo" || doc.Coverage.FilesPartialHistory != 1 ||
		!slices.Contains(doc.Coverage.IncompleteReasons, "history_partial") || doc.Files[0].HistoryStatus != "partial" {
		t.Fatalf("expected incomplete history: %s", run.stdout)
	}
	checkGolden(t, "incomplete-history", run)
}

// A shallow clone is the common way CI loses all history. Review refuses it
// rather than dating every line to the tip, and the failure is still one
// document with a stable code.
func TestAgentContextShallowHistory(t *testing.T) {
	pinReviewClock(t)
	origin := testutil.NewRepo(t)
	origin.Commit(agentOld, "base", map[string]string{"docs/guide.md": "# Guide\nOld.\n"})
	origin.Commit(agentRecent, "edit", map[string]string{"docs/guide.md": "# Guide\nNew.\n"})
	clone := filepath.Join(t.TempDir(), "clone")
	url := "file://" + filepath.ToSlash(origin.Dir)
	if !strings.HasPrefix(filepath.ToSlash(origin.Dir), "/") {
		url = "file:///" + filepath.ToSlash(origin.Dir) // a Windows drive path
	}
	cmd := exec.Command("git", "clone", "-q", "--depth", "1", url, clone)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("shallow clone: %v\n%s", err, out)
	}
	t.Chdir(clone)
	run := reviewTwice(t, "--base", "HEAD", "--head", "HEAD", "--content-dir", "docs")
	// main prints the returned error on stderr; stdout has only the document.
	if run.err == nil || !strings.Contains(run.err.Error(), "fetch-depth: 0") || run.doc.Status != report.AgentStatusFailed ||
		run.doc.Error == nil || run.doc.Error.Code != "shallow_history" {
		t.Fatalf("expected a shallow_history failure document, err=%v\n%s\n%s", run.err, run.stdout, run.stderr)
	}
	checkGolden(t, "shallow-history-failure", run)
}

// An include that resolves to nothing leaves the effective date unproven.
func TestAgentContextIncompleteDependency(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(agentOld, "base", map[string]string{
		"docs.json":      `{"name":"Fixture","navigation":{"pages":["docs/guide"]}}`,
		"docs/guide.mdx": "# Guide\nIntro.\n",
	})
	repo.Commit(agentRecent, "add include", map[string]string{
		"docs/guide.mdx": "# Guide\nIntro.\n<Snippet file=\"missing.mdx\" />\n",
	})
	config := writeTrusted(t, `{"content_dir":"docs","profile":"mintlify"}`)
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--config", config)
	if run.err != nil {
		t.Fatalf("review: %v\n%s", run.err, run.stderr)
	}
	doc := run.doc
	if doc.Status != report.AgentStatusIncomplete || doc.Coverage.Complete ||
		!strings.Contains(strings.Join(doc.Coverage.IncompleteReasons, ","), "dependency_evidence_incomplete") {
		t.Fatalf("expected incomplete evidence: %s", run.stdout)
	}
	checkGolden(t, "incomplete-dependency", run)
}

func TestAgentContextNoDocumentationChanges(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(agentOld, "base", map[string]string{"docs/guide.md": "# Guide\nOld.\n", "main.go": "package main\n"})
	repo.Commit(agentRecent, "code only", map[string]string{"main.go": "package main\n\nfunc main() {}\n", "docs/notes.txt": "x\n"})
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs")
	if run.err != nil {
		t.Fatalf("review: %v\n%s", run.err, run.stderr)
	}
	doc := run.doc
	if doc.Status != report.AgentStatusNoChanges || len(doc.Files) != 0 || doc.Selection.ChangedFiles != 2 ||
		doc.Selection.SelectedFiles != 0 || !doc.Coverage.Complete {
		t.Fatalf("unexpected empty review: %s", run.stdout)
	}
	checkGolden(t, "no-documentation-changes", run)
}

func TestAgentContextFailureCodes(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(agentOld, "base", map[string]string{"docs/guide.md": "# Guide\n"})
	runGitIn(t, repo.Dir, "branch", "reviewed")
	runGitIn(t, repo.Dir, "checkout", "-q", "--orphan", "unrelated")
	repo.Commit(agentOld, "orphan", map[string]string{"docs/guide.md": "# Other\n"})
	runGitIn(t, repo.Dir, "checkout", "-q", "reviewed")
	for _, tc := range []struct {
		name string
		args []string
		code string
	}{
		{"missing head", []string{"--base", "HEAD"}, "invalid_arguments"},
		{"unknown revision", []string{"--base", "no-such-ref", "--head", "HEAD"}, "revision_unresolved"},
		{"bad config", []string{"--base", "HEAD", "--head", "HEAD", "--config", filepath.Join(t.TempDir(), "absent.json")}, "configuration_invalid"},
		{"missing content", []string{"--base", "HEAD", "--head", "HEAD", "--content-dir", "nowhere"}, "configuration_invalid"},
		{"unrelated histories", []string{"--base", "unrelated", "--head", "HEAD"}, "merge_base_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := runAgentContext(t, tc.args...)
			if run.err == nil || run.doc.Status != report.AgentStatusFailed || run.doc.Error.Code != tc.code {
				t.Fatalf("expected %s failure, err=%v\n%s", tc.code, run.err, run.stdout)
			}
		})
	}
	// Without --agent-context, failures keep the existing contract: no stdout.
	var stdout, stderr bytes.Buffer
	if err := runArgs([]string{"review", "--base", "no-such-ref", "--head", "HEAD"}, &stdout, &stderr); err == nil || stdout.Len() != 0 {
		t.Fatalf("plain review failure wrote stdout: %v %q", err, stdout.String())
	}
}

// review.json is still written in agent context mode and comparison.json
// still follows --compare, not the agent context.
func TestAgentContextKeepsReviewReports(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(agentOld, "base", map[string]string{"docs/guide.md": "# Guide\nOld.\n"})
	repo.Commit(agentRecent, "edit", map[string]string{"docs/guide.md": "# Guide\nNew.\n"})
	for _, compare := range []bool{false, true} {
		output := t.TempDir()
		args := []string{"review", "--agent-context", "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs", "--output-dir", output}
		if compare {
			args = append(args, "--compare")
		}
		var stdout, stderr bytes.Buffer
		if err := runArgs(args, &stdout, &stderr); err != nil {
			t.Fatalf("review: %v\n%s", err, stderr.String())
		}
		if _, err := os.Stat(filepath.Join(output, "review.json")); err != nil {
			t.Fatalf("review.json not written: %v", err)
		}
		_, err := os.Stat(filepath.Join(output, "comparison.json"))
		if compare != (err == nil) {
			t.Fatalf("comparison.json presence = %v with --compare=%v", err == nil, compare)
		}
		if compare && !bytes.Contains(stderr.Bytes(), []byte("Comparison report generated")) {
			t.Fatalf("comparison notice missing from stderr:\n%s", stderr.String())
		}
	}
}

func runGitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}
