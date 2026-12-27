package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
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

func TestReviewSnippetImpactFindsUnchangedConsumers(t *testing.T) {
	repo, config := newSnippetReviewRepo(t, map[string]string{
		"docs/a-guide.mdx": `# Setup
<Snippet file="shared.mdx" />
<Snippet file="/snippets/shared.mdx" />

## Details
<Snippet file="shared.mdx" />
`,
		"docs/z-reference.mdx": `import Shared from "/snippets/shared.mdx";

# Reference
<Shared />
`,
		"snippets/shared.mdx": "Old configuration\n",
	})
	repo.Commit(time.Now(), "update shared snippet", map[string]string{
		"snippets/shared.mdx": "New configuration\n",
	})

	result, output := runSnippetReview(t, config)
	assertSnippetOnlyReview(t, result)
	impact := result.SnippetImpact
	if impact == nil || impact.Head.Revision != result.Review.Head ||
		impact.Head.Coverage.Scope != "configured_tree" || impact.Head.Coverage.Status != "complete" ||
		impact.Head.Coverage.AnalyzedFiles != 2 || impact.Base != nil || len(impact.Snippets) != 1 {
		t.Fatalf("unexpected snippet impact: %+v", impact)
	}
	change := impact.Snippets[0]
	if change.Path != "snippets/shared.mdx" || change.Status != "modified" || change.Base != nil || change.Head == nil {
		t.Fatalf("unexpected snippet change: %+v", change)
	}
	usage := change.Head
	if usage.ReusableID == "" || usage.Path != change.Path || usage.PageCount != 2 ||
		usage.SectionCount != 3 || len(usage.Consumers) != 3 {
		t.Fatalf("unexpected snippet usage: %+v", usage)
	}
	wantConsumers := []struct {
		path, title string
		headings    []string
		references  []report.ReferenceLocation
	}{
		{"docs/a-guide.mdx", "Setup", []string{"Setup"}, []report.ReferenceLocation{{Line: 2, Column: 16}, {Line: 3, Column: 16}}},
		{"docs/a-guide.mdx", "Details", []string{"Setup", "Details"}, []report.ReferenceLocation{{Line: 6, Column: 16}}},
		{"docs/z-reference.mdx", "Reference", []string{"Reference"}, []report.ReferenceLocation{{Line: 4, Column: 2}}},
	}
	fileIDs := map[string]string{}
	sectionIDs := map[string]bool{}
	for i, consumer := range usage.Consumers {
		want := wantConsumers[i]
		if consumer.Path != want.path || consumer.Title != want.title || !slices.Equal(consumer.HeadingPath, want.headings) ||
			!slices.Equal(consumer.References, want.references) {
			t.Errorf("consumer %d = %+v, want %+v", i, consumer, want)
		}
		if known := fileIDs[consumer.Path]; consumer.FileID == "" || (known != "" && known != consumer.FileID) {
			t.Errorf("consumer %d has a missing or inconsistent file ID: %q", i, consumer.FileID)
		}
		fileIDs[consumer.Path] = consumer.FileID
		if consumer.SectionID == "" || sectionIDs[consumer.SectionID] {
			t.Errorf("consumer %d has a missing or duplicate section ID: %q", i, consumer.SectionID)
		}
		sectionIDs[consumer.SectionID] = true
	}
	markdown, err := os.ReadFile(filepath.Join(output, "snippet-impact.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"# Snippet impact", "snippets/shared.mdx", "Consuming pages **2**, consuming sections **3**",
		"docs/a-guide.mdx", "docs/z-reference.mdx", "L2:C16, L3:C16",
	} {
		if !strings.Contains(string(markdown), want) {
			t.Errorf("readable snippet impact is missing %q:\n%s", want, markdown)
		}
	}

	weeklyOutput := t.TempDir()
	var stdout, stderr bytes.Buffer
	if err := runArgs([]string{"--config", config, "--git-last-modified=false", "--output-dir", weeklyOutput}, &stdout, &stderr); err != nil {
		t.Fatalf("weekly scan: %v\n%s", err, stderr.String())
	}
	weekly := readSnippetReport(t, filepath.Join(weeklyOutput, "stale-docs.json"))
	if weekly.ReusableUsage == nil || len(weekly.ReusableUsage.Reusables) != 1 ||
		!reflect.DeepEqual(weekly.ReusableUsage.Reusables[0], *usage) {
		t.Fatalf("weekly and review consumer evidence differ: weekly=%+v review=%+v", weekly.ReusableUsage, usage)
	}

	disabled, disabledOutput := runSnippetReview(t, config, "--snippet-impact=false")
	assertSnippetOnlyReview(t, disabled)
	if disabled.SnippetImpact != nil {
		t.Fatalf("disabled review exported snippet impact: %+v", disabled.SnippetImpact)
	}
	if _, err := os.Stat(filepath.Join(disabledOutput, "snippet-impact.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("disabled review produced a snippet impact report, stat returned %v", err)
	}
}

func TestReviewSnippetImpactFindsMergeBaseConsumers(t *testing.T) {
	const deleted = "snippets/deleted.mdx"
	const renamedFrom = "snippets/renamed-from.mdx"
	const renamedTo = "snippets/renamed-to.mdx"
	repo, config := newSnippetReviewRepo(t, map[string]string{
		"docs/delete-guide.mdx": "# Deletion\n<Snippet file=\"deleted.mdx\" />\n",
		"docs/rename-guide.mdx": "import Renamed from \"/snippets/renamed-from.mdx\";\n\n# Rename\n<Renamed />\n",
		deleted:                 "Instructions for removed functionality\n",
		renamedFrom:             "Instructions moved without changes\n",
	})
	if err := os.Remove(repo.Path(deleted)); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(repo.Path(renamedFrom), repo.Path(renamedTo)); err != nil {
		t.Fatal(err)
	}
	repo.Commit(time.Now(), "delete and rename snippets", nil)

	result, _ := runSnippetReview(t, config)
	assertSnippetOnlyReview(t, result)
	impact := result.SnippetImpact
	if impact == nil || impact.Base == nil || impact.Base.Revision != result.Review.MergeBase ||
		impact.Base.Coverage.Status != "complete" || len(impact.Snippets) != 2 {
		t.Fatalf("unexpected snippet impact: %+v", impact)
	}
	wantChanges := []struct {
		path, oldPath, basePath, status, consumer string
		line                                      int
	}{
		{deleted, "", deleted, "deleted", "docs/delete-guide.mdx", 2},
		{renamedTo, renamedFrom, renamedFrom, "renamed", "docs/rename-guide.mdx", 4},
	}
	for i, change := range impact.Snippets {
		want := wantChanges[i]
		if change.Path != want.path || change.OldPath != want.oldPath || change.Status != want.status ||
			change.Base == nil || change.Base.Path != want.basePath || change.Head != nil {
			t.Fatalf("change %d = %+v, want %+v with base evidence", i, change, want)
		}
		base := change.Base
		if base.PageCount != 1 || base.SectionCount != 1 || len(base.Consumers) != 1 {
			t.Fatalf("unexpected base snippet usage: %+v", base)
		}
		consumer := base.Consumers[0]
		if consumer.Path != want.consumer || len(consumer.References) != 1 || consumer.References[0].Line != want.line {
			t.Errorf("base consumer = %+v, want %s at line %d", consumer, want.consumer, want.line)
		}
	}
}

func TestReviewSnippetImpactUnusedSnippet(t *testing.T) {
	repo, config := newSnippetReviewRepo(t, map[string]string{
		"docs/guide.mdx":      "# Guide\n<Snippet file=\"used.mdx\" />\n",
		"snippets/used.mdx":   "Instructions in use\n",
		"snippets/unused.mdx": "Old unused instructions\n",
	})
	repo.Commit(time.Now(), "edit unused snippet", map[string]string{"snippets/unused.mdx": "New unused instructions\n"})

	result, _ := runSnippetReview(t, config)
	assertSnippetOnlyReview(t, result)
	impact := result.SnippetImpact
	if impact == nil || impact.Head.Coverage.Status != "complete" || len(impact.Snippets) != 0 {
		t.Fatalf("unused snippet has unexpected impact: %+v", impact)
	}
}

func TestReviewSnippetImpactUnresolvedReferences(t *testing.T) {
	repo, config := newSnippetReviewRepo(t, map[string]string{
		"docs/guide.mdx":      "# Guide\n<Snippet file=\"shared.mdx\" />\n",
		"docs/broken.mdx":     "# Broken\n<Snippet file=\"missing.mdx\" />\n",
		"snippets/shared.mdx": "Old instructions\n",
	})
	repo.Commit(time.Now(), "edit shared snippet", map[string]string{"snippets/shared.mdx": "New instructions\n"})

	result, output := runSnippetReview(t, config)
	assertSnippetOnlyReview(t, result)
	impact := result.SnippetImpact
	if impact == nil || impact.Head.Coverage.Scope != "configured_tree" || impact.Head.Coverage.Status != "partial" ||
		impact.Head.Coverage.UnresolvedReferences != 1 || len(impact.Snippets) != 1 || impact.Snippets[0].Head == nil {
		t.Fatalf("unresolved reference did not mark coverage partial: %+v", impact)
	}
	if consumers := impact.Snippets[0].Head.Consumers; len(consumers) != 1 || consumers[0].Path != "docs/guide.mdx" {
		t.Fatalf("unexpected consumers in partial scan: %+v", consumers)
	}
	markdown, err := os.ReadFile(filepath.Join(output, "snippet-impact.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(markdown), "Coverage partial within the configured tree") {
		t.Fatalf("readable snippet impact lacks the partial coverage warning:\n%s", markdown)
	}
}

func TestReviewSnippetImpactOmittedGitlinks(t *testing.T) {
	repo, config := newSnippetReviewRepo(t, map[string]string{
		"docs/guide.mdx":      "# Guide\n<Snippet file=\"shared.mdx\" />\n",
		"snippets/shared.mdx": "Old instructions\n",
	})
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		data, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, stderr.String())
		}
		return strings.TrimSpace(string(data))
	}

	moduleCommit := runGit("rev-parse", "HEAD")
	repo.Write("snippets/shared.mdx", "New instructions\n")
	runGit("add", "--", "snippets/shared.mdx")
	runGit("update-index", "--add", "--cacheinfo", "160000,"+moduleCommit+",docs/module")
	runGit("update-index", "--add", "--cacheinfo", "160000,"+moduleCommit+",docs/snippets/excluded-module")
	// Commit the index directly so Git retains the unmaterialized gitlinks.
	runGit("commit", "-qm", "update snippet and add two gitlinks")

	result, _ := runSnippetReview(t, config)
	assertSnippetOnlyReview(t, result)
	impact := result.SnippetImpact
	if impact == nil || impact.Head.Coverage.Status != "partial" || impact.Head.Coverage.OmittedTreeEntries != 1 {
		t.Fatalf("expected partial coverage with only the in-scope gitlink counted, got %+v", impact)
	}
	if len(impact.Snippets) != 1 || impact.Snippets[0].Head == nil {
		t.Fatalf("expected the changed snippet with observed head consumers, got %+v", impact.Snippets)
	}
	usage := impact.Snippets[0].Head
	if usage.PageCount != 1 || usage.SectionCount != 1 || len(usage.Consumers) != 1 ||
		usage.Consumers[0].Path != "docs/guide.mdx" {
		t.Fatalf("unexpected evidence for the changed snippet: %+v", usage)
	}
}

func TestReviewSnippetImpactRefreshesGeneratedMarkdown(t *testing.T) {
	repo, config := newSnippetReviewRepo(t, map[string]string{
		"docs/guide.mdx":      "# Guide\n<Snippet file=\"shared.mdx\" />\n",
		"snippets/shared.mdx": "Old instructions\n",
	})
	repo.Commit(time.Now(), "edit shared snippet", map[string]string{"snippets/shared.mdx": "New instructions\n"})

	result, output := runSnippetReview(t, config)
	markdownPath := filepath.Join(output, "snippet-impact.md")
	generated, err := os.ReadFile(markdownPath)
	if err != nil {
		t.Fatal(err)
	}
	if result.SnippetImpact == nil || !bytes.Contains(generated, []byte("docs/guide.mdx")) {
		t.Fatalf("enabled review did not produce consumer evidence:\n%s", generated)
	}

	runSnippetReviewInDir(t, config, output, "--snippet-impact=false")
	placeholder, err := os.ReadFile(markdownPath)
	if err != nil {
		t.Fatal(err)
	}
	const want = report.SnippetImpactMarker + "\n# Snippet impact\n\nThis review did not collect snippet dependency evidence.\n"
	if string(placeholder) != want {
		t.Fatalf("disabled review left unexpected Markdown:\n%s", placeholder)
	}
	raw, err := os.ReadFile(filepath.Join(output, "review.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(`"snippet_impact"`)) {
		t.Fatalf("disabled review retained snippet_impact:\n%s", raw)
	}

	const authored = "# Snippet impact\n\nAuthor's review notes.\n"
	if err := os.WriteFile(markdownPath, []byte(authored), 0600); err != nil {
		t.Fatal(err)
	}
	runSnippetReviewInDir(t, config, output, "--snippet-impact=false")
	preserved, err := os.ReadFile(markdownPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(preserved) != authored {
		t.Fatalf("disabled review changed authored Markdown:\n%s", preserved)
	}
}

func newSnippetReviewRepo(t *testing.T, files map[string]string) (*testutil.Repo, string) {
	t.Helper()
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	files["docs.json"] = `{"name":"Snippet fixture","navigation":{"pages":["docs/guide"]}}`
	repo.Commit(time.Now().AddDate(-1, 0, 0), "base", files)
	config := filepath.Join(t.TempDir(), "trusted.json")
	if err := os.WriteFile(config, []byte(`{"profile":"mintlify","content_dir":"docs","exclude_dirs":["snippets"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	return repo, config
}

func runSnippetReview(t *testing.T, config string, options ...string) (report.JSONReport, string) {
	t.Helper()
	output := t.TempDir()
	return runSnippetReviewInDir(t, config, output, options...), output
}

func runSnippetReviewInDir(t *testing.T, config, output string, options ...string) report.JSONReport {
	t.Helper()
	args := []string{"review", "--base", "HEAD^", "--head", "HEAD", "--config", config, "--output-dir", output}
	var stdout, stderr bytes.Buffer
	if err := runArgs(append(args, options...), &stdout, &stderr); err != nil {
		t.Fatalf("review: %v\n%s", err, stderr.String())
	}
	return readSnippetReport(t, filepath.Join(output, "review.json"))
}

func readSnippetReport(t *testing.T, path string) report.JSONReport {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var result report.JSONReport
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	return result
}

func assertSnippetOnlyReview(t *testing.T, result report.JSONReport) {
	t.Helper()
	if result.Review == nil || len(result.Review.Files) != 0 || len(result.Files) != 0 {
		t.Fatalf("snippet-only review has regular findings: review=%+v files=%+v", result.Review, result.Files)
	}
}

func TestReviewBrokenConsumersAtHead(t *testing.T) {
	const page = "import Note from '../snippets/note.mdx';\n\n# Setup\n<Note />\n"
	repo, config := newSnippetReviewRepo(t, map[string]string{
		"docs/a.mdx": page, "docs/b.mdx": page,
		"snippets/note.mdx":   "Removed note\n",
		"snippets/unused.mdx": "Unused until head\n",
		"snippets/move.mdx":   "Moved note\n",
		"docs/updated.mdx":    "# Updated\n<Snippet file=\"move.mdx\" />\n",
		"docs/still.mdx":      "# Still\n<Snippet file=\"move.mdx\" />\n",
	})
	for _, name := range []string{"note", "unused"} {
		if err := os.Remove(repo.Path("snippets/" + name + ".mdx")); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(repo.Path("snippets/move.mdx"), repo.Path("snippets/moved.mdx")); err != nil {
		t.Fatal(err)
	}
	repo.Commit(time.Now(), "partial fixes", map[string]string{
		"docs/a.mdx":       "# Fixed\nSee /snippets/note.mdx\n`<Snippet file=\"note.mdx\" />`\n```mdx\n<Snippet file=\"note.mdx\" />\n```\n",
		"docs/new.mdx":     page + "<Note />\n{/* <Note /> */}\n<!-- <Note /> -->\n<Snippet file=\"unused.mdx\" />\n",
		"docs/updated.mdx": "# Updated\n<Snippet file=\"moved.mdx\" />\n",
	})
	result, dir := runSnippetReview(t, config)
	snippets := result.SnippetImpact.Snippets
	if len(snippets) != 3 {
		t.Fatalf("unexpected snippets %+v", snippets)
	}
	for i, want := range [][]string{{"docs/still.mdx"}, {"docs/b.mdx", "docs/new.mdx"}, {"docs/new.mdx"}} {
		var got []string
		for _, c := range snippets[i].BrokenConsumers {
			got = append(got, c.Path)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s broken consumers %v, want %v", snippets[i].Path, got, want)
		}
	}
	added := snippets[1].BrokenConsumers[1]
	if added.StartLine != 3 || added.Title != "Setup" || len(added.References) != 2 || added.References[0].Line != 4 || added.References[1].Line != 5 {
		t.Fatalf("wrong head locations %+v", added)
	}
	md, err := os.ReadFile(filepath.Join(dir, "snippet-impact.md"))
	if err != nil || !bytes.Contains(md, []byte("Broken consumers at head")) || !bytes.Contains(md, []byte("L4:C2, L5:C2")) {
		t.Fatalf("markdown %v: %s", err, md)
	}
	run := runAgentContext(t, "--config", config, "--base", "HEAD^", "--head", "HEAD")
	if run.err != nil || len(run.doc.SnippetImpact.Snippets) != 3 {
		t.Fatalf("agent context: %s", run.stdout)
	}
	consumers := run.doc.SnippetImpact.Snippets[1].BrokenConsumers
	if len(consumers) != 2 || consumers[0].Path != "docs/b.mdx" || consumers[1].Path != "docs/new.mdx" {
		t.Fatalf("agent consumers %+v", consumers)
	}
}

func TestReviewBrokenHugoConsumers(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	const theme = "themes/acme/layouts/shortcodes/note.html"
	files := map[string]string{
		"hugo.toml":                     "title = \"test\"\n",
		"docs/a.md":                     "# Heading\n{{< note >}}\n{{< motto >}}\n{{< motto >}}\n",
		theme:                           "Note\n",
		"layouts/shortcodes/motto.html": `{{ readFile "data/motto.md" }} {{ partial "banner" . }} {{ .Site.Data.names }} {{ .Site.Data.fallback }}`,
		"data/motto.md":                 "text\n", "layouts/partials/banner.html": "banner\n", "data/names.yml": "name: old\n",
		"data/fallback.yaml": "name: primary\n", "data/fallback.json": "{}\n",
	}
	repo.Commit(time.Now().AddDate(-1, 0, 0), "base", files)
	for _, path := range []string{theme, "data/motto.md", "layouts/partials/banner.html", "data/names.yml", "data/fallback.yaml"} {
		if err := os.Remove(repo.Path(path)); err != nil {
			t.Fatal(err)
		}
	}
	repo.Commit(time.Now(), "remove Hugo inputs", nil)
	run := runAgentContext(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs", "--profile", "hugo")
	if run.err != nil || run.doc.SnippetImpact == nil || len(run.doc.SnippetImpact.Snippets) != 5 {
		t.Fatalf("review: %v %s", run.err, run.stdout)
	}
	for _, s := range run.doc.SnippetImpact.Snippets {
		if s.Path == "data/fallback.yaml" {
			if s.BrokenConsumers == nil || len(s.BrokenConsumers) != 0 {
				t.Fatalf("fallback still resolves: %+v", s)
			}
			continue
		}
		if len(s.BrokenConsumers) != 1 || s.BrokenConsumers[0].Path != "docs/a.md" {
			t.Fatalf("missing consumer for %s: %+v", s.Path, s)
		}
		want := []int{3, 4}
		if s.Path == theme {
			want = []int{2}
		}
		var lines []int
		for _, ref := range s.BrokenConsumers[0].References {
			lines = append(lines, ref.Line)
		}
		if !slices.Equal(lines, want) {
			t.Errorf("%s lines %v, want %v", s.Path, lines, want)
		}
	}
}

func TestReviewCommentedHugoInputs(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	const template = "layouts/shortcodes/note.html"
	files := map[string]string{
		"hugo.toml": `title = "test"`,
		"docs/a.md": "# Note\n{{< note >}}\n",
		template:    `{{ readFile "data/gone.md" }} {{ partial "gone" . }} {{ .Site.Data.gone }} {{ readFile "data/live.md" }}`,
	}
	inputs := []string{"data/gone.md", "layouts/partials/gone.html", "data/gone.json", "data/live.md"}
	for _, name := range inputs {
		files[name] = "content\n"
	}
	repo.Commit(time.Now().AddDate(-1, 0, 0), "base", files)
	for _, name := range inputs {
		if err := os.Remove(repo.Path(name)); err != nil {
			t.Fatal(err)
		}
	}
	repo.Commit(time.Now(), "keep only live input", map[string]string{template: `{{/* readFile "data/gone.md" */}}
{{- /*
 partial "gone" .
 .Site.Data.gone
 */ -}}
{{ readFile "data/live.md" }}`})
	run := runAgentContext(t, "--base", "HEAD^", "--head", "HEAD", "--content-dir", "docs", "--profile", "hugo")
	if run.err != nil || run.doc.SnippetImpact == nil || len(run.doc.SnippetImpact.Snippets) != 5 {
		t.Fatalf("review: %v %s", run.err, run.stdout)
	}
	for _, s := range run.doc.SnippetImpact.Snippets {
		if s.Path == template {
			continue
		}
		want := 0
		if s.Path == "data/live.md" {
			want = 1
		}
		if s.BrokenConsumers == nil || len(s.BrokenConsumers) != want {
			t.Errorf("%s: got %+v, want %d broken consumers", s.Path, s.BrokenConsumers, want)
		}
	}
}

func TestReviewBrokenLegacyConsumers(t *testing.T) {
	repo, config := newSnippetReviewRepo(t, map[string]string{
		"docs/page.md":          "# Test\n{{< card >}}\n{{< footer >}}\n",
		"shared/nested/card.md": "content\n", "shared/components/footer/index.md": "footer\n",
	})
	if err := os.WriteFile(config, []byte(`{"profile":"hugo","content_dir":"docs","reusables":{"dir":"shared"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"shared/nested/card.md", "shared/components/footer/index.md"} {
		if err := os.Remove(repo.Path(path)); err != nil {
			t.Fatal(err)
		}
	}
	repo.Commit(time.Now(), "remove legacy snippets", nil)
	result, _ := runSnippetReview(t, config)
	if len(result.SnippetImpact.Snippets) != 2 {
		t.Fatal(result.SnippetImpact)
	}
	for _, s := range result.SnippetImpact.Snippets {
		if s.Base == nil || len(s.BrokenConsumers) != 1 || s.BrokenConsumers[0].Path != "docs/page.md" {
			t.Errorf("lost legacy consumer: %+v", s)
		}
	}
}

func TestReviewBrokenImportsAtHead(t *testing.T) {
	const note = "import Note from '/snippets/note.mdx';\n\n# Page\n"
	repo, config := newSnippetReviewRepo(t, map[string]string{
		"docs/import-only.mdx": "# Page\n",
		"docs/rendered.mdx":    note + "<Note />\n",
		"docs/fixed.mdx":       note + "<Note />\n",
		"docs/example.mdx":     "# Page\n\n```mdx\n" + note + "```\n",
		"docs/excluded.mdx":    note,
		"docs/table.mdx":       "---\ntitle: Table\n---\nimport {\n  Table,\n} from \"../snippets/table.jsx\";\nimport \"../snippets/table.css\";\nimport raw from '/snippets/table.jsx?raw';\n\n# Page\n<Table />\n",
		"docs/moved.mdx":       "import Moved from '/snippets/moved'\nimport { Card } from '/snippets/card.jsx'\n\n# Page\n",
		"docs/satisfied.mdx":   "import Either from '/snippets/either'\nimport Pkg from 'snippets/note.mdx'\n\n# Page\n",
		"snippets/note.mdx":    "Note\n",
		"snippets/table.jsx":   "export const Table = () => <table />;\n",
		"snippets/table.css":   "table { color: red }\n",
		"snippets/moved.mdx":   "Moved without changes\n",
		"snippets/card.jsx":    "export const Card = () => <div>card</div>;\n",
		"snippets/either.mdx":  "Either\n",
		"snippets/either.md":   "Or\n",
		"snippets/unused.jsx":  "export const Unused = () => null;\n",
	})
	raw, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	settings["exclude_paths"] = []string{"excluded.mdx"}
	if raw, err = json.Marshal(settings); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"note.mdx", "table.jsx", "table.css", "either.mdx", "unused.jsx"} {
		if err := os.Remove(repo.Path("snippets/" + name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, move := range [][2]string{{"moved.mdx", "renamed.mdx"}, {"card.jsx", "Card.jsx.new"}} {
		if err := os.Rename(repo.Path("snippets/"+move[0]), repo.Path("snippets/"+move[1])); err != nil {
			t.Fatal(err)
		}
	}
	repo.Commit(time.Now(), "remove snippets", map[string]string{
		"docs/import-only.mdx": "\ufeffimport Note from '/snippets/note.mdx';\r\nimport Again from \"../snippets/note.mdx\";\r\n\r\n# Page\r\n",
		"docs/fixed.mdx":       "# Page\n",
	})

	result, dir := runSnippetReview(t, config)
	got := map[string]string{}
	for _, s := range result.SnippetImpact.Snippets {
		old := s.OldPath
		if old == "" {
			old = s.Path
		}
		var pages []string
		for _, page := range s.BrokenImports {
			var at []string
			for _, ref := range page.References {
				at = append(at, fmt.Sprintf("%d:%d", ref.Line, ref.Column))
			}
			pages = append(pages, page.Path+" "+strings.Join(at, " "))
		}
		got[old] = strings.Join(pages, ", ")
		if s.BrokenImports == nil {
			t.Errorf("%s: broken_imports is null", old)
		}
	}
	want := map[string]string{
		"snippets/note.mdx":  "docs/import-only.mdx 1:19 2:20, docs/rendered.mdx 1:19",
		"snippets/table.jsx": "docs/table.mdx 6:9 8:18",
		"snippets/table.css": "docs/table.mdx 7:9",
		"snippets/moved.mdx": "docs/moved.mdx 1:20",
		"snippets/card.jsx":  "docs/moved.mdx 2:23",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("broken imports:\n got %v\nwant %v", got, want)
	}
	// Broken consumers still list only the sections rendering the snippet.
	for _, s := range result.SnippetImpact.Snippets {
		if s.Path == "snippets/note.mdx" && (len(s.BrokenConsumers) != 1 || s.BrokenConsumers[0].Path != "docs/rendered.mdx") {
			t.Errorf("broken consumers %+v", s.BrokenConsumers)
		}
	}
	md, err := os.ReadFile(filepath.Join(dir, "snippet-impact.md"))
	if err != nil || !bytes.Contains(md, []byte("**Broken imports at head**")) || !bytes.Contains(md, []byte("| ` docs/import-only.mdx ` | L1:C19, L2:C20 |")) {
		t.Fatalf("markdown %v:\n%s", err, md)
	}
	run := runAgentContext(t, "--config", config, "--base", "HEAD^", "--head", "HEAD")
	if run.err != nil || len(run.doc.SnippetImpact.Snippets) != len(want) {
		t.Fatalf("agent context: %v\n%s", run.err, run.stdout)
	}
	for _, s := range run.doc.SnippetImpact.Snippets {
		if s.Path == "snippets/table.jsx" && !reflect.DeepEqual(s.BrokenImports, []report.AgentImport{{Path: "docs/table.mdx", References: []report.ReferenceLocation{{Line: 6, Column: 9}, {Line: 8, Column: 18}}}}) {
			t.Errorf("agent imports %+v", s.BrokenImports)
		}
	}
}

// A review of a change to .git-blame-ignore-revs dates sections as before the
// change, and its pinned tree still counts as clean.
func TestReviewIgnoresChangedIgnoreRevs(t *testing.T) {
	repo, config := newSnippetReviewRepo(t, map[string]string{"docs/a.mdx": "# A\n\none\n\n# B\n\ntwo\n"})
	repo.Commit(time.Now(), "change", map[string]string{
		"docs/a.mdx":             "# A\n\none\n\n# B\n\nthree\n",
		".git-blame-ignore-revs": "not a hash\n",
	})
	result, _ := runSnippetReview(t, config)
	if len(result.Files) != 1 || len(result.Files[0].Sections) != 2 {
		t.Fatalf("files %+v", result.Files)
	}
	for _, r := range result.Repositories {
		if r.Dirty == nil || *r.Dirty {
			t.Errorf("pinned tree reported dirty: %+v", r)
		}
	}
	for _, d := range result.Diagnostics {
		t.Errorf("unexpected diagnostic %+v", d)
	}
}

// The file's name is also read where case does not matter, and may be a
// directory that holds pages.
func TestReviewIgnoreRevsNameVariants(t *testing.T) {
	for _, tc := range []struct{ name, path, content, variable string }{
		{"other case", ".GIT-BLAME-IGNORE-REVS", "not a hash\n", ""},
		{"literal pathspecs", ".git-blame-ignore-revs", "not a hash\n", "GIT_LITERAL_PATHSPECS"},
		{"glob pathspecs", ".git-blame-ignore-revs", "not a hash\n", "GIT_GLOB_PATHSPECS"},
		{"icase pathspecs", ".git-blame-ignore-revs", "not a hash\n", "GIT_ICASE_PATHSPECS"},
		{"directory", ".git-blame-ignore-revs/page.mdx", "# Page\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, _ := newSnippetReviewRepo(t, map[string]string{"docs/a.mdx": "# A\n\none\n"})
			repo.Commit(time.Now(), "change", map[string]string{"docs/a.mdx": "# A\n\ntwo\n", tc.path: tc.content})
			if tc.variable != "" {
				t.Setenv(tc.variable, "1")
			}
			config := filepath.Join(t.TempDir(), "all.json")
			if err := os.WriteFile(config, []byte(`{"profile":"mintlify","content_dir":".","no_default_excludes":true}`), 0o600); err != nil {
				t.Fatal(err)
			}
			result, _ := runSnippetReview(t, config)
			if len(result.Files) == 0 {
				t.Error("no page reviewed")
			}
			for _, r := range result.Repositories {
				if r.Dirty == nil || *r.Dirty {
					t.Errorf("pinned tree reported dirty: %+v", r)
				}
			}
		})
	}
}

// brokenImports maps each removed path with an entry to its importing pages,
// or to "unknown" when the lookup could not answer for it.
func brokenImports(t *testing.T, snippets []report.ChangedSnippet) map[string]string {
	t.Helper()
	got := map[string]string{}
	for _, s := range snippets {
		old := cmp.Or(s.OldPath, s.Path)
		if (s.BrokenImports == nil) != (s.BrokenConsumers == nil) {
			t.Errorf("%s: imports %v, consumers %v", old, s.BrokenImports, s.BrokenConsumers)
		}
		if s.BrokenImports == nil {
			got[old] = "unknown"
			continue
		}
		var pages []string
		for _, page := range s.BrokenImports {
			pages = append(pages, page.Path)
		}
		got[old] = strings.Join(pages, " ")
	}
	return got
}

// What satisfies an import, and what does not, once files moved or went away.
func TestReviewBrokenImportsResolution(t *testing.T) {
	repo, config := newSnippetReviewRepo(t, map[string]string{
		"docs/a/moved.mdx":     "import Setup from './setup.mdx'\n\n# Page\n<Setup />\n",
		"docs/a/b/up.mdx":      "import X from '../shared/x.mdx'\n\n# Page\n",
		"docs/component.mdx":   "import Panel from './Panel'\nimport Old from './Old'\nimport Both from './Both'\nimport Kept from './Kept.mdx'\n\n# Page\n<Panel /><Both /><Kept /><Old /><Old />\n",
		"docs/escaped.mdx":     "import C from './it\\'s.jsx'\n\n# Page\n",
		"docs/a/setup.mdx":     "Setup, long enough to be found again as a rename\n",
		"docs/a/shared/x.mdx":  "Shared, long enough to be found again as a rename\n",
		"docs/Panel.mdx":       "Panel\n",
		"docs/Panel.jsx":       "export default () => null;\n",
		"docs/Kept.mdx":        "Kept\n",
		"docs/Kept.jsx":        "export default () => 3;\n",
		"docs/Both.mdx":        "Both\n",
		"docs/Both.jsx":        "export default () => 4;\n",
		"docs/Old.tsx":         "export default () => 1;\n",
		"docs/it's.jsx":        "export default () => 2;\n",
		"snippets/new.mdx":     "New\n",
		"docs/a/unrelated.mdx": "# Page\n",
	})
	for _, name := range []string{"docs/Panel.mdx", "docs/Old.tsx", "docs/it's.jsx", "docs/Both.jsx", "docs/Kept.jsx", "snippets/new.mdx"} {
		if err := os.Remove(repo.Path(name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(repo.Path("docs/shared"), 0o700); err != nil {
		t.Fatal(err)
	}
	for from, to := range map[string]string{"docs/a/setup.mdx": "snippets/setup.mdx", "docs/a/shared/x.mdx": "docs/shared/x.mdx"} {
		if err := os.Rename(repo.Path(from), repo.Path(to)); err != nil {
			t.Fatal(err)
		}
	}
	// "./new.mdx" never named snippets/new.mdx, so its removal broke nothing.
	repo.Commit(time.Now(), "move and remove", map[string]string{
		"docs/a/unrelated.mdx": "import New from './new.mdx'\n\n# Page\n<New />\n",
	})
	result, _ := runSnippetReview(t, config)
	want := map[string]string{
		"docs/a/setup.mdx":    "docs/a/moved.mdx",
		"docs/a/shared/x.mdx": "docs/a/b/up.mdx",
		"docs/Old.tsx":        "docs/component.mdx",
		"docs/Both.jsx":       "docs/component.mdx", // Both.mdx is not what the import read
		// Panel.jsx always satisfied the import of docs/Panel.mdx's name,
		// and nothing imported docs/Kept.jsx.
		"docs/it's.jsx": "docs/escaped.mdx",
	}
	if got := brokenImports(t, result.SnippetImpact.Snippets); !reflect.DeepEqual(got, want) {
		t.Fatalf("broken imports:\n got %v\nwant %v", got, want)
	}
	// A page rendering a removed component imports it, but a component is no
	// snippet with consumers.
	for _, s := range result.SnippetImpact.Snippets {
		if (len(s.BrokenConsumers) > 0) != (s.OldPath == "docs/a/setup.mdx") {
			t.Errorf("%s: broken consumers %+v", cmp.Or(s.OldPath, s.Path), s.BrokenConsumers)
		}
	}
}

// The ways a specifier names a code file beyond its exact path.
func TestReviewBrokenImportsOfCode(t *testing.T) {
	component := func(n int) string {
		return strings.Repeat(fmt.Sprintf("export const part%d = () => %d;\n", n, n), 4)
	}
	repo, _ := newSnippetReviewRepo(t, map[string]string{
		"docs/page.mdx": "import A from './Button.v2'\nimport B from './cfg.data'\nimport C from './Typed.jsx'\nimport D from './Data.js'\n" +
			"import './style.css#x'\nimport E from './Gone.js'\nimport F from './c#.mdx'\nimport G from './a#b.jsx'\n" +
			"import H from './Card/'\nimport I from './Pack'\nimport J from './e#-n'\nimport K from './f#-n'\n\n# Page\n",
		"docs/sub/at.mdx":      "import A from '.'\n\n# At\n",
		"docs/sub/deep/up.mdx": "import A from '..'\n\n# Up\n",
		// A lexer that cannot tell where the tag closes cannot tell whether
		// this import is text.
		"docs/unsure.mdx":     "# Title\n\n<Card a={ {x: 1}/2 } b={`\n\nimport A from './unsure.jsx'\n\n`} />\n",
		"docs/unsure.jsx":     component(1),
		"docs/Button.v2.jsx":  component(2),
		"docs/cfg.data.js":    component(3),
		"docs/Typed.jsx":      component(4),
		"docs/Data.js":        component(5),
		"docs/Gone.ts":        component(6),
		"docs/style.css":      "a {}\n",
		"docs/sub/index.tsx":  component(7),
		"docs/c#.mdx":         "C\n",
		"docs/a#b.jsx":        component(8),
		"docs/Card/index.jsx": component(9),
		"docs/Pack.jsx":       component(10),
		// Vite cuts "#-n" off: it adds no ".mdx".
		"docs/e.jsx":    component(11),
		"docs/e#-n.mdx": "E\n",
		"docs/f.jsx":    component(12),
		"docs/f#-n.mdx": "F\n",
	})
	for _, name := range []string{"unsure.jsx", "Button.v2.jsx", "cfg.data.js", "style.css", "Gone.ts", "sub/index.tsx", "c#.mdx", "a#b.jsx", "e.jsx", "f#-n.mdx"} {
		if err := os.Remove(repo.Path("docs/" + name)); err != nil {
			t.Fatal(err)
		}
	}
	for from, to := range map[string]string{
		"docs/Typed.jsx": "docs/Typed.tsx", "docs/Data.js": "docs/Data.ts",
		"docs/Card/index.jsx": "docs/Card.jsx", // "./Card/" is a directory
		"docs/Pack.jsx":       "docs/Card/main.jsx",
	} {
		if err := os.Rename(repo.Path(from), repo.Path(to)); err != nil {
			t.Fatal(err)
		}
	}
	repo.Commit(time.Now(), "remove", map[string]string{"docs/Pack/package.json": "{\"main\": \"../Card/main.jsx\"}\n"})
	for _, profile := range []string{"mintlify", "docusaurus", "starlight"} {
		config := filepath.Join(t.TempDir(), "trusted.json")
		if err := os.WriteFile(config, fmt.Appendf(nil, `{"profile":%q,"content_dir":"docs","project_root":"."}`, profile), 0o600); err != nil {
			t.Fatal(err)
		}
		result, _ := runSnippetReview(t, config)
		want := map[string]string{
			"docs/Button.v2.jsx":  "docs/page.mdx",
			"docs/cfg.data.js":    "docs/page.mdx",
			"docs/style.css":      "docs/page.mdx",
			"docs/c#.mdx":         "docs/page.mdx",
			"docs/a#b.jsx":        "docs/page.mdx",
			"docs/Card/index.jsx": "docs/page.mdx",
			"docs/e.jsx":          "docs/page.mdx",
			"docs/sub/index.tsx":  "docs/sub/at.mdx docs/sub/deep/up.mdx",
		}
		if profile == "starlight" {
			want["docs/Gone.ts"] = "docs/page.mdx" // Vite read it for Gone.js
		} else {
			want["docs/Typed.jsx"], want["docs/Data.js"] = "docs/page.mdx", "docs/page.mdx"
		}
		if got := brokenImports(t, result.SnippetImpact.Snippets); !reflect.DeepEqual(got, want) {
			t.Errorf("%s broken imports:\n got %v\nwant %v", profile, got, want)
		}
	}
}

// A symlink or submodule left at a removed path, or above it, may still supply
// the file. The snapshot omits both, so the lookup has no answer.
func TestReviewBrokenImportsOldPathUnknown(t *testing.T) {
	const page = "import Note from '/snippets/note.mdx'\nimport { Card } from '/parts/card.jsx'\n\n# Page\n<Note />\n"
	repo, config := newSnippetReviewRepo(t, map[string]string{
		"docs/page.mdx":     page,
		"snippets/note.mdx": "Note\n",
		"parts/card.jsx":    "export const Card = () => null;\n",
		"docs/setup.mdx":    "import Setup from './Setup'\n\n# Setup\n",
		"docs/Setup.jsx":    "export const Setup = () => null;\n",
	})
	if err := os.Remove(repo.Path("docs/Setup.jsx")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../shared-parts/Setup.tsx", repo.Path("docs/Setup.tsx")); err != nil {
		t.Skip(err)
	}
	for _, dir := range []string{"snippets", "parts"} {
		if err := os.Rename(repo.Path(dir), repo.Path("shared-"+dir)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("shared-snippets", repo.Path("snippets")); err != nil {
		t.Skip(err)
	}
	if err := os.Mkdir(repo.Path("parts"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../shared-parts/card.jsx", repo.Path("parts/card.jsx")); err != nil {
		t.Fatal(err)
	}
	repo.Commit(time.Now(), "move behind links", map[string]string{"shared-parts/Setup.tsx": "export const Setup = () => 1;\n"})
	result, dir := runSnippetReview(t, config)
	if head := result.SnippetImpact.Head.Coverage; head.Status != "partial" || !strings.Contains(strings.Join(head.Limitations, " "), "may still supply a removed path") {
		t.Errorf("head coverage %+v", head)
	}
	want := map[string]string{"snippets/note.mdx": "unknown", "parts/card.jsx": "unknown", "docs/Setup.jsx": "unknown"}
	if got := brokenImports(t, result.SnippetImpact.Snippets); !reflect.DeepEqual(got, want) {
		t.Fatalf("broken imports:\n got %v\nwant %v", got, want)
	}
	md, err := os.ReadFile(filepath.Join(dir, "snippet-impact.md"))
	if err != nil || !bytes.Contains(md, []byte("Lookup unavailable.")) {
		t.Fatalf("markdown %v:\n%s", err, md)
	}
}

// A link over a removed path that nothing names leaves nothing in doubt.
func TestReviewUnknownOldPathNobodyNames(t *testing.T) {
	repo, config := newSnippetReviewRepo(t, map[string]string{
		"docs/page.mdx":        "# Page\n\n<Snippet file=\"note.mdx\" />\n",
		"snippets/note.mdx":    "Note\n",
		"lib/x.go":             "package lib\n",
		"docs/guides.mdx":      "import A from './guides/card.jsx'\n\n# Guides\n",
		"docs/guides/card.jsx": "export default () => 1;\n",
	})
	if err := os.Remove(repo.Path("docs/guides/card.jsx")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(repo.Path("lib"), repo.Path("vendored")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("vendored", repo.Path("lib")); err != nil {
		t.Skip(err)
	}
	// A link beside a directory says nothing about the files in it, though
	// "./guides" could name either.
	if err := os.Symlink("page.mdx", repo.Path("docs/guides.md")); err != nil {
		t.Fatal(err)
	}
	repo.Commit(time.Now(), "vendor", map[string]string{"snippets/note.mdx": "Note, edited\n"})
	result, _ := runSnippetReview(t, config)
	if head := strings.Join(result.SnippetImpact.Head.Coverage.Limitations, " "); strings.Contains(head, "may still supply") {
		t.Errorf("head limitations %q", head)
	}
	var paths []string
	for _, s := range result.SnippetImpact.Snippets {
		paths = append(paths, fmt.Sprint(s.Path, " ", len(s.BrokenImports)))
	}
	if want := []string{"docs/guides/card.jsx 1", "snippets/note.mdx 0"}; !slices.Equal(paths, want) {
		t.Errorf("snippets %q, want %q", paths, want)
	}
}

// A site without a marker file has no known root.
func TestReviewBrokenImportsWithoutProjectRoot(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(time.Now().AddDate(-1, 0, 0), "base", map[string]string{
		"site/page.mdx": "import Snip from './snip'\nimport Full from './full.mdx'\nimport Comp from './comp'\nimport Kept from './kept'\n\n# Page\n<Snip />\n",
		"site/snip.mdx": "Snip\n",
		"site/full.mdx": "Full\n",
		"site/comp.jsx": "export default 1;\n",
		"site/kept.mdx": "Kept\n",
		"site/kept.md":  "Kept too\n",
	})
	for _, name := range []string{"snip.mdx", "full.mdx", "comp.jsx", "kept.mdx"} {
		if err := os.Remove(repo.Path("site/" + name)); err != nil {
			t.Fatal(err)
		}
	}
	repo.Commit(time.Now(), "remove", nil)
	config := filepath.Join(t.TempDir(), "trusted.json")
	if err := os.WriteFile(config, []byte(`{"profile":"mintlify","content_dir":"site"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	result, _ := runSnippetReview(t, config)
	want := map[string]string{"site/snip.mdx": "site/page.mdx", "site/full.mdx": "site/page.mdx", "site/comp.jsx": "site/page.mdx"}
	if got := brokenImports(t, result.SnippetImpact.Snippets); !reflect.DeepEqual(got, want) {
		t.Fatalf("broken imports:\n got %v\nwant %v", got, want)
	}
}

// A site can import a file kept beside it.
func TestReviewBrokenImportsOutsideProjectRoot(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(time.Now().AddDate(-1, 0, 0), "base", map[string]string{
		"site/docs.json": `{"name":"Site","navigation":{"pages":["page"]}}`,
		"site/page.mdx": "import { Card } from '../ui/card.jsx'\nimport Notes from '../NOTES.md'\nimport Guess from '../ui/guess'\nimport Kept from '../ui/kept'\n" +
			"import Beside from '../ui/beside'\nimport Sharp from '../ui/c#.jsx'\nimport Side from '../ui/panel/side.jsx'\nimport Top from '../ui/panel/top'\nimport Only from '../ui/only'\n\n# Page\n<Notes />\n",
		"site/snippets/a.md": "A\n",
		"ui/card.jsx":        "export const Card = () => null;\n",
		"ui/guess.jsx":       "export const Guess = () => 1;\n",
		"ui/kept.jsx":        strings.Repeat("export const Kept = () => 2;\n", 4),
		"ui/beside.jsx":      "export default 3;\n",
		"ui/beside.md":       "Beside\n",
		"ui/only.md":         "Only\n",
		"ui/c#.jsx":          "export default 4;\n",
		"ui/c.jsx":           "export default 5;\n",
		"ui/panel/side.jsx":  strings.Repeat("export const side = 6;\n", 4),
		"ui/panel/top.jsx":   strings.Repeat("export const top = 7;\n", 4),
		"NOTES.md":           "Notes\n",
	})
	// ui/beside.jsx and ui/c#.jsx still satisfy their imports, and no site
	// build finds ui/only.md without its extension.
	for _, name := range []string{"ui/only.md", "ui/card.jsx", "ui/guess.jsx", "ui/beside.md", "ui/c.jsx", "NOTES.md"} {
		if err := os.Remove(repo.Path(name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(repo.Path("ui/kept.jsx"), repo.Path("ui/kept.tsx")); err != nil {
		t.Fatal(err)
	}
	// A new case is a new name, also where the disk finds the file by the old one.
	for _, move := range [][]string{{"ui/panel", "ui/moving"}, {"ui/moving", "ui/Panel"}} {
		if out, err := exec.Command("git", "mv", move[0], move[1]).CombinedOutput(); err != nil {
			t.Fatalf("git mv: %v: %s", err, out)
		}
	}
	repo.Commit(time.Now(), "remove", nil)
	config := filepath.Join(t.TempDir(), "trusted.json")
	if err := os.WriteFile(config, []byte(`{"profile":"mintlify","content_dir":"site"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	result, _ := runSnippetReview(t, config)
	want := map[string]string{
		"ui/card.jsx": "site/page.mdx", "ui/guess.jsx": "site/page.mdx", "NOTES.md": "site/page.mdx",
		"ui/panel/side.jsx": "site/page.mdx", "ui/panel/top.jsx": "site/page.mdx",
	}
	if got := brokenImports(t, result.SnippetImpact.Snippets); !reflect.DeepEqual(got, want) {
		t.Fatalf("broken imports:\n got %v\nwant %v", got, want)
	}
	for _, s := range result.SnippetImpact.Snippets {
		if (len(s.BrokenConsumers) == 1) != (s.Path == "NOTES.md") {
			t.Errorf("%s: broken consumers %+v", s.Path, s.BrokenConsumers)
		}
	}
}
