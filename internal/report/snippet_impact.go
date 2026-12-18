package report

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/noemaforge/rustydocs/internal/git"
)

// SnippetImpact lists changed supporting files with consumers found at the
// relevant revisions. It is separate from the files selected for review.
type SnippetImpact struct {
	Head     SnippetImpactEvidence  `json:"head"`
	Base     *SnippetImpactEvidence `json:"base,omitempty"`
	Snippets []ChangedSnippet       `json:"snippets"`
}

type SnippetImpactEvidence struct {
	Revision string             `json:"revision"`
	Coverage DependencyCoverage `json:"coverage"`
}

// ChangedSnippet carries head usage for a current path and merge-base usage
// for a removed path. An absent side has no observed consumers.
type ChangedSnippet struct {
	Path    string         `json:"path"`
	OldPath string         `json:"old_path,omitempty"`
	Status  string         `json:"status"`
	Head    *ReusableUsage `json:"head,omitempty"`
	Base    *ReusableUsage `json:"base,omitempty"`
}

// BuildSnippetImpact joins diff paths against each side's root repository by
// exact repo-relative path. A path becomes a snippet only through dependency
// evidence at an applicable revision.
func BuildSnippetImpact(changes []git.ReviewFile, head, base *DependencyIndex, headRevision, baseRevision string) *SnippetImpact {
	impact := &SnippetImpact{
		Head:     SnippetImpactEvidence{Revision: headRevision, Coverage: impactCoverage(head)},
		Snippets: []ChangedSnippet{},
	}
	headPaths, basePaths := rootUsagePaths(head), rootUsagePaths(base)
	for _, change := range changes {
		entry := ChangedSnippet{Path: change.Path, OldPath: change.OldPath, Status: change.Status}
		switch change.Status {
		case "deleted":
			entry.Base = basePaths[change.Path]
		case "renamed":
			entry.Base = basePaths[change.OldPath]
			entry.Head = headPaths[change.Path]
		case "added", "modified":
			entry.Head = headPaths[change.Path]
		}
		if impact.Base == nil && (change.Status == "deleted" || change.Status == "renamed") {
			impact.Base = &SnippetImpactEvidence{Revision: baseRevision, Coverage: impactCoverage(base)}
		}
		if entry.Head != nil || entry.Base != nil {
			impact.Snippets = append(impact.Snippets, entry)
		}
	}
	slices.SortFunc(impact.Snippets, func(a, b ChangedSnippet) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.OldPath, b.OldPath), cmp.Compare(a.Status, b.Status))
	})
	return impact
}

func rootUsagePaths(index *DependencyIndex) map[string]*ReusableUsage {
	paths := map[string]*ReusableUsage{}
	if index != nil && index.rootRepository != "" {
		for i := range index.Reusables {
			usage := &index.Reusables[i]
			if optionalID(usage.RepositoryID) == index.rootRepository {
				paths[usage.Path] = usage
			}
		}
	}
	return paths
}

func impactCoverage(index *DependencyIndex) DependencyCoverage {
	if index == nil {
		return DependencyCoverage{
			Scope: "configured_tree", Status: "unavailable",
			Limitations:  []string{"The dependency scan was unavailable for this revision."},
			JSONCoverage: JSONCoverage{SkippedExtensions: []string{}, PrunedDirectoryNames: []string{}},
		}
	}
	coverage := index.Coverage
	if index.rootRepository == "" {
		coverage.Limitations = nonnil(coverage.Limitations)
		coverage.limit("The root repository could not be identified.")
	}
	return coverage
}

// WriteSnippetImpactMarkdown presents the observed consumers beside each
// changed snippet and describes the scope of the evidence.
func WriteSnippetImpactMarkdown(w io.Writer, impact *SnippetImpact) error {
	var sb strings.Builder
	sb.WriteString("# Snippet impact\n\n")
	writeCoverage := func(label string, evidence SnippetImpactEvidence) {
		fmt.Fprintf(&sb, "- **%s** (%s) · %s\n", label, markdownCode(evidence.Revision), coverageDescription(evidence.Coverage))
	}
	writeCoverage("Head", impact.Head)
	if impact.Base != nil {
		writeCoverage("Merge base", *impact.Base)
	}
	sb.WriteString("\n")
	if len(impact.Snippets) == 0 {
		sb.WriteString("No resolved consumers of changed snippets were found.\n")
	}
	for _, snippet := range impact.Snippets {
		if snippet.Status == "renamed" {
			fmt.Fprintf(&sb, "## %s → %s (%s)\n\n", markdownCode(snippet.OldPath), markdownCode(snippet.Path), snippet.Status)
		} else {
			fmt.Fprintf(&sb, "## %s (%s)\n\n", markdownCode(snippet.Path), snippet.Status)
		}
		if snippet.Status != "deleted" {
			writeUsageMarkdown(&sb, "Head", snippet.Head, impact.Head.Coverage)
		}
		if snippet.Status == "deleted" || snippet.Status == "renamed" {
			writeUsageMarkdown(&sb, "Merge base", snippet.Base, impact.Base.Coverage)
		}
	}
	_, err := io.WriteString(w, sb.String())
	return err
}

func writeUsageMarkdown(sb *strings.Builder, label string, usage *ReusableUsage, coverage DependencyCoverage) {
	if usage == nil {
		message := "No resolved consumers found."
		if coverage.Status == "unavailable" {
			message = "Consumer evidence unavailable."
		}
		fmt.Fprintf(sb, "**%s** · %s\n\n", label, message)
		return
	}
	fmt.Fprintf(sb, "**%s** · Consuming pages **%d**, consuming sections **%d**\n\n", label, usage.PageCount, usage.SectionCount)
	sb.WriteString("| Page | Section | Reference locations |\n|---|---|---|\n")
	for _, consumer := range usage.Consumers {
		heading := consumer.Title
		if len(consumer.HeadingPath) > 0 {
			heading = strings.Join(consumer.HeadingPath, " / ")
		}
		references := make([]string, 0, len(consumer.References))
		for _, ref := range consumer.References {
			references = append(references, fmt.Sprintf("L%d:C%d", ref.Line, ref.Column))
		}
		fmt.Fprintf(sb, "| %s | %s | %s |\n", markdownCode(consumer.Path), markdownCode(heading), strings.Join(references, ", "))
	}
	sb.WriteString("\n")
}

var markdownCodeEscapes = strings.NewReplacer("\r", "\\r", "\n", "\\n", "\t", "\\t", "|", "\\u007c")

// markdownCode escapes Markdown, HTML and GFM autolinks in untrusted text.
// Escaped control characters and pipes also keep each value in its table cell.
func markdownCode(value string) string {
	if value == "" {
		return "—"
	}
	value = markdownCodeEscapes.Replace(value)
	longest, run := 0, 0
	for _, char := range value {
		if char != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	delimiter := strings.Repeat("`", longest+1)
	return delimiter + " " + value + " " + delimiter
}
