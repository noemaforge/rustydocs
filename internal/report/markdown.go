// Package report provides portable single-run scan exports.
package report

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/noemaforge/rustydocs/internal/analyzer"
	"github.com/noemaforge/rustydocs/internal/config"
)

// GenerateMarkdown writes section findings, snippet provenance and diagnostics.
func GenerateMarkdown(results *analyzer.Results, cfg *config.Config, outputPath string) error {
	data := readableData(results, cfg)
	var sb strings.Builder
	fmt.Fprintf(&sb, "# Stale Documentation Report\n\nGenerated: %s | Threshold: %d days\n\n", data.GeneratedDate, data.ThresholdDays)
	fmt.Fprintf(&sb, "## Summary\n\n- **Files scanned:** %d\n- **Files with stale content:** %d (%.1f%%)\n- **Sections analyzed:** %d\n- **Stale sections:** %d (%.1f%%)\n- **Fresh sections:** %d\n- **Unknown sections:** %d\n", data.Summary.TotalFiles, data.Summary.StaleFiles, data.Summary.StaleFilesPct, data.Summary.TotalSections, data.Summary.StaleSections, data.Summary.StaleSectionsPct, data.Summary.FreshSections, data.Summary.UnknownSections)
	if data.Summary.FilesMissingHistory > 0 {
		fmt.Fprintf(&sb, "- **Files with no git history (own staleness unknown):** %d\n", data.Summary.FilesMissingHistory)
	}
	if data.BlameFailures > 0 {
		fmt.Fprintf(&sb, "- **Files git blame failed on (section ages unknown, the stale count may be too low):** %d\n", data.BlameFailures)
	}
	sb.WriteString("\n")
	if data.FileLevelOnly {
		sb.WriteString("File-only mode: sections were not analyzed; this is not a complete section inventory.\n\n")
	}
	writeFiles := func(title, intro string, files []FileData, empty string) {
		fmt.Fprintf(&sb, "## %s\n\n", title)
		if intro != "" && len(files) > 0 {
			fmt.Fprintf(&sb, "%s\n\n", intro)
		}
		if len(files) == 0 {
			fmt.Fprintf(&sb, "%s\n\n", empty)
		}
		for _, f := range files {
			fmt.Fprintf(&sb, "### %s\n\nHistory: %s\n\n", escapeMDCell(f.Path), f.HistoryStatus)
			if len(f.Sections) == 0 {
				sb.WriteString("No unknown section rows are available. See diagnostics for the file’s history or analysis status.\n\n")
				continue
			}
			sb.WriteString("| Line | Section | Effective Updated | Effective Age (days) | Effective Author | Effective Status | Own Updated | Own Age (days) | Own Status | Severity | Dependency evidence |\n|------|---------|-------------------|----------------------|------------------|------------------|-------------|----------------|------------|----------|---------------------|\n")
			for _, s := range f.Sections {
				evidence := s.Evidence
				if evidence == "" {
					evidence = "—"
				}
				fmt.Fprintf(&sb, "| L%d | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |\n", s.StartLine, escapeMDCell(s.Title),
					s.Effective.Date, s.Effective.Days, escapeMDCell(s.Author), s.Effective.Status,
					s.Own.Date, s.Own.Days, s.Own.Status, s.StalenessClass, escapeMDCell(evidence))
			}
			sb.WriteString("\n")
		}
	}
	writeFiles("Stale sections", "", data.Files, "No stale documentation found.")
	writeFiles("Sections made fresh by snippets", "These sections have stale own content and a supporting Git date within the cutoff. Their prose may still need review.", data.SnippetFiles, "No sections made fresh by snippets.")
	writeFiles("Unknown or partial history", "Effective dates can be available when own history is unknown or supporting evidence is incomplete.", data.UnknownFiles, "No files with unknown or partial history.")
	sb.WriteString("## Diagnostics\n\n")
	if len(data.Diagnostics) == 0 {
		sb.WriteString("No scan diagnostics.\n\n")
	}
	for _, d := range data.Diagnostics {
		fmt.Fprintf(&sb, "- %s\n", escapeMDCell(d))
	}
	heading := "Reusable usage"
	if len(data.Reusables) > 0 {
		heading = "Reusable Components"
	}
	fmt.Fprintf(&sb, "\n## %s\n\n", heading)
	fmt.Fprintln(&sb, data.ReusableCoverage)
	sb.WriteString("\n")
	if len(data.Reusables) == 0 {
		sb.WriteString("No resolved reusable components found.\n")
	} else {
		sb.WriteString("| Component | Last Updated | Age (days) | Status | Author | Consuming Pages | Consuming Sections |\n|---|---|---|---|---|---:|---:|\n")
		for _, r := range data.Reusables {
			fmt.Fprintf(&sb, "| %s | %s | %s | %s | %s | %d | %d |\n", escapeMDCell(r.Name), r.DateStr, r.Age, r.Status, escapeMDCell(r.Author), r.PageCount, r.SectionCount)
		}
	}
	if err := os.MkdirAll(filepath.Clean(filepath.Dir(outputPath)), 0750); err != nil {
		return err
	}
	return os.WriteFile(filepath.Clean(outputPath), []byte(sb.String()), 0600)
}

// escapeMDCell makes a value safe inside a Markdown table cell: an unescaped
// pipe would start a new column and a newline would break the row.
func escapeMDCell(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "|", "\\|")
	return s
}

// truncateRunes shortens s to at most maxRunes runes (rune-safe), appending an
// ellipsis when truncated. Shared by the Markdown and HTML reports.
func truncateRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes <= 3 {
		return string(r[:maxRunes])
	}
	return string(r[:maxRunes-3]) + "..."
}
