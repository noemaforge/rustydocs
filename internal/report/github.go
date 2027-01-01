package report

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"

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
//
// Paths and messages can quote a pull request, so they are escaped. That is
// not enough for the text on either side of the "::" that ends the
// properties: the runner looks for it by the rules of a language, which do
// not see it next to some characters, and then it takes a "##[name]" anywhere
// in the line for a command. So Title and the first word of Message must be
// our own text, never quoted text.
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
	githubDataEscapes     = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", "##[", "## [")
	githubPropertyEscapes = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C", "##[", "## [")
)

// unlinked names the annotation's place in its message. It is for a page that
// is not in the repository GitHub checked out, where its path would be wrong.
func (a GitHubAnnotation) unlinked() GitHubAnnotation {
	if a.Path != "" {
		a.Message = fmt.Sprintf("In %s:%d: %s", a.Path, a.Line, a.Message)
		a.Path, a.Line = "", 0
	}
	return a
}

// String renders the workflow command, without a newline.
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

// Unlinked returns the output for a repository that GitHub did not check out.
func (o GitHubOutput) Unlinked() GitHubOutput {
	annotations := make([]GitHubAnnotation, len(o.Annotations))
	for i, a := range o.Annotations {
		annotations[i] = a.unlinked()
	}
	o.Annotations = annotations
	return o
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
	// located is false when path is not relative to the scan's main
	// repository, as in a submodule.
	located bool
}

// name is the section's heading, for a message.
func (s githubSection) name() string { return `"` + truncateRunes(s.title, githubTitleRunes) + `"` }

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
// first, and a summary with the policy's answer, nil when there is no policy.
func GitHubScan(scan JSONReport, policy *PolicyResult) GitHubOutput {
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
			Level: GitHubWarning, Path: s.path, Line: s.line, Title: "Stale section",
			Message: fmt.Sprintf("%s was last updated %s ago (%s). Check that it is still accurate.", s.name(), s.age(), s.severity),
		}
		if !s.located {
			annotation = annotation.unlinked()
		}
		out.Annotations = append(out.Annotations, annotation)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "### Documentation freshness\n\n%d of %s stale after %s, %d of unknown age, on %s.\n\n",
		scan.Summary.StaleSections, count(scan.Summary.TotalSections, "section"), count(scan.Config.ThresholdDays, "day"),
		scan.Summary.UnknownSections, count(scan.Summary.TotalFiles, "page"))
	if policy != nil {
		switch {
		case len(policy.Incomplete) > 0:
			fmt.Fprintf(&sb, "**Policy not checked** · %s\n\n", markdownCode(strings.Join(policy.Incomplete, "; ")))
		case len(policy.Violations) > 0:
			fmt.Fprintf(&sb, "**Policy failed** · %s\n\n", strings.Join(policy.Violations, "; "))
		default:
			sb.WriteString("**Policy passed**\n\n")
		}
	}
	writeGitHubSections(&sb, "Stale sections, oldest first", "Last updated", stale, githubMoreInReport)
	out.Summary = sb.String()
	return out
}

// GitHubReview reports a review. An edited section dates as fresh, so what is
// worth a warning on the diff is an edited section that was stale before the
// change: the edit hides how old the rest of its text is. Pages that still
// name a deleted or renamed file are errors. Stale sections whose text the
// change left alone appear only in the summary.
//
// doc is BuildAgentContext(in), which decides which sections the change touched.
func GitHubReview(in AgentContextInput, doc AgentContext) GitHubOutput {
	out := GitHubOutput{}
	broken := brokenReferences(doc.SnippetImpact)
	for _, b := range broken {
		out.Annotations = append(out.Annotations, b.annotation())
	}

	prior := priorSections(in)
	changes := map[string]*git.ReviewFile{}
	for i := range in.Review.Files {
		changes[in.Review.Files[i].Path] = &in.Review.Files[i]
	}
	edited, others := []githubSection{}, []githubSection{}
	for _, f := range doc.Files {
		for _, s := range slices.Concat(f.TouchedSections, f.UntouchedSections) {
			row := githubSection{path: f.Path, title: s.Title, line: s.StartLine, located: true}
			old, change := prior[sectionKey{f.Path, s.ID, s.StartLine}], ""
			if old != nil && old.section.IsStale {
				row.days, row.severity, row.lowerBound = old.section.AgeDays, old.section.Level, isTrue(old.section.AgeIsLowerBound)
				change = old.change
			}
			line, onDiff := editedLine(s, changes[f.Path])
			age := s.AgeEvidence
			switch {
			case onDiff && (change == "direct" || change == "both" || change == "unknown"):
				row.line = line
				edited = append(edited, row)
			case change == "unchanged":
				// A blank line next to the section can date it as fresh, but
				// its text is as old as it was.
				others = append(others, row)
			case age.EffectiveIsStale && age.EffectiveAgeDays != nil:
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
			Level: GitHubWarning, Path: s.path, Line: s.line, Title: "Edited section was stale",
			Message: fmt.Sprintf("Before this change, %s was last updated %s ago. Check that its unchanged text is still accurate.", s.name(), s.age()),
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
		writeOmittedRows(&sb, len(broken), githubMoreInReport)
	}
	writeGitHubSections(&sb, "Edited sections that were stale before this change", "Last updated before", edited,
		"%d more. Run the review with --compare to list them in comparison.json.")
	writeGitHubSections(&sb, "Other stale sections on the changed pages", "Last updated", others, githubMoreInReport)
	out.Summary = sb.String()
	return out
}

const githubMoreInReport = "%d more in the JSON report."

func writeGitHubSections(sb *strings.Builder, heading, age string, sections []githubSection, more string) {
	if len(sections) == 0 {
		return
	}
	fmt.Fprintf(sb, "**%s**\n\n| Page | Section | Severity | %s |\n|---|---|---|---|\n", heading, age)
	for _, s := range sections[:min(len(sections), githubSummaryRows)] {
		fmt.Fprintf(sb, "| %s | %s | %s | %s ago |\n", markdownCode(fmt.Sprintf("%s:%d", s.path, s.line)),
			markdownCode(truncateRunes(s.title, githubTitleRunes)), s.severity, s.age())
	}
	writeOmittedRows(sb, len(sections), more)
}

func writeOmittedRows(sb *strings.Builder, total int, more string) {
	if omitted := total - githubSummaryRows; omitted > 0 {
		fmt.Fprintf(sb, "\n"+more+"\n", omitted)
	}
	sb.WriteString("\n")
}

func isTrue(b *bool) bool { return b != nil && *b }

// sectionKey identifies a head section in a comparison row.
type sectionKey struct {
	path, id string
	line     int
}

// priorSection is a head section's merge-base evidence.
type priorSection struct {
	section *JSONSection
	// change is a ComparisonSection.Change value.
	change string
}

// priorSections maps head sections to their merge-base evidence. The
// comparison pairs sections by heading, so a section under a new or repeated
// heading is paired here by the lines it kept.
func priorSections(in AgentContextInput) map[sectionKey]*priorSection {
	prior := map[sectionKey]*priorSection{}
	if in.Comparison == nil {
		return prior
	}
	rows := in.Comparison.Sections
	changes := map[string]*git.ReviewFile{}
	for i := range in.Review.Files {
		changes[in.Review.Files[i].Path] = &in.Review.Files[i]
	}
	unpaired := map[string][]*JSONSection{}
	paired := pairRenamedSections(in.Review.Files, rows)
	for i := range rows {
		if row := &rows[i]; row.Before != nil && row.After == nil && paired[row] == nil {
			unpaired[row.Before.Path] = append(unpaired[row.Before.Path], &row.Before.Section)
		}
	}
	text := headSections(in.Results)
	for i := range rows {
		row := &rows[i]
		if row.After == nil {
			continue
		}
		after := &row.After.Section
		var old *JSONSection
		if row.Before != nil {
			old = &row.Before.Section
		} else if pair := paired[row]; pair != nil {
			old = &pair.Before.Section
		} else if change := changes[row.After.Path]; change != nil {
			basePath := change.Path
			if change.OldPath != "" {
				basePath = change.OldPath
			}
			old = keptFrom(text[sectionPlace{row.After.Path, after.StartLine}], change, unpaired[basePath])
		}
		if old != nil {
			prior[sectionKey{row.After.Path, row.ID, after.StartLine}] = &priorSection{old, fingerprintChange(old, after)}
		}
	}
	return prior
}

// keptFrom returns the merge-base section that most of the head section's
// unchanged lines come from, or nil when none of them come from candidates.
func keptFrom(section parser.Section, change *git.ReviewFile, candidates []*JSONSection) *JSONSection {
	if len(candidates) == 0 {
		return nil
	}
	kept := make([]int, len(candidates))
	for _, line := range section.Lines {
		// A diff can pair blank lines and punctuation of unrelated text.
		if !strings.ContainsFunc(line.Content, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			continue
		}
		base := baseLine(line.LineNumber, change)
		for i, candidate := range candidates {
			if base >= candidate.StartLine && base <= candidate.EndLine {
				kept[i]++
			}
		}
	}
	best := slices.Index(kept, slices.Max(kept))
	if kept[best] == 0 {
		return nil
	}
	return candidates[best]
}

// baseLine returns the merge-base line that an unchanged head line was, or 0
// for a changed line. The lines a diff leaves alone keep their order.
func baseLine(line int, change *git.ReviewFile) int {
	base := line
	for _, added := range change.ChangedLines {
		if added.Start > line {
			break
		}
		if added.End >= line {
			return 0
		}
		base -= added.End - added.Start + 1
	}
	for _, removed := range change.RemovedLines {
		if removed.Start > base {
			break
		}
		base += removed.End - removed.Start + 1
	}
	return base
}

// editedLine is a line of the section that the diff shows: its first changed
// line or, when the edit only removed text, the line before the removal. It
// reports false when the diff shows none, as when a new heading below takes
// over part of the section.
func editedLine(s AgentSection, change *git.ReviewFile) (int, bool) {
	if s.Touch == nil {
		return s.StartLine, false
	}
	if len(s.Touch.ChangedLines) > 0 {
		return s.Touch.ChangedLines[0].Start, true
	}
	if change != nil {
		for _, anchor := range change.RemovalAnchors {
			if anchor >= s.StartLine && anchor <= s.EndLine {
				return anchor, true
			}
		}
	}
	return s.StartLine, slices.Contains(s.Touch.By, "removed_lines")
}

type sectionPlace struct {
	path string
	line int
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
