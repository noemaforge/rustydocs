package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/noemaforge/rustydocs/internal/report"
	"github.com/noemaforge/rustydocs/internal/testutil"
)

// These reviews reproduce the #104 review findings end to end. Incomplete
// must mean a gap in the evidence about this change, never noise from
// elsewhere in the tree, and never hide a gap that is real.

func moveFile(t *testing.T, repo *testutil.Repo, from, to string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(repo.Path(to)), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(repo.Path(from), repo.Path(to)); err != nil {
		t.Fatal(err)
	}
}

func agentFile(t *testing.T, run agentRun, path string) report.AgentFile {
	t.Helper()
	for _, f := range run.doc.Files {
		if f.Path == path {
			return f
		}
	}
	t.Fatalf("no file %q in:\n%s", path, run.stdout)
	return report.AgentFile{}
}

func titles(sections []report.AgentSection) []string {
	out := []string{}
	for _, s := range sections {
		out = append(out, s.Title)
	}
	return out
}

// A renamed page whose only edit removed a line still names the section
// that lost text, and its sections are paired rather than listed as removed.
func TestAgentContextRenameWithRemovedLine(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	page := "# A\nline1\nline2\nline3\nline4\nline5\nWARNING: never run as root.\nline7\n\n## B\nb1\nb2\nb3\nb4\n"
	repo.Commit(agentOld, "base", map[string]string{"docs/old.md": page})
	moveFile(t, repo, "docs/old.md", "docs/new.md")
	repo.Commit(agentRecent, "rename", map[string]string{"docs/new.md": strings.Replace(page, "WARNING: never run as root.\n", "", 1)})
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs")
	if run.err != nil {
		t.Fatalf("review: %v\n%s", run.err, run.stderr)
	}
	file := agentFile(t, run, "docs/new.md")
	if run.doc.Status != report.AgentStatusReviewed || file.Status != "renamed" || file.OldPath != "docs/old.md" ||
		!slices.Equal(titles(file.TouchedSections), []string{"A"}) || !slices.Contains(file.TouchedSections[0].Touch.By, "removed_lines") ||
		len(file.TouchedSections[0].Touch.ChangedLines) != 0 || len(file.RemovedSections) != 0 {
		t.Fatalf("renamed page with a removed line:\n%s", run.stdout)
	}
	for _, s := range append(file.TouchedSections, file.UntouchedSections...) {
		if s.Comparison == nil || s.Comparison.Status != "renamed" {
			t.Fatalf("section %q not paired with its old path: %+v", s.Title, s.Comparison)
		}
	}
	if file.UntouchedSections[0].Comparison.Change != "unchanged" || file.TouchedSections[0].Comparison.Change != "direct" {
		t.Fatalf("paired changes: %s", run.stdout)
	}
}

// Duplicate headings elsewhere on a changed page do not make the review
// incomplete, and are not reported as removed.
func TestAgentContextDuplicateHeadingsOutsideTheDiff(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	page := "# Guide\nintro\n\n## Note\nx\n\n## Note\ny\n\n## Other\nz\n"
	repo.Commit(agentOld, "base", map[string]string{"docs/g.md": page})
	repo.Commit(agentRecent, "edit", map[string]string{"docs/g.md": strings.Replace(page, "z\n", "z changed\n", 1)})
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs")
	file := agentFile(t, run, "docs/g.md")
	if run.doc.Status != report.AgentStatusReviewed || !slices.Equal(run.doc.Coverage.Caveats, []string{"comparison_partial"}) ||
		len(file.RemovedSections) != 0 || !slices.Equal(titles(file.TouchedSections), []string{"Other"}) {
		t.Fatalf("duplicate headings outside the diff:\n%s", run.stdout)
	}
	// Editing one of the duplicates is a real comparison gap.
	repo.Commit(agentRecent, "edit duplicate", map[string]string{"docs/g.md": strings.Replace(page, "y\n", "y changed\n", 1)})
	run = runAgentContext(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs")
	if run.doc.Status != report.AgentStatusIncomplete || !slices.Equal(run.doc.Coverage.IncompleteReasons, []string{"comparison_partial"}) {
		t.Fatalf("edited duplicate heading:\n%s", run.stdout)
	}
}

func TestAgentContextFrontmatterEdits(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(agentOld, "base", map[string]string{
		"docs/fm.md":    "---\ntitle: Old\n---\n\n# Guide\nintro\n",
		"docs/nohdr.md": "---\ntitle: X\n---\nbody line\nmore\n",
		"docs/pre.md":   "pre text\n\n# H\nbody\n",
		"docs/stub.md":  "---\ntitle: Stub\n---\n",
	})
	repo.Commit(agentRecent, "edit", map[string]string{
		"docs/fm.md":    "---\ntitle: New\n---\n\n# Guide\nintro\n",
		"docs/nohdr.md": "---\ntitle: Y\n---\nbody line\nmore\n",
		"docs/pre.md":   "pre text changed\n\n# H\nbody\n",
		"docs/stub.md":  "---\ntitle: Stub page\n---\n",
	})
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs")
	if run.doc.Status != report.AgentStatusReviewed {
		t.Fatalf("frontmatter edits:\n%s", run.stdout)
	}
	for _, tc := range []struct {
		path        string
		frontmatter bool
		touched     []string
	}{
		{"docs/fm.md", true, []string{}},
		{"docs/nohdr.md", true, []string{}},
		{"docs/pre.md", false, []string{"(preamble)"}},
		// A page that is only frontmatter has one section covering it.
		{"docs/stub.md", false, []string{"(no header)"}},
	} {
		file := agentFile(t, run, tc.path)
		if file.FrontmatterChanged != tc.frontmatter || !slices.Equal(titles(file.TouchedSections), tc.touched) {
			t.Errorf("%s: frontmatter_changed=%v touched=%v", tc.path, file.FrontmatterChanged, titles(file.TouchedSections))
		}
	}
}

// A page renamed out of the content directory is reported with its old path
// and its merge-base sections; one renamed into it is reviewed as added.
func TestAgentContextPagesCrossingTheContentDir(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(agentOld, "base", map[string]string{"docs/keep.md": "# Keep\nk\n", "docs/legacy.md": "# Legacy\ntext\n\n## Sub\nmore\n"})
	moveFile(t, repo, "docs/legacy.md", "archive/legacy.md")
	repo.Commit(agentRecent, "archive", nil)
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs")
	file := agentFile(t, run, "archive/legacy.md")
	if run.doc.Status != report.AgentStatusReviewed || run.doc.Selection.SelectedFiles != 1 || len(run.doc.Selection.Excluded) != 0 ||
		file.Status != report.AgentFileMovedOut || file.OldPath != "docs/legacy.md" || file.AnalysisStatus != "not_applicable" ||
		len(file.RemovedSections) != 2 || file.RemovedSections[0].Status != "removed" || file.RemovedSections[0].Reason != "" {
		t.Fatalf("page moved out of the content directory:\n%s", run.stdout)
	}

	moveFile(t, repo, "archive/legacy.md", "docs/legacy2.md")
	repo.Commit(agentRecent, "restore", nil)
	run = reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs")
	file = agentFile(t, run, "docs/legacy2.md")
	if run.doc.Status != report.AgentStatusReviewed || file.Status != report.AgentFileMovedIn || file.OldPath != "archive/legacy.md" ||
		!slices.Equal(titles(file.TouchedSections), []string{"Legacy", "Sub"}) || file.TouchedSections[0].Comparison.Status != "added" ||
		len(file.ChangedLines) != 1 || file.ChangedLines[0].Start != 1 || file.ChangedLines[0].End != 5 {
		t.Fatalf("page moved into the content directory:\n%s", run.stdout)
	}
}

// A broken include on an unrelated page limits snippet coverage, but cannot
// hide a consumer of this change: a caveat, not an incomplete review.
func TestAgentContextUnrelatedSnippetCoverage(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(agentOld, "base", map[string]string{
		"docs.json":      `{"name":"Fixture","navigation":{"pages":["docs/guide"]}}`,
		"docs/guide.mdx": "# Guide\nIntro.\n\n## Setup\nText.\n",
		"docs/other.mdx": "# Other\n<Snippet file=\"missing.mdx\" />\n",
	})
	repo.Commit(agentRecent, "edit", map[string]string{"docs/guide.mdx": "# Guide\nIntro changed.\n\n## Setup\nText.\n"})
	repo.Commit(agentRecent, "code", map[string]string{"main.go": "package main\n"})
	config := writeTrusted(t, `{"content_dir":"docs","profile":"mintlify"}`)
	for _, tc := range []struct {
		name, base, head string
		extra            []string
		status, caveat   string
	}{
		{"page edit", "HEAD~2", "HEAD~1", nil, report.AgentStatusReviewed, "snippet_impact_partial"},
		{"code only", "HEAD~1", "HEAD", nil, report.AgentStatusNoChanges, "snippet_impact_partial"},
		{"code only, impact disabled", "HEAD~1", "HEAD", []string{"--snippet-impact=false"}, report.AgentStatusNoChanges, "snippet_impact_disabled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := runAgentContext(t, append([]string{"--base", tc.base, "--head", tc.head, "--config", config}, tc.extra...)...)
			if run.err != nil || run.doc.Status != tc.status || !run.doc.Coverage.Complete || !slices.Equal(run.doc.Coverage.Caveats, []string{tc.caveat}) {
				t.Fatalf("err=%v\n%s", run.err, run.stdout)
			}
		})
	}
	// Changing a snippet with impact disabled leaves its consumers unknown.
	repo.Commit(agentRecent, "snippet", map[string]string{"snippets/setup.mdx": "Install.\n"})
	run := runAgentContext(t, "--base", "HEAD^", "--head", "HEAD", "--config", config, "--snippet-impact=false")
	if run.doc.Status != report.AgentStatusIncomplete || !slices.Equal(run.doc.Coverage.IncompleteReasons, []string{"snippet_impact_disabled"}) {
		t.Fatalf("disabled snippet impact for a changed snippet:\n%s", run.stdout)
	}
}

// Hugo's component pattern captures every capitalised tag. Those unresolved
// captures are not broken includes, so they never make a review incomplete.
func TestAgentContextHugoComponents(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(agentOld, "base", map[string]string{
		"hugo.toml":                    "title = \"x\"\n",
		"layouts/shortcodes/note.html": "<b>note</b>\n",
		"content/other.md":             "# Other\n{{< note >}}\n",
		"content/page.mdx":             "# Page\nText.\n<Card title=\"x\" />\n\n## Card\n<Card title=\"y\" />\n",
	})
	repo.Commit(agentRecent, "edit", map[string]string{"content/page.mdx": "# Page\nText changed.\n<Card title=\"x\" />\n\n## Card\n<Card title=\"y\" />\n"})
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "content")
	if run.err != nil || run.doc.Selection.Profile != "hugo" || run.doc.Status != report.AgentStatusReviewed ||
		!slices.Contains(run.doc.Coverage.Caveats, "dependency_evidence_incomplete") || run.doc.Coverage.SectionsWithIncompleteDependencies != 0 {
		t.Fatalf("hugo components: err=%v\n%s", run.err, run.stdout)
	}
	// The section still says its own dependency evidence is incomplete.
	if !agentFile(t, run, "content/page.mdx").TouchedSections[0].AgeEvidence.DependencyEvidenceIncomplete {
		t.Fatalf("per-section evidence hidden:\n%s", run.stdout)
	}
}

// Every argument error in agent context mode is a document on stdout,
// whatever the flag order; usage stays on stderr.
func TestAgentContextArgumentErrors(t *testing.T) {
	for _, argv := range [][]string{
		{"--no-such-flag", "--agent-context"},
		{"--agent-context", "--no-such-flag"},
		{"-agent-context", "-h"},
		{"-h", "--agent-context"},
		{"--snippet-impact=maybe", "--agent-context=true"},
		{"--agent-context=maybe"},
		{"--base", "x", "--agent-context", "--base"},
		{"--config", "trusted.json", "--agent-context=1", "--compare=nope"},
	} {
		var stdout, stderr bytes.Buffer
		err := runArgs(append([]string{"review"}, argv...), &stdout, &stderr)
		var doc report.AgentContext
		if decodeErr := json.Unmarshal(stdout.Bytes(), &doc); err == nil || decodeErr != nil ||
			doc.Status != report.AgentStatusFailed || doc.Error.Code != "invalid_arguments" {
			t.Errorf("%v: err=%v, stdout:\n%s", argv, err, stdout.String())
		}
		if !strings.Contains(stderr.String(), "Usage") && !strings.Contains(stderr.String(), "-agent-context") {
			t.Errorf("%v: usage missing from stderr:\n%s", argv, stderr.String())
		}
	}
	// Without agent context mode, or after the flag terminator or a value
	// that consumes it, an argument error writes nothing to stdout.
	for _, argv := range [][]string{
		{"--no-such-flag"},
		{"--agent-context=false", "--no-such-flag"},
		{"--no-such-flag", "--agent-context", "--agent-context=0"},
		{"--", "--agent-context", "--no-such-flag"},
		{"--base", "--agent-context", "--no-such-flag"},
		{"positional", "--agent-context"},
	} {
		var stdout, stderr bytes.Buffer
		if err := runArgs(append([]string{"review"}, argv...), &stdout, &stderr); err == nil || stdout.Len() != 0 {
			t.Errorf("%v: err=%v stdout=%q", argv, err, stdout.String())
		}
	}
}
