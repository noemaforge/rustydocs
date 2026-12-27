package main

import (
	"bytes"
	"encoding/json"
	"flag"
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

// Snippet-impact limitations matter only when a changed path could be a
// supporting file. With a Mintlify project root at the repository root, a
// code-only change is not a plausible include target, so neither a disabled
// scan nor a partial one (an unresolved include, a symlink under the content
// dir) makes its review incomplete; a changed snippet still does.
func TestAgentContextUnrelatedSnippetCoverage(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(agentOld, "base", map[string]string{
		"docs.json":      `{"name":"Fixture","navigation":{"pages":["docs/guide"]}}`,
		"main.go":        "package main\n",
		"docs/guide.mdx": "# Guide\nIntro.\n\n## Setup\nText.\n",
		"docs/other.mdx": "# Other\n<Snippet file=\"missing.mdx\" />\n",
	})
	repo.Commit(agentRecent, "edit", map[string]string{"docs/guide.mdx": "# Guide\nIntro changed.\n\n## Setup\nText.\n"})
	// A symlink in scope may hide consumers of a changed snippet; a page edit
	// is itself a possible snippet, so it is reviewed before the link exists.
	symlinked := os.Symlink("guide.mdx", repo.Path("docs/link.mdx")) == nil
	repo.Commit(agentRecent, "link", nil)
	repo.Commit(agentRecent, "code", map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	config := writeTrusted(t, `{"content_dir":"docs","profile":"mintlify"}`)
	for _, tc := range []struct {
		name, base, head string
		extra            []string
		status, caveat   string
	}{
		{"page edit", "HEAD~3", "HEAD~2", nil, report.AgentStatusReviewed, "snippet_impact_partial"},
		{"code only", "HEAD~1", "HEAD", nil, report.AgentStatusNoChanges, "snippet_impact_partial"},
		{"code only, impact disabled", "HEAD~1", "HEAD", []string{"--snippet-impact=false"}, report.AgentStatusNoChanges, "snippet_impact_disabled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := runAgentContext(t, append([]string{"--base", tc.base, "--head", tc.head, "--config", config}, tc.extra...)...)
			if run.err != nil || run.doc.Status != tc.status || !run.doc.Coverage.Complete || !slices.Equal(run.doc.Coverage.Caveats, []string{tc.caveat}) {
				t.Fatalf("err=%v\n%s", run.err, run.stdout)
			}
			if symlinked && tc.name == "code only" && !slices.ContainsFunc(run.doc.SnippetImpact.Head.Limitations, func(l string) bool { return strings.Contains(l, "Symbolic links") }) {
				t.Fatalf("symlink limitation missing:\n%s", run.stdout)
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
		// fs.Parse stops at the first rejected argument, so a later
		// occurrence cannot switch off the mode in effect there.
		{"--agent-context=maybe", "--agent-context=false"},
		{"--agent-context", "--bogus", "--agent-context=false"},
		{"--agent-context", "--compare=nope", "--agent-context=0"},
		// Bad flag syntax is rejected like an unknown flag.
		{"-=x", "--agent-context"},
		{"--=x", "--agent-context"},
		{"---x", "--agent-context"},
		{"--agent-context", "---x", "--agent-context=false"},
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
		{"-=x"},
		{"-=x", "--agent-context", "--agent-context=0"},
	} {
		var stdout, stderr bytes.Buffer
		if err := runArgs(append([]string{"review"}, argv...), &stdout, &stderr); err == nil || stdout.Len() != 0 {
			t.Errorf("%v: err=%v stdout=%q", argv, err, stdout.String())
		}
	}
}

// The pre-scan reads argv the way fs.Parse does and, past the first
// argument fs.Parse rejects, only adds requests: the mode in effect where
// parsing stopped is kept.
func TestAgentContextRequested(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.String("base", "", "")
	fs.Bool("compare", false, "")
	fs.Bool("agent-context", false, "")
	fs.Int("days", 0, "")
	for _, tc := range []struct {
		argv []string
		want bool
	}{
		{nil, false},
		{[]string{"--agent-context"}, true},
		{[]string{"-agent-context=true"}, true},
		{[]string{"--agent-context", "--agent-context=false"}, false},
		{[]string{"--agent-context=0", "--agent-context"}, true},
		{[]string{"--agent-context=maybe"}, true},
		{[]string{"--agent-context=maybe", "--agent-context=false"}, true},
		{[]string{"--agent-context", "--bogus", "--agent-context=false"}, true},
		{[]string{"--agent-context", "--compare=nope", "--agent-context=false"}, true},
		{[]string{"--agent-context", "--days=x", "--agent-context=false"}, true},
		{[]string{"--agent-context", "--days", "x", "--agent-context=false"}, true},
		{[]string{"--agent-context", "--days", "7", "--agent-context=false"}, false},
		{[]string{"--agent-context=false", "--bogus"}, false},
		{[]string{"--bogus", "--agent-context"}, true},
		{[]string{"--bogus", "--agent-context", "--agent-context=0"}, false},
		{[]string{"--agent-context", "--base"}, true},
		{[]string{"--base", "--agent-context"}, false},
		{[]string{"--base", "x", "--agent-context"}, true},
		{[]string{"--", "--agent-context"}, false},
		{[]string{"positional", "--agent-context"}, false},
		{[]string{"---agent-context"}, false},
		{[]string{"--agent-context", "-=x", "--agent-context=false"}, true},
		{[]string{"-=x", "--agent-context"}, true},
		{[]string{"--=x", "--agent-context"}, true},
		{[]string{"---x", "--agent-context"}, true},
		{[]string{"---agent-context", "--agent-context"}, true},
		{[]string{"-=x", "--agent-context", "--agent-context=0"}, false},
	} {
		if got := agentContextRequested(fs, tc.argv); got != tc.want {
			t.Errorf("%q: got %v, want %v", tc.argv, got, tc.want)
		}
	}
}

// A page's history is partial when one section uses a supporting file that
// is unavailable. Editing another section is still a complete review of the
// change: the page-level status is a caveat, and so is the comparison row it
// taints. Editing the section that uses the file is a real gap.
func TestAgentContextHistoryGapInAnotherSection(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	page := "# Install\n\nDownload.\n\n## Versions\n\n{{< versions >}}\n\n## Other\n\nother text\n"
	repo.Commit(agentOld, "base", map[string]string{
		"hugo.toml":                        "title = \"x\"\n",
		"layouts/shortcodes/versions.html": "<p>{{ .Site.Data.versions.latest }}</p>\n",
		"content/install.md":               page,
	})
	page = strings.Replace(page, "other text", "other text changed", 1)
	repo.Commit(agentRecent, "edit other", map[string]string{"content/install.md": page})
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "content")
	file := agentFile(t, run, "content/install.md")
	if run.err != nil || run.doc.Status != report.AgentStatusReviewed || len(run.doc.Coverage.IncompleteReasons) != 0 ||
		!slices.Contains(run.doc.Coverage.Caveats, "history_partial") || !slices.Contains(run.doc.Coverage.Caveats, "comparison_partial") ||
		run.doc.Coverage.FilesPartialHistory != 1 || file.HistoryStatus != "partial" ||
		!slices.Equal(titles(file.TouchedSections), []string{"Other"}) {
		t.Fatalf("history gap in an untouched section: err=%v\n%s", run.err, run.stdout)
	}

	repo.Commit(agentRecent, "edit versions", map[string]string{
		"content/install.md": strings.Replace(page, "{{< versions >}}", "Pick one.\n{{< versions >}}", 1),
	})
	run = runAgentContext(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "content")
	file = agentFile(t, run, "content/install.md")
	if run.doc.Status != report.AgentStatusIncomplete || !slices.Contains(run.doc.Coverage.IncompleteReasons, "history_partial") ||
		!slices.Contains(run.doc.Coverage.IncompleteReasons, "comparison_partial") ||
		slices.Contains(run.doc.Coverage.Caveats, "history_partial") || !slices.Equal(titles(file.TouchedSections), []string{"Versions"}) {
		t.Fatalf("history gap in the touched section:\n%s", run.stdout)
	}
	page = strings.Replace(page, "{{< versions >}}", "Pick one.\n{{< versions >}}", 1)

	// A touched section that gains the unavailable file at head, or loses
	// it from the merge base, is compared on incomplete evidence too.
	gained := strings.Replace(page, "Download.", "Download. {{< versions >}}", 1)
	repo.Commit(agentRecent, "gain", map[string]string{"content/install.md": gained})
	run = runAgentContext(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "content")
	file = agentFile(t, run, "content/install.md")
	if run.doc.Status != report.AgentStatusIncomplete || !slices.Contains(run.doc.Coverage.IncompleteReasons, "comparison_partial") ||
		!slices.Contains(run.doc.Coverage.IncompleteReasons, "history_partial") || !slices.Equal(titles(file.TouchedSections), []string{"Install"}) {
		t.Fatalf("touched section gains the unavailable file:\n%s", run.stdout)
	}
	repo.Commit(agentRecent, "lose", map[string]string{"content/install.md": page})
	run = runAgentContext(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "content")
	file = agentFile(t, run, "content/install.md")
	if run.doc.Status != report.AgentStatusIncomplete || !slices.Contains(run.doc.Coverage.IncompleteReasons, "comparison_partial") ||
		!slices.Equal(titles(file.TouchedSections), []string{"Install"}) {
		t.Fatalf("touched section loses the unavailable file:\n%s", run.stdout)
	}
}

// The path resolver resolves nothing outside the project root, so a changed
// file there cannot be a supporting file even with a reusable extension.
func TestAgentContextSupportCandidatesOutsideProjectRoot(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(agentOld, "base", map[string]string{
		"docs/docs.json":         `{"$schema":"https://mintlify.com/docs.json","name":"x"}`,
		"docs/guide.mdx":         "# Guide\n<Snippet file=\"note.mdx\" />\n",
		"docs/snippets/note.mdx": "Note.\n",
	})
	repo.Commit(agentRecent, "readme", map[string]string{"README.md": "# Project\n"})
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs", "--snippet-impact=false")
	if run.err != nil || run.doc.Selection.Profile != "mintlify" || run.doc.Status != report.AgentStatusNoChanges ||
		!slices.Equal(run.doc.Coverage.Caveats, []string{"snippet_impact_disabled"}) {
		t.Fatalf("change outside the project root: err=%v\n%s", run.err, run.stdout)
	}
	// A file inside the root with a reusable extension could still be one.
	repo.Commit(agentRecent, "new snippet", map[string]string{"docs/snippets/unused.mdx": "Unused.\n"})
	run = runAgentContext(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs", "--snippet-impact=false")
	if run.doc.Status != report.AgentStatusIncomplete || !slices.Equal(run.doc.Coverage.IncompleteReasons, []string{"snippet_impact_disabled"}) {
		t.Fatalf("change inside the project root:\n%s", run.stdout)
	}
	// So could one outside the snippet directories, but not a code file.
	for _, tc := range []struct {
		path   string
		status string
	}{
		{"docs/shared/unused.mdx", report.AgentStatusIncomplete},
		{"docs/tools/gen.go", report.AgentStatusNoChanges},
	} {
		repo.Commit(agentRecent, tc.path, map[string]string{tc.path: "x\n"})
		run = runAgentContext(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs", "--snippet-impact=false")
		reasons := []string{}
		if tc.status == report.AgentStatusIncomplete {
			reasons = []string{"snippet_impact_disabled"}
		}
		if run.doc.Status != tc.status || !slices.Equal(run.doc.Coverage.IncompleteReasons, reasons) {
			t.Fatalf("%s:\n%s", tc.path, run.stdout)
		}
	}
}

// <Snippet file="…" /> resolves a file of any extension inside the project
// root, so a changed snippet without a reusable extension is still a possible
// supporting file when snippet impact is off, and an observed one when it is on.
func TestAgentContextSupportCandidateAnyExtension(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(agentOld, "base", map[string]string{
		"docs/docs.json":           `{"$schema":"https://mintlify.com/docs.json","name":"x"}`,
		"docs/guide.mdx":           "# Guide\n\nIntro.\n\n## Table\n\n<Snippet file=\"table.html\" />\n",
		"docs/snippets/table.html": "<table></table>\n",
	})
	repo.Commit(agentRecent, "edit table", map[string]string{"docs/snippets/table.html": "<table><tr></tr></table>\n"})
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs", "--snippet-impact=false")
	if run.err != nil || run.doc.Status != report.AgentStatusIncomplete ||
		!slices.Equal(run.doc.Coverage.IncompleteReasons, []string{"snippet_impact_disabled"}) {
		t.Fatalf("changed .html snippet with snippet impact off: err=%v\n%s", run.err, run.stdout)
	}
	run = runAgentContext(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs")
	if run.err != nil || run.doc.Status != report.AgentStatusReviewed || len(run.doc.SnippetImpact.Snippets) != 1 ||
		run.doc.SnippetImpact.Snippets[0].Path != "docs/snippets/table.html" {
		t.Fatalf("changed .html snippet with snippet impact on: err=%v\n%s", run.err, run.stdout)
	}
}

// Removing a page's whole frontmatter changes the frontmatter only; removing
// body text at the top of the page touches the section that starts there.
// A (preamble) or (no header) section starts right after the frontmatter,
// blank separator lines included, yet adding or removing the frontmatter and
// its separator, or the separator alone, is still a frontmatter edit.
func TestAgentContextRemovalsAtTheTopOfThePage(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(agentOld, "base", map[string]string{
		"docs/a.md": "Lead line.\nSecond lead.\n\n# H\n\nbody\nlast\n",
		"docs/b.md": "---\ntitle: X\n---\n\n# H\n\nbody\n",
		"docs/c.md": "---\ntitle: X\nsummary: Y\n---\n\n# H\n\nbody\n",
		"docs/d.md": "---\ntitle: X\n---\n\nLead.\n\n# H\n\nbody\n",
		"docs/e.md": "---\ntitle: X\n---\n\nFirst line.\nSecond line.\n",
		"docs/f.md": "---\ntitle: X\n---\n\nLead.\n\n# H\n",
		"docs/g.md": "---\ntitle: X\n---\n\nLead.\nMore.\n\n# H\n",
		"docs/h.md": "Lead.\n\n# H\n",
		"docs/i.md": "---\ntitle: X\n---\nLead.\n\n# H\n",
		"docs/j.md": "---\ntitle: X\n---\n",
		"docs/k.md": "---\ntitle: X\n---\n\nFirst line.\n",
		"docs/l.md": "---\ntitle: X\n---\nFirst.\nSecond.\n\n# H\n",
	})
	repo.Commit(agentRecent, "remove", map[string]string{
		"docs/a.md": "Second lead.\n\n# H\n\nbody\nlast\n",
		"docs/b.md": "# H\n\nbody\n",
		"docs/c.md": "---\ntitle: X\n---\n\n# H\n\nbody\n",
		"docs/d.md": "Lead.\n\n# H\n\nbody\n",
		"docs/e.md": "First line.\nSecond line.\n",
		"docs/f.md": "---\ntitle: X\n---\nLead.\n\n# H\n",
		"docs/g.md": "More.\n\n# H\n",
		"docs/h.md": "---\ntitle: X\n---\n\nLead.\n\n# H\n",
		"docs/i.md": "---\ntitle: X\n---\n\nLead.\n\n# H\n",
		"docs/j.md": "---\ntitle: Y\n---\n",
		"docs/k.md": "---\ntitle: X\n---\n\nFirst line.\nAdded.\n",
		"docs/l.md": "---\ntitle: X\n---\nSecond.\n\n# H\n",
	})
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs")
	if run.err != nil || run.doc.Status != report.AgentStatusReviewed {
		t.Fatalf("removals at the top of the page: err=%v\n%s", run.err, run.stdout)
	}
	for _, tc := range []struct {
		path        string
		frontmatter bool
		touched     []string
	}{
		{"docs/a.md", false, []string{"(preamble)"}},
		{"docs/b.md", true, []string{}},
		{"docs/c.md", true, []string{}},
		// Frontmatter and its separator removed: the merge-base (preamble)
		// or (no header) section began on the separator line.
		{"docs/d.md", true, []string{}},
		{"docs/e.md", true, []string{}},
		// Only the separator removed.
		{"docs/f.md", true, []string{}},
		// Body text removed with the frontmatter still touches the section.
		{"docs/g.md", true, []string{"(preamble)"}},
		// The same at head: frontmatter with its separator added, or the
		// separator alone.
		{"docs/h.md", true, []string{}},
		{"docs/i.md", true, []string{}},
		// A page of only frontmatter has one section covering it.
		{"docs/j.md", false, []string{"(no header)"}},
		{"docs/k.md", false, []string{"(no header)"}},
		// The first body line removed right after the frontmatter: the
		// removal is anchored on the closing delimiter, above the first
		// section, and still touches it.
		{"docs/l.md", false, []string{"(preamble)"}},
	} {
		file := agentFile(t, run, tc.path)
		if file.FrontmatterChanged != tc.frontmatter || !slices.Equal(titles(file.TouchedSections), tc.touched) {
			t.Errorf("%s: frontmatter_changed=%v touched=%v", tc.path, file.FrontmatterChanged, titles(file.TouchedSections))
		}
	}
	if by := agentFile(t, run, "docs/l.md").TouchedSections[0].Touch.By; !slices.Contains(by, "removed_lines") {
		t.Errorf("docs/l.md: touched by %v", by)
	}
}

// An MDX import edit is neither frontmatter nor section text. It sets
// imports_changed and touches the sections that use a binding it changed,
// when the comparison shows their dependencies changed. An imports-only page
// has no section the edit can reach, but still reports it.
func TestAgentContextImportEdits(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	page := func(imports, body string) string { return "---\ntitle: x\n---\n\n" + imports + body }
	repo.Commit(agentOld, "base", map[string]string{
		"docs.json":          `{"$schema":"https://mintlify.com/docs.json","name":"x"}`,
		"snippets/a.mdx":     "A snippet\n",
		"snippets/b.mdx":     "B snippet\n",
		"docs/imp.mdx":       page("import A from \"/snippets/a.mdx\"\n", "\n## H\n<A />\n\n## I\nText.\n"),
		"docs/imp2.mdx":      page("import A from \"/snippets/a.mdx\"\n", "\nLead <A />\n\n## H\nbody\n"),
		"docs/imponly.mdx":   page("import A from \"/snippets/a.mdx\"\n", ""),
		"docs/quotes.mdx":    page("import A from \"/snippets/a.mdx\"\n", "\n## H\n<A />\n"),
		"docs/dropped.mdx":   page("import A from \"/snippets/a.mdx\"\nimport B from \"/snippets/b.mdx\"\n", "\n## H\n<A />\n\n## I\n<B />\n"),
		"docs/separator.mdx": page("import A from \"/snippets/a.mdx\"\n", "\n\n## H\n<A />\n"),
	})
	repo.Commit(agentRecent, "imports", map[string]string{
		"docs/imp.mdx":       page("import A from \"/snippets/b.mdx\"\n", "\n## H\n<A />\n\n## I\nText.\n"),
		"docs/imp2.mdx":      page("import A from \"/snippets/b.mdx\"\n", "\nLead <A />\n\n## H\nbody\n"),
		"docs/imponly.mdx":   page("import A from \"/snippets/b.mdx\"\n", ""),
		"docs/quotes.mdx":    page("import A from '/snippets/a.mdx'\n", "\n## H\n<A />\n"),
		"docs/dropped.mdx":   page("import A from \"/snippets/a.mdx\"\n", "\n## H\n<A />\n\n## I\n<B />\n"),
		"docs/separator.mdx": page("import A from \"/snippets/a.mdx\"\n", "\n## H\n<A />\n"),
	})
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs")
	if run.err != nil || run.doc.Selection.Profile != "mintlify" {
		t.Fatalf("import edits: err=%v\n%s", run.err, run.stdout)
	}
	for _, tc := range []struct {
		path    string
		touched []string
	}{
		{"docs/imp.mdx", []string{"H"}},
		// An import in the preamble is still not the preamble's own text.
		{"docs/imp2.mdx", []string{"(preamble)"}},
		{"docs/imponly.mdx", []string{}},
		// Same target, other quotes: nothing the page renders changed.
		{"docs/quotes.mdx", []string{}},
		// B is no longer imported, so <B /> no longer includes a snippet.
		{"docs/dropped.mdx", []string{"I"}},
		// A blank line removed between the import and the first heading.
		{"docs/separator.mdx", []string{}},
	} {
		file := agentFile(t, run, tc.path)
		if file.FrontmatterChanged || !file.ImportsChanged || !slices.Equal(titles(file.TouchedSections), tc.touched) {
			t.Errorf("%s: frontmatter_changed=%v imports_changed=%v touched=%v", tc.path, file.FrontmatterChanged, file.ImportsChanged, titles(file.TouchedSections))
			continue
		}
		if len(tc.touched) > 0 && !slices.Equal(file.TouchedSections[0].Touch.By, []string{"import_changed"}) {
			t.Errorf("%s: touched by %v", tc.path, file.TouchedSections[0].Touch.By)
		}
	}
}

// An import declaration carrying trailing text MDX accepts — a comment, a
// ";" then a comment, a second declaration, an export — is still an import
// declaration: retargeting it sets imports_changed and touches only the
// sections using a binding it changed, by import_changed, and the line is
// never a "(preamble)". The declaration also counts when it follows a
// side-effect import with no semicolon between them.
func TestAgentContextImportTrailingText(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	page := func(imports string) string {
		return "---\ntitle: x\n---\n\n" + imports + "\n## One\n\nUses <A />.\n\n## Two\n\nUses <B />.\n"
	}
	base := map[string]string{
		"docs.json":      `{"$schema":"https://mintlify.com/docs.json","name":"x"}`,
		"snippets/a.mdx": "A snippet\n",
		"snippets/b.mdx": "B snippet\n",
		"snippets/c.mdx": "C snippet\n",
		"snippets/s.css": "p {}\n",
	}
	head := map[string]string{}
	for _, tc := range []struct{ path, before, after string }{
		{"docs/comment.mdx",
			"import A from '/snippets/a.mdx' // shared note\nimport B from '/snippets/b.mdx'\n",
			"import A from '/snippets/c.mdx' // shared note\nimport B from '/snippets/b.mdx'\n"},
		{"docs/semicolon-comment.mdx",
			"import A from '/snippets/a.mdx'; /* shared */ // note\nimport B from '/snippets/b.mdx'\n",
			"import A from '/snippets/c.mdx'; /* shared */ // note\nimport B from '/snippets/b.mdx'\n"},
		{"docs/multi-line.mdx",
			"import {\n  A, // the note\n} from '/snippets/a.mdx' // shared\nimport B from '/snippets/b.mdx'\n",
			"import {\n  A, // the note\n} from '/snippets/c.mdx' // shared\nimport B from '/snippets/b.mdx'\n"},
		{"docs/two-statements.mdx",
			"import A from '/snippets/a.mdx'; import B from '/snippets/b.mdx' // both\n",
			"import A from '/snippets/c.mdx'; import B from '/snippets/b.mdx' // both\n"},
		{"docs/export.mdx",
			"import A from '/snippets/a.mdx'; export const meta = { shared: true }\nimport B from '/snippets/b.mdx'\n",
			"import A from '/snippets/c.mdx'; export const meta = { shared: true }\nimport B from '/snippets/b.mdx'\n"},
		{"docs/side-effect.mdx",
			"import '/snippets/s.css'\nimport A from '/snippets/a.mdx'\nimport B from '/snippets/b.mdx'\n",
			"import '/snippets/s.css'\nimport A from '/snippets/c.mdx'\nimport B from '/snippets/b.mdx'\n"},
	} {
		base[tc.path] = page(tc.before)
		head[tc.path] = page(tc.after)
	}
	repo.Commit(agentOld, "base", base)
	repo.Commit(agentRecent, "retarget A", head)
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs")
	if run.err != nil || run.doc.Selection.Profile != "mintlify" {
		t.Fatalf("import trailing text: err=%v\n%s", run.err, run.stdout)
	}
	for path := range head {
		file := agentFile(t, run, path)
		if file.FrontmatterChanged || !file.ImportsChanged || !slices.Equal(titles(file.TouchedSections), []string{"One"}) {
			t.Errorf("%s: frontmatter_changed=%v imports_changed=%v touched=%v", path, file.FrontmatterChanged, file.ImportsChanged, titles(file.TouchedSections))
			continue
		}
		if by := file.TouchedSections[0].Touch.By; !slices.Equal(by, []string{"import_changed"}) {
			t.Errorf("%s: touched by %v", path, by)
		}
		if untouched := titles(file.UntouchedSections); !slices.Equal(untouched, []string{"Two"}) {
			t.Errorf("%s: untouched %v, want [Two] and no (preamble)", path, untouched)
		}
	}
}

// An edit that leaves every declaration line alone can still change which
// declarations MDX reads: deleting the blank line above an import makes it a
// paragraph's text, and text added after one makes MDX reject the page, so
// nothing on it is bound. imports_changed is set and the sections using a
// binding MDX no longer reads alike are touched by import_changed. An edit
// that leaves the declarations alike reports neither: a blank line added
// between two examples whose template literals hold blank lines and exports
// once made the import above them read differently, and so did a blank line
// deleted next to an import in an expression whose close the lexer is unsure
// of.
func TestAgentContextImportsReadDifferently(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	body := "\n## One\n\nUses <A />.\n\n## Two\n\nUses <B />.\n"
	repo.Commit(agentOld, "base", map[string]string{
		"docs.json":          `{"$schema":"https://mintlify.com/docs.json","name":"x"}`,
		"snippets/a.mdx":     "A snippet\n",
		"snippets/b.mdx":     "B snippet\n",
		"docs/joined.mdx":    "Intro text.\n\nimport A from '/snippets/a.mdx'\n" + body,
		"docs/broken.mdx":    "import A from '/snippets/a.mdx'\nimport B from '/snippets/b.mdx'\n" + body,
		"docs/prose.mdx":     "Intro text.\n\nimport A from '/snippets/a.mdx'\nimport B from '/snippets/b.mdx'\n" + body,
		"docs/code.mdx":      "import A from '/snippets/a.mdx'\n" + body + codeExamples("\n"),
		"docs/uncertain.mdx": "# Title\n\n<Card a={ {x: 1}/2 } b={`\n\nimport B from '/snippets/b.mdx'\n\n`} />\n\n## Body\n\nUses <B />.\n",
		"docs/tentative.mdx": "# Title\n\n{(() => {\n\n  const o = {a: 1}/2\n  return `\n\nimport B from '/snippets/b.mdx'\n\n`\n})()}\n\nimport A from '/snippets/a.mdx'\n\n## Body\n\nUses <A /> and <B />.\n",
	})
	repo.Commit(agentRecent, "edits", map[string]string{
		"docs/code.mdx": "import A from '/snippets/a.mdx'\n" + body + codeExamples("\n\n"),
		// A blank line deleted after, or before, an import in an
		// expression whose close the lexer is unsure of ("}" then "/"):
		// it reads alike, as v0.9.0 read it.
		"docs/uncertain.mdx": "# Title\n\n<Card a={ {x: 1}/2 } b={`\n\nimport B from '/snippets/b.mdx'\n`} />\n\n## Body\n\nUses <B />.\n",
		"docs/tentative.mdx": "# Title\n\n{(() => {\n\n  const o = {a: 1}/2\n  return `\nimport B from '/snippets/b.mdx'\n\n`\n})()}\n\nimport A from '/snippets/a.mdx'\n\n## Body\n\nUses <A /> and <B />.\n",
		// The blank line above the import deleted: it is the intro's text.
		"docs/joined.mdx": "Intro text.\nimport A from '/snippets/a.mdx'\n" + body,
		// JSX after the first import: acorn rejects the block, and MDX the
		// page, so neither A nor B is bound at head.
		"docs/broken.mdx": "import A from '/snippets/a.mdx'; <A />\nimport B from '/snippets/b.mdx'\n" + body,
		"docs/prose.mdx":  "Intro text, edited.\n\nimport A from '/snippets/a.mdx'\nimport B from '/snippets/b.mdx'\n" + body,
	})
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs")
	if run.err != nil || run.doc.Selection.Profile != "mintlify" {
		t.Fatalf("imports read differently: err=%v\n%s", run.err, run.stdout)
	}
	for _, tc := range []struct {
		path     string
		imports  bool
		touched  []string
		byImport []string
	}{
		{"docs/joined.mdx", true, []string{"(preamble)", "One"}, []string{"One"}},
		// Line 1 is no declaration at head: it is the (preamble)'s text,
		// whose <A /> uses a name no longer bound.
		{"docs/broken.mdx", true, []string{"(preamble)", "One", "Two"}, []string{"(preamble)", "One", "Two"}},
		{"docs/prose.mdx", false, []string{"(preamble)"}, nil},
		{"docs/code.mdx", false, []string{"Two"}, nil},
		{"docs/uncertain.mdx", false, []string{"Title"}, nil},
		{"docs/tentative.mdx", false, []string{"Title"}, nil},
	} {
		file := agentFile(t, run, tc.path)
		if file.ImportsChanged != tc.imports || !slices.Equal(titles(file.TouchedSections), tc.touched) {
			t.Errorf("%s: imports_changed=%v touched=%v, want %v %v", tc.path, file.ImportsChanged, titles(file.TouchedSections), tc.imports, tc.touched)
			continue
		}
		var byImport []string
		for _, s := range file.TouchedSections {
			if slices.Contains(s.Touch.By, "import_changed") {
				byImport = append(byImport, s.Title)
			}
		}
		if !slices.Equal(byImport, tc.byImport) {
			t.Errorf("%s: touched by import_changed: %v, want %v", tc.path, byImport, tc.byImport)
		}
	}
}

// Starlight runs imports on .mdx pages alone. On an .md page the same line is
// text of its section, whichever side of a rename it is on.
func TestAgentContextImportLinesOutsideMDX(t *testing.T) {
	pinReviewClock(t)
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	page := func(snippet string) string {
		return "---\ntitle: T\n---\nimport A from './" + snippet + ".mdx'\n\n## One\n\nUses <A />, in a page long enough to be found again as a rename.\n"
	}
	repo.Commit(agentOld, "base", map[string]string{
		"package.json": `{"dependencies":{"@astrojs/starlight":"1"}}`,
		"docs/_a.mdx":  "A\n", "docs/_b.mdx": "B\n",
		"docs/text.md": page("_a"), "docs/run.mdx": page("_a"), "docs/turned.md": page("_a") + "\nTurned.\n",
		"docs/stopped.mdx": page("_a") + "\nStopped.\n",
	})
	if err := os.Remove(repo.Path("docs/turned.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(repo.Path("docs/stopped.mdx"), repo.Path("docs/stopped.md")); err != nil {
		t.Fatal(err)
	}
	repo.Commit(agentRecent, "retarget", map[string]string{
		"docs/text.md": page("_b"), "docs/run.mdx": page("_b"), "docs/turned.mdx": page("_b") + "\nTurned.\n",
	})
	run := reviewTwice(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs")
	if run.err != nil || run.doc.Selection.Profile != "starlight" {
		t.Fatalf("err=%v\n%s", run.err, run.stdout)
	}
	for path, want := range map[string]struct {
		imports bool
		touched []string
	}{
		"docs/text.md":    {false, []string{"(preamble)"}},
		"docs/run.mdx":    {true, []string{"One"}},
		"docs/turned.mdx": {true, []string{"One"}},
		"docs/stopped.md": {true, []string{"One"}}, // renamed, no line changed
	} {
		file := agentFile(t, run, path)
		if got := titles(file.TouchedSections); file.ImportsChanged != want.imports || !slices.Equal(got, want.touched) {
			t.Errorf("%s: imports_changed=%v touched=%v, want %+v", path, file.ImportsChanged, got, want)
		}
	}
}

// codeExamples returns two <Code> examples, as Starlight pages show code,
// whose template literals hold a blank line and an export, separated by sep.
func codeExamples(sep string) string {
	return "\n<Code code={`\nconst a = 1;\n\nexport default a;\n`} />" + sep +
		"<Code code={`\nconst b = 2;\n\nexport const c = b;\n`} />\n\nUses <A />.\n"
}
