package report

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/noemaforge/rustydocs/internal/analyzer"
	"github.com/noemaforge/rustydocs/internal/git"
	"github.com/noemaforge/rustydocs/internal/parser"
)

const (
	// GitHubAnnotationLimit is how many annotations of each level GitHub
	// shows for one step; it drops the rest without a word.
	// https://docs.github.com/en/rest/checks/runs
	GitHubAnnotationLimit = 10
	// githubSummaryRows bounds each table of the job summary, and
	// githubTitleRunes each heading. GitHub rejects a step's summary over
	// 1 MiB, and headings come from the scanned pages.
	githubSummaryRows = 50
	githubTitleRunes  = 120
)

// Annotation levels are GitHub workflow command names.
const (
	GitHubError   = "error"
	GitHubWarning = "warning"
)

// GitHubAnnotation is one workflow command that annotates a line.
type GitHubAnnotation struct {
	Level string
	// Path is relative to the repository root. It is empty for an annotation
	// without a location.
	Path    string
	Line    int
	Title   string
	Message string
}

var (
	githubDataEscapes     = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	githubPropertyEscapes = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C")
)

// String renders the workflow command, without a newline. Titles, paths and
// messages can come from a pull request, so they are escaped the way GitHub's
// own toolkit does it, which keeps the command on one line.
func (a GitHubAnnotation) String() string {
	properties := []string{}
	if a.Path != "" {
		properties = append(properties, "file="+githubPropertyEscapes.Replace(a.Path))
		if a.Line > 0 {
			properties = append(properties, fmt.Sprintf("line=%d", a.Line))
		}
	}
	if a.Title != "" {
		properties = append(properties, "title="+githubPropertyEscapes.Replace(a.Title))
	}
	command := "::" + a.Level
	if len(properties) > 0 {
		command += " " + strings.Join(properties, ",")
	}
	return command + "::" + githubDataEscapes.Replace(a.Message)
}

// GitHubOutput is what one run shows in GitHub Actions. Annotations are most
// important first within each level. Summary is Markdown for the job summary.
type GitHubOutput struct {
	Annotations []GitHubAnnotation
	Summary     string
}

// WriteAnnotations writes the annotations GitHub will show, one to a line, and
// returns how many it left out.
func (o GitHubOutput) WriteAnnotations(w io.Writer) (omitted int, err error) {
	written := map[string]int{}
	for _, a := range o.Annotations {
		if written[a.Level] == GitHubAnnotationLimit {
			omitted++
			continue
		}
		written[a.Level]++
		if _, err := fmt.Fprintln(w, a.String()); err != nil {
			return omitted, err
		}
	}
	return omitted, nil
}

// githubSection is a section to list, with the age that put it there.
type githubSection struct {
	path, title, severity string
	line                  int
	days                  *int
	lowerBound            bool
	// located is false when path is not relative to the repository GitHub
	// checked out, as in a submodule.
	located bool
}

func (s githubSection) age() string {
	if s.days == nil {
		return "an unknown time"
	}
	age := count(*s.days, "day")
	if s.lowerBound {
		age = "at least " + age
	}
	return age
}

// oldestFirst orders sections by age, then by place.
func oldestFirst(a, b githubSection) int {
	days := func(s githubSection) int {
		if s.days == nil {
			return -1
		}
		return *s.days
	}
	return cmp.Or(cmp.Compare(days(b), days(a)), cmp.Compare(a.path, b.path), cmp.Compare(a.line, b.line))
}

// GitHubScan reports a full scan: a warning for each stale section, oldest
// first, and a summary with the policy's answer when there is a policy.
func GitHubScan(scan JSONReport, policy StalenessPolicy) GitHubOutput {
	root := ""
	for _, repo := range scan.Repositories {
		if repo.Path == "." {
			root = repo.ID
		}
	}
	stale := []githubSection{}
	for _, f := range scan.Files {
		located := root != "" && optionalID(f.RepositoryID) == root
		path := f.Path
		if !located {
			path = f.ContentPath
		}
		for _, s := range f.Sections {
			if s.IsStale {
				stale = append(stale, githubSection{path: path, title: s.Title, severity: s.Level, line: s.StartLine,
					days: s.AgeDays, lowerBound: isTrue(s.AgeIsLowerBound), located: located})
			}
		}
	}
	slices.SortFunc(stale, oldestFirst)

	out := GitHubOutput{}
	for _, s := range stale {
		annotation := GitHubAnnotation{
			Level: GitHubWarning, Path: s.path, Line: s.line, Title: "Stale section: " + truncateRunes(s.title, githubTitleRunes),
			Message: fmt.Sprintf("Last updated %s ago (%s). Check that it is still accurate.", s.age(), s.severity),
		}
		if !s.located {
			annotation.Path = ""
			annotation.Message = s.path + ": " + annotation.Message
		}
		out.Annotations = append(out.Annotations, annotation)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "### Documentation freshness\n\n%d of %s stale after %s, %d of unknown age, on %s.\n\n",
		scan.Summary.StaleSections, count(scan.Summary.TotalSections, "section"), count(scan.Config.ThresholdDays, "day"),
		scan.Summary.UnknownSections, count(scan.Summary.TotalFiles, "page"))
	if policy.Enabled() {
		result := policy.Evaluate(scan)
		switch {
		case len(result.Incomplete) > 0:
			fmt.Fprintf(&sb, "**Policy not checked** · %s\n\n", markdownCode(strings.Join(result.Incomplete, "; ")))
		case len(result.Violations) > 0:
			fmt.Fprintf(&sb, "**Policy failed** · %s\n\n", strings.Join(result.Violations, "; "))
		default:
			sb.WriteString("**Policy passed**\n\n")
		}
	}
	writeGitHubSections(&sb, "Stale sections, oldest first", "Last updated", stale)
	out.Summary = sb.String()
	return out
}

// GitHubReview reports a review. An edited section dates as fresh, so what is
// worth a warning on the diff is an edited section that was stale before the
// change: the edit hides how old the rest of its text is. Pages that still
// name a deleted or renamed file are errors. Stale sections the change left
// alone are not on the diff and appear only in the summary.
//
// doc is BuildAgentContext(in), which decides which sections the change touched.
func GitHubReview(in AgentContextInput, doc AgentContext) GitHubOutput {
	out := GitHubOutput{}
	broken := brokenReferences(doc.SnippetImpact)
	for _, b := range broken {
		out.Annotations = append(out.Annotations, b.annotation())
	}

	before := sectionsBefore(in)
	changes := map[string]*git.ReviewFile{}
	for i := range in.Review.Files {
		changes[in.Review.Files[i].Path] = &in.Review.Files[i]
	}
	chunks := headSections(in.Results)
	edited, others := []githubSection{}, []githubSection{}
	for _, f := range doc.Files {
		for _, s := range slices.Concat(f.TouchedSections, f.UntouchedSections) {
			row := githubSection{path: f.Path, title: s.Title, line: s.StartLine, located: true}
			old := before[sectionKey{f.Path, s.ID, s.StartLine}]
			if old != nil && old.IsStale && textEdited(s.Touch) {
				if rewritten(chunks[sectionPlace{f.Path, s.StartLine}], s.Touch.ChangedLines) {
					continue
				}
				row.line = editedLine(s, changes[f.Path])
				row.days, row.severity, row.lowerBound = old.AgeDays, old.Level, isTrue(old.AgeIsLowerBound)
				edited = append(edited, row)
				continue
			}
			if age := s.AgeEvidence; age.EffectiveIsStale && age.EffectiveAgeDays != nil {
				row.days, row.lowerBound = age.EffectiveAgeDays, isTrue(age.AgeIsLowerBound)
				row.severity = in.Config.GetStalenessClass(*row.days)
				others = append(others, row)
			}
		}
	}
	slices.SortFunc(edited, oldestFirst)
	slices.SortFunc(others, oldestFirst)
	for _, s := range edited {
		out.Annotations = append(out.Annotations, GitHubAnnotation{
			Level: GitHubWarning, Path: s.path, Line: s.line, Title: "Section was stale: " + truncateRunes(s.title, githubTitleRunes),
			Message: fmt.Sprintf("Before this change, this section was last updated %s ago. Check that the rest of it is still accurate.", s.age()),
		})
	}

	var sb strings.Builder
	sb.WriteString("### Documentation review\n\n")
	if len(doc.Files) == 0 {
		sb.WriteString("No documentation pages changed.\n\n")
	} else {
		fmt.Fprintf(&sb, "%s changed. Sections are stale after %s.\n\n", count(len(doc.Files), "page"), count(in.Config.ThresholdDays, "day"))
	}
	if doc.Coverage != nil && !doc.Coverage.Complete {
		fmt.Fprintf(&sb, "**Some evidence is missing**, so this summary may be too short · %s\n\n", markdownCode(strings.Join(doc.Coverage.IncompleteReasons, ", ")))
	}
	if len(broken) > 0 {
		sb.WriteString("**References to deleted or renamed files**\n\n| Page | Missing file | Now at |\n|---|---|---|\n")
		for _, b := range broken[:min(len(broken), githubSummaryRows)] {
			fmt.Fprintf(&sb, "| %s | %s | %s |\n", markdownCode(fmt.Sprintf("%s:%d", b.page, b.line)), markdownCode(b.missing), markdownCode(b.renamedTo))
		}
		writeOmittedRows(&sb, len(broken))
	}
	writeGitHubSections(&sb, "Edited sections that were stale before this change", "Last updated before", edited)
	writeGitHubSections(&sb, "Other stale sections on the changed pages", "Last updated", others)
	out.Summary = sb.String()
	return out
}

func writeGitHubSections(sb *strings.Builder, heading, age string, sections []githubSection) {
	if len(sections) == 0 {
		return
	}
	fmt.Fprintf(sb, "**%s**\n\n| Page | Section | Severity | %s |\n|---|---|---|---|\n", heading, age)
	for _, s := range sections[:min(len(sections), githubSummaryRows)] {
		fmt.Fprintf(sb, "| %s | %s | %s | %s ago |\n", markdownCode(fmt.Sprintf("%s:%d", s.path, s.line)),
			markdownCode(truncateRunes(s.title, githubTitleRunes)), s.severity, s.age())
	}
	writeOmittedRows(sb, len(sections))
}

func writeOmittedRows(sb *strings.Builder, total int) {
	if more := total - githubSummaryRows; more > 0 {
		fmt.Fprintf(sb, "\n%d more in the JSON report.\n", more)
	}
	sb.WriteString("\n")
}

func isTrue(b *bool) bool { return b != nil && *b }

// sectionKey identifies a head section in a comparison row.
type sectionKey struct {
	path, id string
	line     int
}

type sectionPlace struct {
	path string
	line int
}

// sectionsBefore maps head sections to their merge-base evidence, pairing the
// sections of a renamed page with those at its old path.
func sectionsBefore(in AgentContextInput) map[sectionKey]*JSONSection {
	before := map[sectionKey]*JSONSection{}
	if in.Comparison == nil {
		return before
	}
	paired := pairRenamedSections(in.Review.Files, in.Comparison.Sections)
	for i := range in.Comparison.Sections {
		row := &in.Comparison.Sections[i]
		if row.After == nil {
			continue
		}
		old := row.Before
		if pair := paired[row]; old == nil && pair != nil {
			old = pair.Before
		}
		if old != nil {
			before[sectionKey{row.After.Path, row.ID, row.After.Section.StartLine}] = &old.Section
		}
	}
	return before
}

// textEdited reports whether the change edited the section's own text, rather
// than only an import it uses.
func textEdited(touch *AgentTouch) bool {
	return touch != nil && slices.ContainsFunc(touch.By, func(by string) bool { return by != "import_changed" })
}

// editedLine is a line of the section that the diff shows: its first changed
// line or, when the edit only removed text, the line before the removal.
func editedLine(s AgentSection, change *git.ReviewFile) int {
	if len(s.Touch.ChangedLines) > 0 {
		return s.Touch.ChangedLines[0].Start
	}
	if change != nil {
		for _, anchor := range change.RemovalAnchors {
			if anchor >= s.StartLine && anchor <= s.EndLine {
				return anchor
			}
		}
	}
	return s.StartLine
}

// headSections maps each head section's place to its parsed text.
func headSections(results *analyzer.Results) map[sectionPlace]parser.Section {
	sections := map[sectionPlace]parser.Section{}
	for _, f := range results.Files {
		path := location(results, f.Path, f.RelativePath).Path
		for _, s := range f.Sections {
			sections[sectionPlace{path, s.StartLine}] = s
		}
	}
	return sections
}

// rewritten reports whether the change touched every line of the section's
// text, its heading aside, which leaves no old line to check.
func rewritten(section parser.Section, changed []git.LineRange) bool {
	if len(section.Lines) == 0 || len(changed) == 0 {
		return false
	}
	for _, line := range section.Lines {
		if section.IsHeader && line.LineNumber == section.StartLine || strings.TrimSpace(line.Content) == "" {
			continue
		}
		if len(intersectRanges(changed, line.LineNumber, line.LineNumber)) == 0 {
			return false
		}
	}
	return true
}

// brokenReference is a head page that still names a deleted or renamed file.
type brokenReference struct {
	page               string
	line               int
	missing, renamedTo string
}

func (b brokenReference) annotation() GitHubAnnotation {
	a := GitHubAnnotation{
		Level: GitHubError, Path: b.page, Line: b.line, Title: "Reference to a deleted file",
		Message: fmt.Sprintf("This page still references %s, which this change deletes.", b.missing),
	}
	if b.renamedTo != "" {
		a.Title = "Reference to a renamed file"
		a.Message = fmt.Sprintf("This page still references %s, which this change renames to %s.", b.missing, b.renamedTo)
	}
	return a
}

// brokenReferences lists each page once per missing file, at its import when
// it has one, since that is the line that breaks the build.
func brokenReferences(impact *AgentSnippetImpact) []brokenReference {
	broken := []brokenReference{}
	if impact == nil {
		return broken
	}
	for _, snippet := range impact.Snippets {
		missing, renamedTo := snippet.Path, ""
		if snippet.OldPath != "" {
			missing, renamedTo = snippet.OldPath, snippet.Path
		}
		seen := map[string]bool{}
		add := func(page string, references []ReferenceLocation) {
			if seen[page] {
				return
			}
			seen[page] = true
			line := 1
			if len(references) > 0 {
				line = references[0].Line
			}
			broken = append(broken, brokenReference{page: page, line: line, missing: missing, renamedTo: renamedTo})
		}
		for _, page := range snippet.BrokenImports {
			add(page.Path, page.References)
		}
		for _, consumer := range snippet.BrokenConsumers {
			add(consumer.Path, consumer.References)
		}
	}
	slices.SortFunc(broken, func(a, b brokenReference) int {
		return cmp.Or(cmp.Compare(a.page, b.page), cmp.Compare(a.line, b.line), cmp.Compare(a.missing, b.missing))
	})
	return broken
}
