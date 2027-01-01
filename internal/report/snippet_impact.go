package report

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/noemaforge/rustydocs/internal/config"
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
// for a removed path. An absent side has no observed consumers. For a removed
// path, BrokenConsumers are the head sections still rendering it and
// BrokenImports the head pages still importing it, rendered or not.
type ChangedSnippet struct {
	BrokenConsumers []ReusableConsumer `json:"broken_consumers"`
	BrokenImports   []ReusableImport   `json:"broken_imports"`
	Path            string             `json:"path"`
	OldPath         string             `json:"old_path,omitempty"`
	Status          string             `json:"status"`
	Head            *ReusableUsage     `json:"head,omitempty"`
	Base            *ReusableUsage     `json:"base,omitempty"`
}

// BuildSnippetImpact joins diff paths against each side's root repository by
// exact repo-relative path. A path becomes a snippet only through dependency
// evidence at an applicable revision, or through an import left at head.
func BuildSnippetImpact(changes []git.ReviewFile, head, base *DependencyIndex, headRevision, baseRevision string) *SnippetImpact {
	impact := &SnippetImpact{
		Head:     SnippetImpactEvidence{Revision: headRevision, Coverage: impactCoverage(head)},
		Snippets: []ChangedSnippet{},
	}
	headPaths, basePaths := rootUsagePaths(head), rootUsagePaths(base)
	unknown := false
	for _, change := range changes {
		entry := ChangedSnippet{Path: change.Path, OldPath: change.OldPath, Status: change.Status}
		named := false
		switch change.Status {
		case "deleted":
			entry.Base = basePaths[change.Path]
		case "renamed":
			entry.Base = basePaths[change.OldPath]
			entry.Head = headPaths[change.Path]
		case "added", "modified":
			entry.Head = headPaths[change.Path]
		}
		if old := change.RemovedPath(); old != "" {
			if head != nil && head.rootRepository != "" && head.Coverage.Status != "unavailable" {
				entry.BrokenConsumers = nonnil(head.missing[old])
				entry.BrokenImports = nonnil(head.missingImports[old])
				if change.OldPathUnknown && len(entry.BrokenConsumers)+len(entry.BrokenImports) > 0 {
					// Something names the path, and may still find it.
					entry.BrokenConsumers, entry.BrokenImports = nil, nil
					unknown = true
					named = true
				}
			}
			if impact.Base == nil {
				impact.Base = &SnippetImpactEvidence{Revision: baseRevision, Coverage: impactCoverage(base)}
			}
		}
		if named || entry.Head != nil || entry.Base != nil || len(entry.BrokenConsumers) > 0 || len(entry.BrokenImports) > 0 {
			impact.Snippets = append(impact.Snippets, entry)
		}
	}
	if unknown {
		impact.Head.Coverage.limit("Symbolic links or submodule entries may still supply a removed path, so whether what still names it is broken is not known.")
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
	coverage.Limitations = slices.Clone(coverage.Limitations)
	if index.rootRepository == "" {
		coverage.Limitations = nonnil(coverage.Limitations)
		coverage.limit("The root repository could not be identified.")
	}
	return coverage
}

// SnippetImpactMarker identifies a Markdown artifact managed by rustydocs.
const SnippetImpactMarker = config.SnippetImpactMarker

// WriteSnippetImpactMarkdown presents the observed consumers beside each
// changed snippet and describes the scope of the evidence.
func WriteSnippetImpactMarkdown(w io.Writer, impact *SnippetImpact) error {
	var sb strings.Builder
	sb.WriteString(SnippetImpactMarker + "\n# Snippet impact\n\n")
	if impact == nil {
		sb.WriteString("This review did not collect snippet dependency evidence.\n")
		_, err := io.WriteString(w, sb.String())
		return err
	}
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
			switch {
			case snippet.BrokenConsumers == nil:
				sb.WriteString("**Broken consumers at head** · Lookup unavailable.\n\n")
			case len(snippet.BrokenConsumers) == 0:
				sb.WriteString("**Broken consumers at head** · None found.\n\n")
			default:
				sb.WriteString("**Broken consumers at head** · Still referencing the old path.\n\n")
				writeConsumers(&sb, snippet.BrokenConsumers)
			}
			if len(snippet.BrokenImports) > 0 {
				sb.WriteString("**Broken imports at head** · Still importing the old path.\n\n| Page | Import locations |\n|---|---|\n")
				for _, page := range snippet.BrokenImports {
					fmt.Fprintf(&sb, "| %s | %s |\n", markdownCode(page.Path), locationList(page.References))
				}
				sb.WriteString("\n")
			}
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
	writeConsumers(sb, usage.Consumers)
}

func writeConsumers(sb *strings.Builder, consumers []ReusableConsumer) {
	sb.WriteString("| Page | Section | Reference locations |\n|---|---|---|\n")
	for _, consumer := range consumers {
		heading := consumer.Title
		if len(consumer.HeadingPath) > 0 {
			heading = strings.Join(consumer.HeadingPath, " / ")
		}
		fmt.Fprintf(sb, "| %s | %s | %s |\n", markdownCode(consumer.Path), markdownCode(heading), locationList(consumer.References))
	}
	sb.WriteString("\n")
}

func locationList(refs []ReferenceLocation) string {
	locations := make([]string, 0, len(refs))
	for _, ref := range refs {
		locations = append(locations, fmt.Sprintf("L%d:C%d", ref.Line, ref.Column))
	}
	return strings.Join(locations, ", ")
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
