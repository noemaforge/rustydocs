package report

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/noemaforge/rustydocs/internal/analyzer"
	"github.com/noemaforge/rustydocs/internal/git"
)

func TestDependencyIndexReversesCapturedReferences(t *testing.T) {
	root, nested := "root", "nested"
	section := func(id, title string, start int, deps ...JSONDependency) JSONSection {
		return JSONSection{ID: id, Title: title, HeadingPath: []string{"Guide", title}, StartLine: start, Dependencies: deps}
	}
	reference := func(id string, line, column int, status string) JSONDependency {
		return JSONDependency{Line: line, Column: column, Status: status, ReusableIDs: []string{id}}
	}
	scan := JSONReport{
		Repositories: []analyzer.Repository{{ID: root, Path: "."}, {ID: nested, Path: "module"}},
		Config:       JSONConfig{Reusables: JSONReusableConfig{ImportMap: true}},
		Coverage:     JSONCoverage{AnalyzedFiles: 2},
		Reusables: []JSONReusable{
			{ID: "nested", Name: "snippets/shared.mdx", RepositoryID: &nested, ResolutionStatus: "resolved"},
			{ID: "root", Name: "snippets/shared.mdx", RepositoryID: &root, ResolutionStatus: "resolved", HistoryStatus: "missing"},
			{ID: "unused", Name: "snippets/unused.mdx", RepositoryID: &root, ResolutionStatus: "resolved"},
		},
		Files: []JSONFile{
			{ID: "B", Path: "docs/b.mdx", RepositoryID: &root, Sections: []JSONSection{
				section("b1", "Second page", 3, reference("root", 4, 1, "resolved")),
			}},
			{ID: "A", Path: "docs/a.mdx", RepositoryID: &root, Sections: []JSONSection{
				section("a2", "Another heading", 10, reference("root", 12, 1, "resolved"), reference("nested", 12, 1, "resolved")),
				section("a1", "First heading", 1, reference("root", 2, 30, "resolved"), reference("root", 2, 3, "resolved")),
			}},
		},
	}
	index := NewDependencyIndex(scan)
	if index.Coverage.Status != "complete" || index.Coverage.Scope != "configured_tree" || len(index.Coverage.Limitations) != 0 {
		t.Fatalf("coverage = %+v", index.Coverage)
	}
	if len(index.Reusables) != 2 {
		t.Fatalf("reusables = %+v", index.Reusables)
	}
	shared := index.Reusables[0]
	if shared.ReusableID != "root" || shared.Path != "snippets/shared.mdx" || optionalID(shared.RepositoryID) != root ||
		shared.PageCount != 2 || shared.SectionCount != 3 {
		t.Fatalf("shared usage = %+v", shared)
	}
	if first := shared.Consumers[0]; first.FileID != "A" || first.SectionID != "a1" || first.Title != "First heading" ||
		!slices.Equal(first.HeadingPath, []string{"Guide", "First heading"}) ||
		!slices.Equal(first.References, []ReferenceLocation{{Line: 2, Column: 3}, {Line: 2, Column: 30}}) {
		t.Fatalf("first consumer = %+v", first)
	}
	if module := index.Reusables[1]; optionalID(module.RepositoryID) != nested || module.PageCount != 1 || module.SectionCount != 1 {
		t.Fatalf("nested usage = %+v", module)
	}
	slices.Reverse(scan.Files[1].Sections)
	slices.Reverse(scan.Files)
	slices.Reverse(scan.Reusables)
	if reversed := NewDependencyIndex(scan); !reflect.DeepEqual(index, reversed) {
		t.Fatalf("reverse lookup depends on snapshot order:\nfirst %+v\nreversed %+v", index, reversed)
	}
}

func TestDependencyIndexQualifiesPartialCoverage(t *testing.T) {
	scan := JSONReport{
		Review:   &git.Review{},
		Config:   JSONConfig{FileLevelOnly: true},
		Coverage: JSONCoverage{AnalyzedFiles: 1, FailedFiles: 1, ExtensionSkippedFiles: 2},
		Reusables: []JSONReusable{
			{ID: "known", Name: "source.md", ResolutionStatus: "resolved", HistoryStatus: "missing"},
		},
		Files: []JSONFile{{ID: "page", Path: "page.md", Sections: []JSONSection{{ID: "section", Dependencies: []JSONDependency{
			{Line: 1, Column: 1, Status: "unresolved", ReusableIDs: []string{"known"}},
			{Line: 2, Column: 1, Status: "partial"},
			{Line: 3, Column: 1, Status: "skipped"},
		}}}}},
	}
	index := NewDependencyIndex(scan)
	c := index.Coverage
	if c.Scope != "changed_files" || c.Status != "partial" || c.UnresolvedReferences != 1 || c.PartialReferences != 1 ||
		c.SkippedReferences != 1 || c.FailedFiles != 1 || c.ExtensionSkippedFiles != 2 || len(c.Limitations) != 5 {
		t.Fatalf("coverage = %+v", c)
	}
	if len(index.Reusables) != 1 || index.Reusables[0].PageCount != 1 {
		t.Fatalf("known dependency from unresolved reference was dropped: %+v", index.Reusables)
	}
}

func TestSnippetImpactUsesExactPathsAtRelevantRevisions(t *testing.T) {
	root, nested := "root", "nested"
	usage := func(id, path string, repositoryID *string) ReusableUsage {
		return ReusableUsage{ReusableID: id, Path: path, RepositoryID: repositoryID, PageCount: 1, SectionCount: 1,
			Consumers: []ReusableConsumer{{
				FileID: "file", Path: "docs/consumer.mdx", SectionID: "heading", Title: "Usage",
				References: []ReferenceLocation{{Line: 5, Column: 9}},
			}},
		}
	}
	complete := DependencyCoverage{Scope: "configured_tree", Status: "complete"}
	head := &DependencyIndex{rootRepository: root, Coverage: complete, Reusables: []ReusableUsage{
		usage("modified", "includes/modified.mdx", &root),
		usage("new", "includes/z-renamed.mdx", &root),
		usage("module", "includes/nested.mdx", &nested),
	}}
	base := &DependencyIndex{rootRepository: root, Coverage: complete, Reusables: []ReusableUsage{
		usage("deleted", "includes/deleted.mdx", &root),
		usage("old", "includes/a-renamed.mdx", &root),
	}}
	changes := []git.ReviewFile{
		{Path: "includes/z-renamed.mdx", OldPath: "includes/a-renamed.mdx", Status: "renamed"},
		{Path: "includes/unused.mdx", Status: "added"},
		{Path: "includes/deleted.mdx", Status: "deleted"},
		{Path: "includes/modified.mdx", Status: "modified"},
		{Path: "includes/nested.mdx", Status: "modified"},
		{Path: "includes/Modified.mdx", Status: "modified"},
	}
	impact := BuildSnippetImpact(changes, head, base, "head-rev", "merge-base-rev")
	if got := impact.Snippets; len(got) != 3 || got[0].Base.ReusableID != "deleted" || got[0].Head != nil ||
		got[1].Head.ReusableID != "modified" || got[1].Base != nil ||
		got[2].Base.ReusableID != "old" || got[2].Head.ReusableID != "new" {
		t.Fatalf("impact = %+v", impact)
	}
	var md bytes.Buffer
	if err := WriteSnippetImpactMarkdown(&md, impact); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# Snippet impact", "merge-base-rev", "includes/a-renamed.mdx", "includes/z-renamed.mdx", "Consuming pages **1**", "docs/consumer.mdx", "Usage", "L5:C9"} {
		if !strings.Contains(md.String(), want) {
			t.Errorf("impact Markdown missing %q:\n%s", want, &md)
		}
	}
	if incomplete := BuildSnippetImpact(changes, head, nil, "head-rev", "merge-base-rev"); incomplete.Base.Coverage.Status != "unavailable" || len(incomplete.Snippets) != 2 {
		t.Fatalf("missing merge-base evidence was hidden: %+v", incomplete)
	}
	if modified := BuildSnippetImpact(changes[3:4], head, nil, "head-rev", "merge-base-rev"); modified.Base != nil || len(modified.Snippets) != 1 {
		t.Fatalf("unexpected merge-base evidence: %+v", modified)
	}
}
