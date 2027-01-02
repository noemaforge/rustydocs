package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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

// The repositories of the tests are not the one that a GitHub job checked out,
// and the job's summary is not theirs to write.
func TestMain(m *testing.M) {
	for _, name := range []string{"GITHUB_WORKSPACE", "GITHUB_STEP_SUMMARY"} {
		if err := os.Unsetenv(name); err != nil {
			panic(err)
		}
	}
	os.Exit(m.Run())
}

type cliRun struct {
	stdout, stderr, summary string
	err                     error
}

// runGitHub runs the CLI with a job summary file of its own.
func runGitHub(t *testing.T, args ...string) cliRun {
	t.Helper()
	path := filepath.Join(t.TempDir(), "summary.md")
	t.Setenv("GITHUB_STEP_SUMMARY", path)
	var stdout, stderr bytes.Buffer
	err := runArgs(args, &stdout, &stderr)
	summary, readErr := os.ReadFile(path)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		t.Fatal(readErr)
	}
	return cliRun{stdout.String(), stderr.String(), string(summary), err}
}

// commandLines are the lines of text the GitHub runner reads as commands.
func commandLines(text string) []string {
	commands := []string{}
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if strings.HasPrefix(strings.TrimSpace(line), "::") || strings.Contains(line, "##[") {
			commands = append(commands, line)
		}
	}
	return commands
}

func TestScanPolicy(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(time.Now().AddDate(0, 0, -400), "old", map[string]string{"docs/old.md": "# Old\n\ntext\n"})
	repo.Commit(time.Now().AddDate(0, 0, -120), "middling", map[string]string{"docs/mid.md": "# Mid\n\ntext\n"})
	repo.Commit(time.Now(), "new", map[string]string{"docs/new.md": "# New\n\ntext\n"})
	shallow := filepath.Join(t.TempDir(), "shallow")
	if out, err := exec.Command("git", "clone", "-q", "--depth", "1", "file://"+filepath.ToSlash(repo.Dir), shallow).CombinedOutput(); err != nil {
		t.Skipf("no local shallow clone: %v %s", err, out)
	}
	for _, tt := range []struct {
		name   string
		args   []string
		status int
		want   string
	}{
		{"no policy", nil, 0, ""},
		{"critical", []string{"--fail-on", "critical"}, 3, "1 stale section at severity critical"},
		{"warning", []string{"--fail-on=warning"}, 3, "2 stale sections at severity warning or worse"},
		{"raised threshold", []string{"--fail-on", "warning", "--threshold-days", "900"}, 0, ""},
		{"within limit", []string{"--max-stale-sections", "2"}, 0, ""},
		{"over limit", []string{"--max-stale-sections", "1"}, 3, "2 stale sections, more than the 1 allowed"},
		{"zero limit", []string{"--max-stale-sections=0"}, 3, "more than the 0 allowed"},
		{"both", []string{"--fail-on", "critical", "--max-stale-sections", "0"}, 3, "critical; 2 stale sections"},
		{"bad severity", []string{"--fail-on", "fresh"}, 1, "unknown --fail-on severity"},
		{"bad limit", []string{"--max-stale-sections", "-1"}, 1, "must be non-negative"},
		{"no sections", []string{"--fail-on", "critical", "--file-level-only"}, 1, "file-level-only"},
		{"nothing matched", []string{"--fail-on", "critical", "--extensions", ".txt"}, 1, "no files were analyzed"},
		{"shallow", []string{"--fail-on", "critical", "--content-dir", filepath.Join(shallow, "docs")}, 1, "shallow clone"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			output := t.TempDir()
			run := runGitHub(t, append([]string{"--content-dir", "docs", "--output-dir", output}, tt.args...)...)
			if got := exitStatus(run.err); got != tt.status {
				t.Fatalf("exit status %d, want %d: %v", got, tt.status, run.err)
			}
			if tt.want != "" && !strings.Contains(run.err.Error(), tt.want) {
				t.Errorf("error %q, want %q", run.err, tt.want)
			}
			if _, err := os.Stat(filepath.Join(output, "stale-docs.json")); tt.status == 3 && err != nil {
				t.Errorf("no report from a failed policy: %v", err)
			}
			if commands := commandLines(run.stdout + run.stderr); len(commands) > 0 || run.summary != "" {
				t.Errorf("GitHub output without --github-actions: %q %q", commands, run.summary)
			}
		})
	}
}

func TestScanGitHubActions(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(time.Now().AddDate(0, 0, -400), "old", map[string]string{"docs/old.md": "# Old\n\ntext\n"})
	repo.Commit(time.Now(), "new", map[string]string{"docs/new.md": "# New\n\ntext\n"})
	run := runGitHub(t, "--content-dir", "docs", "--output-dir", t.TempDir(), "--github-actions", "--fail-on", "critical")
	if exitStatus(run.err) != exitPolicyFailed {
		t.Fatalf("exit status %d: %v", exitStatus(run.err), run.err)
	}
	commands := commandLines(run.stdout)
	if len(commands) != 2 || !strings.HasPrefix(commands[0], `::warning file=docs/old.md,line=1,title=Stale section::"Old" was last updated at least 400 days ago`) ||
		commands[1] != "::error::rustydocs: the staleness policy failed: 1 stale section at severity critical" {
		t.Fatalf("commands: %q", commands)
	}
	if !strings.Contains(run.summary, "**Policy failed**") || !strings.Contains(run.stdout, "Stale sections: 1") {
		t.Fatalf("stdout:\n%s\nsummary:\n%s", run.stdout, run.summary)
	}

	// A summary that cannot be written must not hide the annotations.
	t.Setenv("GITHUB_STEP_SUMMARY", t.TempDir())
	var stdout, stderr bytes.Buffer
	if err := runArgs([]string{"--content-dir", "docs", "--output-dir", t.TempDir(), "--github-actions"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "unable to write the job summary") || len(commandLines(stdout.String())) != 1 {
		t.Fatalf("stdout:\n%s", stdout.String())
	}

	// An error before the scan is annotated too.
	run = runGitHub(t, "--content-dir", "missing", "--github-actions")
	if commands := commandLines(run.stdout); exitStatus(run.err) != 1 || len(commands) != 1 || !strings.Contains(commands[0], "content directory does not exist") {
		t.Fatalf("error run: %v %q", run.err, commands)
	}
}

// wasStale is the annotation of an edited section that was 400 days old.
func wasStale(file string, line int, title string) string {
	return fmt.Sprintf("::warning file=%s,line=%d,title=Edited section was stale::Before this change, %q was last updated at least 400 days ago. "+
		"Check that its unchanged text is still accurate.", file, line, title)
}

func TestReviewGitHubActions(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	page := "Opening\nmore\n\n# Page\n\nintro\n\n## Edited\n\none\ntwo\n\n## Trimmed\n\nkeep\ndrop\n\n## Reworded\n\nThe command checks policies and ignore files.\n\n## Replaced\n\nbefore\n\n## Alone\n\nsame\n"
	repo.Commit(time.Now().AddDate(0, 0, -400), "old", map[string]string{
		"docs/page.md": page, "docs/moved.md": "# Moved\n\none\ntwo\nthree\nfour\nfive\n",
	})
	repo.Commit(time.Now().AddDate(0, 0, -5), "recent", map[string]string{"docs/recent.md": "# Recent\n\none\ntwo\n"})
	edited := strings.NewReplacer("more\n", "less\n", "two\n", "2\n", "drop\n", "", "policies and ignore files", "policies, ignore files and findings", "before\n", "after\n").Replace(page)
	if err := os.Rename("docs/moved.md", "docs/target.md"); err != nil {
		t.Fatal(err)
	}
	repo.Commit(time.Now(), "edit", map[string]string{
		"docs/page.md": edited, "docs/recent.md": "# Recent\n\none\n2\n", "docs/target.md": "# Moved\n\none\n2\nthree\nfour\nfive\n",
	})
	args := []string{"review", "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs", "--github-actions"}
	run := runGitHub(t, append(args, "--output-dir", t.TempDir())...)
	if run.err != nil {
		t.Fatal(run.err)
	}
	want := []string{
		wasStale("docs/page.md", 2, "(preamble)"), wasStale("docs/page.md", 11, "Edited"), wasStale("docs/page.md", 15, "Trimmed"),
		// A page can keep a paragraph on one line, so a new line is not new text.
		wasStale("docs/page.md", 19, "Reworded"), wasStale("docs/target.md", 4, "Moved"),
	}
	if got := commandLines(run.stdout); !slices.Equal(got, want) {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	edits, others, found := strings.Cut(run.summary, "**Other stale sections on the changed pages**")
	if !found || !strings.Contains(edits, "Trimmed") || strings.Contains(others, "Trimmed") || !strings.Contains(others, "Alone") || strings.Contains(run.summary, "Replaced") {
		t.Fatalf("summary:\n%s", run.summary)
	}

	// Agent context mode keeps stdout for its document.
	run = runGitHub(t, append(args, "--agent-context", "--output-dir", t.TempDir())...)
	var doc report.AgentContext
	if err := json.Unmarshal([]byte(run.stdout), &doc); run.err != nil || err != nil {
		t.Fatalf("%v %v:\n%s", run.err, err, run.stdout)
	}
	if got := commandLines(run.stderr); !slices.Equal(got, want) {
		t.Fatalf("stderr commands: %q", got)
	}

	// A higher threshold, or an excluded directory, leaves nothing to report.
	for _, extra := range [][]string{{"--threshold-days", "900"}, {"--exclude-dirs", "docs, other"}} {
		if extra[0] == "--exclude-dirs" {
			extra = append(extra, "--content-dir", ".")
		}
		run = runGitHub(t, slices.Concat(args, extra, []string{"--output-dir", t.TempDir()})...)
		if commands := commandLines(run.stdout); run.err != nil || len(commands) > 0 {
			t.Fatalf("%v: %v %q", extra, run.err, commands)
		}
	}
	if !strings.Contains(run.summary, "No documentation pages changed.") {
		t.Fatalf("summary:\n%s", run.summary)
	}

	// A review that fails is annotated, and its document still parses.
	run = runGitHub(t, "review", "--base", "nope", "--head", "HEAD", "--github-actions", "--agent-context")
	if err := json.Unmarshal([]byte(run.stdout), &doc); err != nil || doc.Error == nil || doc.Error.Code != "revision_unresolved" {
		t.Fatalf("failure document: %v\n%s", err, run.stdout)
	}
	if commands := commandLines(run.stderr); exitStatus(run.err) != 1 || len(commands) != 1 || !strings.HasPrefix(commands[0], "::error::rustydocs: ") {
		t.Fatalf("failure: %v %q", run.err, commands)
	}
}

// Which sections an edit is about, for edits that do not keep the headings.
func TestReviewGitHubEditedSections(t *testing.T) {
	const page = "# Page\n\nintro\n\n## Keep\n\nkept text\n\n## Setup\n\none.\ntwo.\nthree.\n\n## Last\n\nend\n"
	replace := func(pairs ...string) string { return strings.NewReplacer(pairs...).Replace(page) }
	for _, tt := range []struct {
		name, head string
		warnings   []string
		others     []string
	}{
		{"deleted section", replace("## Setup\n\none.\ntwo.\nthree.\n\n", ""), nil, []string{"Page", "Keep", "Last"}},
		{"deleted last section", replace("\n## Last\n\nend\n", ""), nil, []string{"Page", "Keep", "Setup"}},
		{"added section", page + "\n## New\n\nfresh\n", nil, []string{"Page", "Keep", "Setup", "Last"}},
		{"renamed heading", replace("## Setup", "## Installation"), nil, []string{"Page", "Keep", "Installation", "Last"}},
		{"renamed heading and edit", replace("## Setup", "## Installation", "two", "2"), []string{wasStale("docs/p.md", 9, "Installation")}, []string{"Page", "Keep", "Last"}},
		// Every heading path on the page changes.
		{"renamed title and edit", replace("# Page", "# The page", "two", "2"), []string{wasStale("docs/p.md", 12, "Setup")}, []string{"The page", "Keep", "Last"}},
		{"renamed title and CRLF", strings.ReplaceAll(replace("# Page", "# The page"), "\n", "\r\n"), nil, []string{"The page", "Keep", "Setup", "Last"}},
		{"moved section", replace("## Keep\n\nkept text\n\n", "", "end\n", "end\n\n## Kept\n\nkept text\n"), nil, []string{"Page", "Setup", "Last", "Kept"}},
		{"new text under an old heading", replace("one.\ntwo.\nthree.", "four.\nfive.\nsix.\n\n## Next\n\none.\ntwo.\nthree."), nil, []string{"Page", "Keep", "Next", "Last"}},
		{"split section", replace("two.\n", "two.\n\n## Second half\n\n"), nil, []string{"Page", "Keep", "Setup", "Second half", "Last"}},
		{"removed before a new section", replace("three.\n\n", "\n## Next\n\nnew\n\n"), []string{wasStale("docs/p.md", 13, "Setup")}, []string{"Page", "Keep", "Last"}},
		{"new heading above all text", replace("intro\n", "## Intro\n\nintro\n"), nil, []string{"Page", "Intro", "Keep", "Setup", "Last"}},
		{"merged section", replace("## Setup\n\n", ""), nil, []string{"Page", "Keep", "Last"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := testutil.NewRepo(t)
			t.Chdir(repo.Dir)
			repo.Commit(time.Now().AddDate(0, 0, -400), "old", map[string]string{"docs/p.md": page})
			repo.Commit(time.Now(), "edit", map[string]string{"docs/p.md": tt.head})
			run := runGitHub(t, "review", "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs", "--github-actions", "--output-dir", t.TempDir())
			if run.err != nil {
				t.Fatal(run.err)
			}
			if got := commandLines(run.stdout); !slices.Equal(got, tt.warnings) && len(got)+len(tt.warnings) > 0 {
				t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tt.warnings, "\n"))
			}
			_, table, _ := strings.Cut(run.summary, "**Other stale sections on the changed pages**")
			others := []string{}
			for _, line := range strings.Split(table, "\n") {
				if cells := strings.Split(line, "|"); len(cells) > 3 && strings.Contains(cells[1], "docs/") {
					others = append(others, strings.Trim(cells[2], " `"))
				}
			}
			if !slices.Equal(others, tt.others) {
				t.Errorf("other stale sections %q, want %q\n%s", others, tt.others, run.summary)
			}
		})
	}
}

// The edited sections still date as stale when the change itself is old.
func TestReviewGitHubOldChange(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(time.Now().AddDate(0, 0, -400), "old", map[string]string{"docs/p.md": "# Page\n\none two\n"})
	repo.Commit(time.Now().AddDate(0, 0, -200), "edit", map[string]string{"docs/p.md": "# Page\n\none 2\n"})
	run := runGitHub(t, "review", "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs", "--github-actions", "--output-dir", t.TempDir())
	if got := commandLines(run.stdout); run.err != nil || !slices.Equal(got, []string{wasStale("docs/p.md", 3, "Page")}) {
		t.Fatalf("%v: %q", run.err, got)
	}
}

// The path of a page in a submodule or another clone means nothing in the
// repository GitHub checked out, and can name a different page there.
// A new heading dates a section as fresh in review.json, so the sections the
// summary has no room for are in comparison.json.
func TestReviewGitHubOmittedRows(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	var page strings.Builder
	for i := range 52 {
		fmt.Fprintf(&page, "## old title %d\n\ntext %d\n\n", i, i)
	}
	repo.Commit(time.Now().AddDate(0, 0, -400), "old", map[string]string{"docs/p.md": page.String()})
	repo.Commit(time.Now(), "retitle", map[string]string{"docs/p.md": strings.ReplaceAll(page.String(), "old title", "New title")})
	run := runGitHub(t, "review", "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs", "--github-actions", "--output-dir", t.TempDir())
	if run.err != nil || len(commandLines(run.stdout)) != 0 || strings.Count(run.summary, "| critical |") != 50 || !strings.Contains(run.summary, "2 more. Run the review with --compare") {
		t.Fatalf("%v\n%s\n%s", run.err, run.stdout, run.summary)
	}
}

func TestGitHubActionsOtherRepository(t *testing.T) {
	outer, inner := testutil.NewRepo(t), testutil.NewRepo(t)
	outer.Commit(time.Now(), "outer", map[string]string{"docs/a.md": "# Outer\n"})
	inner.Commit(time.Now().AddDate(0, 0, -400), "old", map[string]string{"docs/a.md": "# Inner\n\none\ntwo\n"})
	inner.Commit(time.Now(), "edit", map[string]string{"docs/a.md": "# Inner\n\none\n2\n", "docs/b.md": "# Other\n"})
	nested := filepath.Join(outer.Dir, "external")
	if out, err := exec.Command("git", "clone", "-q", inner.Dir, nested).CombinedOutput(); err != nil {
		t.Skipf("no local clone: %v %s", err, out)
	}
	t.Setenv("GITHUB_WORKSPACE", outer.Dir)
	for _, tt := range []struct {
		dir, want string
	}{
		{nested, `::warning title=Edited section was stale::In docs/a.md:4: Before this change, "Inner"`},
		{inner.Dir, `::warning file=docs/a.md,line=4,title=Edited section was stale::Before this change, "Inner"`},
	} {
		if tt.dir == inner.Dir {
			t.Setenv("GITHUB_WORKSPACE", inner.Dir)
		}
		t.Chdir(tt.dir)
		run := runGitHub(t, "review", "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs", "--github-actions", "--output-dir", t.TempDir())
		if got := commandLines(run.stdout); run.err != nil || len(got) != 1 || !strings.HasPrefix(got[0], tt.want) {
			t.Errorf("%v: %q, want %s", run.err, got, tt.want)
		}
	}
	t.Setenv("GITHUB_WORKSPACE", outer.Dir)
	run := runGitHub(t, "--content-dir", filepath.Join(nested, "docs"), "--threshold-days", "1", "--output-dir", t.TempDir(), "--github-actions")
	if strings.Contains(run.stdout, "file=") || run.err != nil {
		t.Errorf("%v\n%s", run.err, run.stdout)
	}
}

// A list Git cannot parse leaves a reformatting commit's date on old text.
// A snippet that left Git but not the disk is dated by the commit that removed
// it, so an old page that uses it looks new.
func TestScanPolicyRemovedSnippet(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	old := time.Now().AddDate(0, 0, -400)
	repo.Commit(old, "old", map[string]string{
		"docs/docs.json":      `{"$schema": "https://mintlify.com/docs.json", "navigation": []}`,
		"docs/p.mdx":          "# Page\n\n<Snippet file=\"s.mdx\" />\n",
		"docs/snippets/s.mdx": "generated\n",
	})
	scan := func() cliRun {
		return runGitHub(t, "--content-dir", "docs", "--output-dir", t.TempDir(), "--fail-on", "critical")
	}
	if run := scan(); exitStatus(run.err) != exitPolicyFailed {
		t.Fatalf("before: %v", run.err)
	}
	if out, err := exec.Command("git", "rm", "-q", "--cached", "docs/snippets/s.mdx").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	repo.Commit(time.Now(), "generate the snippet", map[string]string{".gitignore": "docs/snippets/s.mdx\n"})
	if run := scan(); exitStatus(run.err) != 1 || !strings.Contains(run.err.Error(), `"docs/snippets/s.mdx"`) {
		t.Fatalf("after: %v", run.err)
	}
	repo.Commit(time.Now(), "edit the page", map[string]string{"docs/p.mdx": "# Page\n\n<Snippet file=\"s.mdx\" />\n\nnew\n"})
	if run := scan(); run.err != nil {
		t.Fatalf("dated by its own text: %v", run.err)
	}
}

func TestScanPolicyUnusableIgnoreList(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(time.Now(), "new", map[string]string{"docs/a.md": "# A\n\ntext\n", git.IgnoreRevsFile: "garbage\n"})
	run := runGitHub(t, "--content-dir", "docs", "--output-dir", t.TempDir(), "--fail-on", "critical", "--github-actions")
	if exitStatus(run.err) != 1 || !strings.Contains(run.err.Error(), "could not be used") || !strings.Contains(run.summary, "**Policy not checked**") {
		t.Fatalf("%v\n%s", run.err, run.summary)
	}
}

func TestReviewGitHubBrokenReferences(t *testing.T) {
	repo, config := newSnippetReviewRepo(t, map[string]string{
		"snippets/gone.mdx": "Shared\n",
		"docs/guide.mdx":    "# Guide\n\n<Snippet file=\"gone.mdx\" />\n",
	})
	if err := os.Remove("snippets/gone.mdx"); err != nil {
		t.Fatal(err)
	}
	repo.Commit(time.Now(), "delete", nil)
	run := runGitHub(t, "review", "--base", "HEAD^", "--head", "HEAD", "--config", config, "--output-dir", t.TempDir(), "--github-actions")
	want := []string{"::error file=docs/guide.mdx,line=3,title=Reference to a deleted file::This page still references snippets/gone.mdx, which this change deletes."}
	if got := commandLines(run.stdout); run.err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v: %q\n%s", run.err, got, run.stderr)
	}
	if !strings.Contains(run.summary, "References to deleted or renamed files") {
		t.Fatalf("summary:\n%s", run.summary)
	}
}

func TestNeutralizeCommands(t *testing.T) {
	for text, want := range map[string]string{
		"plain: a::b\n":                 "plain: a::b\n",
		"::error::x":                    ": :error::x",
		"a\n  ::error::x\n":             "a\n  : :error::x\n",
		"a\r\u00a0::error::x\n\nb":      "a\r\u00a0: :error::x\n\nb",
		"\xff\u200b::error::x":          "\xff\u200b: :error::x",
		"x ##[error]y ###[z] ##[##[q]]": "x ## [error]y ### [z] ## [## [q]]",
	} {
		if got := neutralizeCommands(text); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

// Text from a pull request reaches ordinary output through paths, references
// and Git's messages, in writes that can split anywhere.
func TestCommandGuard(t *testing.T) {
	const text = "name\n::add-mask::secret\nref ##[error]x\nlast"
	for split := range len(text) {
		var out bytes.Buffer
		actions := githubActions{commands: &out}
		w := actions.guard(&out)
		for _, part := range []string{text[:split], text[split:]} {
			if n, err := w.Write([]byte(part)); n != len(part) || err != nil {
				t.Fatalf("write: %d %v", n, err)
			}
		}
		err := actions.finish(errors.New("boom\n::error::y"))
		if got, want := out.String(), "name\n: :add-mask::secret\nref ## [error]x\nlast\n::error::rustydocs: boom%0A::error::y\n"; got != want {
			t.Fatalf("split at %d: %q", split, got)
		}
		if got := err.Error(); got != "boom\n: :error::y" {
			t.Fatalf("error text: %q", got)
		}
	}
}
