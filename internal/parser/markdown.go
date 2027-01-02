// Package parser provides markdown parsing utilities.
package parser

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/noemaforge/rustydocs/internal/git"
)

// Chunk represents a chunk of content (paragraph or section) within a markdown file.
type Chunk struct {
	LogicalKey  string
	HeadingPath []string
	Fingerprint string
	// Text is the source that Fingerprint covers: the chunk's lines without
	// the import declarations of an MDX page. Only the changed pages of a
	// review have it (ParseReviewSections). A scan does not need it, and would
	// hold the text of every page in memory until its reports are written.
	Text         string
	Dependencies []Dependency
	IsStale      bool

	Title     string // Header title or "Paragraph N"
	Level     int    // Header level (1 for #, 2 for ##, etc.) or 0 for paragraph
	StartLine int
	EndLine   int
	Lines     []git.LineInfo
	Reusables []string
	IsHeader  bool // True if this chunk starts with a header
	// EffectiveLastUpdated is the date the staleness classification used for
	// this section: its own lines' most recent commit folded with the commit
	// dates of its resolved includes (CalculateSectionStaleness) — the max of
	// the two, so it is never older than the section's own latest line. The
	// analyzer sets it on the stale sections it reports, and DisplayDate
	// returns it, so a stale row's date and day count are always the ones the
	// count itself was decided on: a blameless section stale through an old
	// include shows the include's date instead of "Unknown", and a section
	// whose include is newer than its own text does not read staler than it
	// was counted. Nil when nothing resolvable dates the section.
	EffectiveLastUpdated *time.Time
}

// DisplayDate returns the date a stale-section row should show: the date the
// classification used (EffectiveLastUpdated — own latest line folded with
// resolved includes) when the analyzer recorded one, else the section's own
// most recent line date. Nil when there is no resolvable date at all, which
// renders as "Unknown" (#56).
func (c *Chunk) DisplayDate() *time.Time {
	if c.EffectiveLastUpdated != nil {
		return c.EffectiveLastUpdated
	}
	return c.LastUpdated()
}

// Section is an alias for Chunk for backward compatibility.
type Section = Chunk

// LastUpdated returns the most recent update timestamp for this chunk.
func (c *Chunk) LastUpdated() *time.Time {
	if len(c.Lines) == 0 {
		return nil
	}
	var latest time.Time
	for _, line := range c.Lines {
		if line.Timestamp.After(latest) {
			latest = line.Timestamp
		}
	}
	if latest.IsZero() {
		return nil
	}
	return &latest
}

// OldestLine returns the oldest line timestamp in this chunk.
func (c *Chunk) OldestLine() *time.Time {
	if len(c.Lines) == 0 {
		return nil
	}
	oldest := c.Lines[0].Timestamp
	for _, line := range c.Lines[1:] {
		if line.Timestamp.Before(oldest) {
			oldest = line.Timestamp
		}
	}
	return &oldest
}

// LastAuthor returns the author of the most recent update.
func (c *Chunk) LastAuthor() string {
	if len(c.Lines) == 0 {
		return ""
	}
	var latest git.LineInfo
	for _, line := range c.Lines {
		if line.Timestamp.After(latest.Timestamp) {
			latest = line
		}
	}
	return latest.Author
}

// DisplayTitle returns the chunk's display title. For header chunks this is the
// heading text; for paragraph chunks Title already carries the "(L<n>)" line
// marker set in createParagraphChunk, so the value is returned as-is either way.
func (c *Chunk) DisplayTitle() string {
	return c.Title
}

var (
	// Pattern to match markdown headers
	headerPattern = regexp.MustCompile(`^(#{1,6})\s+(.+)$`)
)

// ParseSections parses markdown content into chunks based on headers and paragraphs.
// Each header starts a new chunk, and within sections, paragraphs (separated by blank lines)
// are tracked separately for more granular staleness detection.
func ParseSections(content string, linesInfo []git.LineInfo, rp *ReusablePatterns) []Chunk {
	return ParseChunks(content, linesInfo, false, rp)
}

// ParseChunks parses markdown content into chunks.
// If paragraphLevel is true, it also splits by paragraphs within sections.
func ParseChunks(content string, linesInfo []git.LineInfo, paragraphLevel bool, rp *ReusablePatterns) []Chunk {
	return parseChunks(content, linesInfo, paragraphLevel, false, rp)
}

// ParseReviewSections preserves physical line ranges for comparisons with Git.
func ParseReviewSections(content string, linesInfo []git.LineInfo, rp *ReusablePatterns) []Chunk {
	return parseChunks(content, linesInfo, false, true, rp)
}

func parseChunks(content string, linesInfo []git.LineInfo, paragraphLevel, review bool, rp *ReusablePatterns) (chunks []Chunk) {
	original := strings.ReplaceAll(content, "\r\n", "\n")
	// Under an import map the page is read once as MDX reads it: its
	// declarations, masked here and in the sections' own text in
	// enrichChunks, and the lines MDX reads as code, where no fence or
	// heading starts.
	var page mdxReading
	importMap := rp != nil && rp.importMap
	if importMap {
		page = readMDX(original)
	}
	// A search for the pages that use a snippet reads the whole tree, too.
	keepText := review && (rp == nil || rp.removedPaths == nil)
	defer func() { enrichChunks(chunks, original, page, rp, keepText) }()
	// Normalize CRLF so Windows line endings don't leave a trailing \r in
	// section titles or content. Line counts are unchanged (split is still on
	// "\n"), so git-blame line-number alignment is preserved.
	content = maskFencedLines(original, page.fenceRules(importMap))
	if importMap {
		var ignored map[int]bool
		content, ignored = maskImportDeclarations(content, page.decls)
		kept := make([]git.LineInfo, 0, len(linesInfo))
		for _, line := range linesInfo {
			if !ignored[line.LineNumber] {
				kept = append(kept, line)
			}
		}
		linesInfo = kept
		if strings.TrimSpace(strings.TrimPrefix(content, byteOrderMark(content))) == "" {
			return nil
		}
	}
	contentLines := pageLines(content)
	if review && (content == "" || strings.HasSuffix(content, "\n")) {
		// Split includes an empty element after the final line terminator.
		contentLines = contentLines[:len(contentLines)-1]
	}

	// Find all headers and their positions
	type header struct {
		lineNum int
		level   int
		title   string
	}
	var headers []header

	for i := frontmatterLines(contentLines); i < len(contentLines); i++ {
		if page.isCode(i + 1) {
			continue // JavaScript or JSX: "# x" there is no heading
		}
		if match := headerPattern.FindStringSubmatch(contentLines[i]); match != nil {
			level := len(match[1])
			title := strings.TrimSpace(match[2])
			headers = append(headers, header{
				lineNum: i + 1, // 1-indexed
				level:   level,
				title:   title,
			})
		}
	}

	if len(headers) == 0 {
		if paragraphLevel {
			// --paragraph-level is unchanged: one "(no header) (L<n>)" chunk
			// per blank-line paragraph, over the whole file, frontmatter included.
			return parseParagraphs(contentLines, linesInfo, noHeaderTitle, 0, rp)
		}
		return parseHeaderless(contentLines, linesInfo, rp)
	}

	// Create chunks from headers
	// Anything above the first header is the page preamble: prose, a note, or
	// a rendered include sitting under the frontmatter and before any heading.
	// It used to be discarded outright, which hid its blame dates and, worse,
	// every reusable referenced only there (#70).
	chunks = append(chunks, parsePreamble(contentLines, linesInfo, headers[0].lineNum, paragraphLevel, rp)...)

	for i, h := range headers {
		// Determine end line (start of next header or end of file)
		endLine := len(contentLines)
		if i+1 < len(headers) {
			endLine = headers[i+1].lineNum - 1
		}

		if paragraphLevel {
			// Parse paragraphs within this section
			sectionContent := contentLines[h.lineNum-1 : endLine]
			sectionChunks := parseParagraphs(sectionContent, linesInfo, h.title, h.lineNum-1, rp)
			// Mark the first chunk as the header
			if len(sectionChunks) > 0 {
				sectionChunks[0].IsHeader = true
				sectionChunks[0].Level = h.level
			}
			chunks = append(chunks, sectionChunks...)
		} else {
			// Get lines that belong to this section
			var sectionLines []git.LineInfo
			for _, li := range linesInfo {
				if li.LineNumber >= h.lineNum && li.LineNumber <= endLine {
					sectionLines = append(sectionLines, li)
				}
			}

			// Find reusables in this section
			sectionContent := strings.Join(contentLines[h.lineNum-1:endLine], "\n")
			reusables := findReusables(sectionContent, rp, false)

			chunks = append(chunks, Chunk{
				Title:     h.title,
				Level:     h.level,
				StartLine: h.lineNum,
				EndLine:   endLine,
				Lines:     sectionLines,
				Reusables: reusables,
				IsHeader:  true,
			})
		}
	}

	return chunks
}

// maskFencedLines hides headings and references inside fenced code while
// keeping nonblank fenced lines nonblank, so paragraph chunks retain their
// blame history. content must already use "\n" line endings. Fences are read
// by rules (mdxReading.fenceRules).
//
// Fences start after the frontmatter, so masking never changes a frontmatter
// line: frontmatterLines reads the same block on the masked text as on the
// original, which is what lets section parsing read it from either.
func maskFencedLines(content string, rules fenceRules) string {
	masked := []byte(content)
	for _, span := range fencedSpansFor(content, rules) {
		lineHasContent := false
		for i := span[0]; i < span[1]; i++ {
			if masked[i] == '\n' {
				lineHasContent = false
			} else if !lineHasContent && masked[i] != ' ' && masked[i] != '\t' {
				masked[i] = 'x'
				lineHasContent = true
			} else {
				masked[i] = ' '
			}
		}
	}
	return string(masked)
}

// LeadLines returns how many lines at the top of a page come before its first
// body line: the frontmatter block, read by the same rules section parsing
// uses, and the blank lines after it (the leading blank lines when there is no
// frontmatter). It moves no section boundary. A "(preamble)" or "(no header)"
// section starts right after the frontmatter, separator blank lines included;
// review uses LeadLines to tell an edit of those lines from a body edit.
//
// It returns 0 when the page has no body after its frontmatter, judged as
// section parsing judges it (with MDX import declarations masked when
// importMap is set): that page's one "(no header)" section covers the
// frontmatter itself, so editing it is a body edit. Otherwise the count stops
// at the first nonblank line, an import declaration included, so a body line
// is never counted as lead.
func LeadLines(content string, importMap bool) int {
	original := strings.ReplaceAll(content, "\r\n", "\n")
	var page mdxReading
	if importMap {
		page = readMDX(original)
	}
	return leadLines(original, page, importMap)
}

// leadLines is LeadLines for CRLF-normalized content that, under an import
// map, has been read already.
func leadLines(original string, page mdxReading, importMap bool) int {
	content := maskFencedLines(original, page.fenceRules(importMap))
	lines := pageLines(content)
	start := frontmatterLines(lines)
	body := lines[start:]
	if importMap {
		masked, _ := maskImportDeclarations(content, page.decls)
		body = pageLines(masked)[start:]
	}
	if !hasContent(body) {
		return 0
	}
	for i := start; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != "" {
			return i
		}
	}
	return 0
}

// ImportDeclaration is one MDX import declaration that section parsing masks
// under an import map: its one-based, inclusive line span and the local names
// it binds, which are what a page writes as component tags. A side-effect
// import binds nothing.
type ImportDeclaration struct {
	StartLine, EndLine int
	Bindings           []string
	// Specifier is the module specifier, as written between the quotes.
	Specifier string
}

// PageLeadInfo describes the top of a page for review. Lines is LeadLines.
// Imports and ImportBlock are set only under an import map: Imports lists
// every import declaration section parsing masks, and ImportBlock spans the
// lines between the lead and the first header when those lines hold import
// declarations and otherwise only blank lines. Such lines are in no section:
// a "(preamble)" starts only when something other than imports precedes the
// first header, and a page with no body has one section covering its
// frontmatter. ImportBlock is the zero range when there is no such block.
type PageLeadInfo struct {
	Lines       int
	Imports     []ImportDeclaration
	ImportBlock git.LineRange
}

// PageLead returns the review description of a page's top; see PageLeadInfo.
func PageLead(content string, importMap bool) PageLeadInfo {
	if !importMap {
		return PageLeadInfo{Lines: LeadLines(content, false)}
	}
	content = strings.ReplaceAll(content, "\r\n", "\n")
	page := readMDX(content)
	lead := PageLeadInfo{Lines: leadLines(content, page, true)}
	for _, d := range page.decls {
		lead.Imports = append(lead.Imports, ImportDeclaration{StartLine: d.startLine, EndLine: d.endLine, Bindings: d.bindings, Specifier: d.specifier})
	}
	masked, ignored := maskImportDeclarations(maskFencedLines(content, page.fenceRules(true)), page.decls)
	lines := pageLines(masked)
	physical := len(lines)
	if strings.HasSuffix(masked, "\n") {
		physical--
	}
	start := max(lead.Lines, frontmatterLines(lines))
	stop := start
	for stop < physical && strings.TrimSpace(lines[stop]) == "" {
		stop++
	}
	if stop < physical && (!headerPattern.MatchString(lines[stop]) || page.isCode(stop+1)) {
		return lead
	}
	for line := start + 1; line <= stop; line++ {
		if ignored[line] {
			lead.ImportBlock = git.LineRange{Start: start + 1, End: stop}
			break
		}
	}
	return lead
}

const (
	// noHeaderTitle labels the chunks of a file that has no header at all.
	noHeaderTitle = "(no header)"
	// preambleTitle labels the chunk holding the content above the first
	// header of a file that *does* have headers (#70).
	//
	// It is deliberately not "(no header)": in a file with headings that would
	// read as a claim about the whole page, and it must also not borrow the
	// first heading's text, which would put two rows with the same title and
	// different line ranges next to each other in the report. The parenthesised
	// lowercase form matches the existing convention, so neither title can
	// collide with a real heading — a heading rendering as literal "(preamble)"
	// is indistinguishable by design, and harmless.
	preambleTitle = "(preamble)"
)

// parsePreamble chunks the span above a file's first header, which sits at
// 1-indexed line firstHeaderLine. It returns nil when that span holds nothing
// worth reporting: no lines at all, only blank lines, or only frontmatter.
//
// Frontmatter is skipped rather than chunked. A YAML (`---`) or TOML (`+++`)
// block at the very top of the file is metadata — title, description, sidebar
// weight — not prose, and folding it in would give a preamble chunk to
// essentially every page in a docs tree while attributing a bulk metadata edit
// to the page's prose. Skipping it costs nothing here, because a page with
// headers is already represented in the report by those sections.
//
// A file with no headings does not come through here. parseHeaderless emits
// one section-mode "(no header)" chunk for the body after frontmatter, and
// includes the frontmatter only when that stub is the whole file — otherwise
// the file would vanish from the report. Paragraph mode still splits a
// headerless file with parseParagraphs, frontmatter included.
func parsePreamble(contentLines []string, linesInfo []git.LineInfo, firstHeaderLine int, paragraphLevel bool, rp *ReusablePatterns) []Chunk {
	start := frontmatterLines(contentLines) // 0-indexed start of the preamble
	end := firstHeaderLine - 1              // exclusive, 0-indexed: the header line itself
	if end > len(contentLines) {
		end = len(contentLines)
	}
	if start >= end {
		return nil
	}

	preambleLines := contentLines[start:end]
	if !hasContent(preambleLines) {
		return nil
	}

	if paragraphLevel {
		// Same treatment sections get under --paragraph-level: the preamble is
		// split on blank lines, each paragraph titled "(preamble) (L<n>)" by
		// createParagraphChunk. No chunk is marked IsHeader, because none of
		// them starts with one.
		return parseParagraphs(preambleLines, linesInfo, preambleTitle, start, rp)
	}

	startLine := start + 1 // 1-indexed, to match git.LineInfo.LineNumber
	var chunkLines []git.LineInfo
	for _, li := range linesInfo {
		if li.LineNumber >= startLine && li.LineNumber <= end {
			chunkLines = append(chunkLines, li)
		}
	}
	return []Chunk{{
		Title:     preambleTitle,
		Level:     0,
		StartLine: startLine,
		EndLine:   end,
		Lines:     chunkLines,
		Reusables: findReusables(strings.Join(preambleLines, "\n"), rp, false),
		IsHeader:  false,
	}}
}

// parseHeaderless returns the section-mode chunk for a file with no ATX
// headings: one "(no header)" chunk, level 0, not a header.
//
// The chunk covers the body after frontmatter, including leading and trailing
// blank lines in that span — the same frontmatterLines rules and line filter
// as parsePreamble. Frontmatter is part of the chunk only when the file has
// nothing else, so a frontmatter-only stub stays in the report and a
// frontmatter edit does not date a page that also has body content. A file of
// only blank lines keeps the whole-file chunk parseParagraphs used to emit
// for that span. An empty line slice returns nil.
func parseHeaderless(contentLines []string, linesInfo []git.LineInfo, rp *ReusablePatterns) []Chunk {
	if len(contentLines) == 0 {
		return nil
	}
	start := frontmatterLines(contentLines) // 0-indexed start of the body
	sliceStart := start
	endLine := len(contentLines) // 1-indexed inclusive; the body runs to EOF
	if !hasContent(contentLines[start:]) && start > 0 {
		// Frontmatter-only stub. Cover the frontmatter block itself, not the
		// trailing blanks after the closer.
		sliceStart = 0
		endLine = start
	}

	startLine := sliceStart + 1
	var chunkLines []git.LineInfo
	for _, li := range linesInfo {
		if li.LineNumber >= startLine && li.LineNumber <= endLine {
			chunkLines = append(chunkLines, li)
		}
	}
	return []Chunk{{
		Title:     noHeaderTitle,
		Level:     0,
		StartLine: startLine,
		EndLine:   endLine,
		Lines:     chunkLines,
		Reusables: findReusables(strings.Join(contentLines[sliceStart:endLine], "\n"), rp, false),
		IsHeader:  false,
	}}
}

// pageLines splits a page's "\n"-separated text into lines, without the
// UTF-8 byte order mark an editor may have saved at its start: the mark is not
// part of line 1, so a page saved with one keeps its first-line heading,
// frontmatter or import. Only line text changes; line numbers do not.
func pageLines(content string) []string {
	lines := strings.Split(content, "\n")
	lines[0] = strings.TrimPrefix(lines[0], byteOrderMark(lines[0]))
	return lines
}

// frontmatterLines returns the number of leading lines taken up by a YAML
// (`---`) or TOML (`+++`) frontmatter block, including both delimiters, or 0
// when the file does not open with one.
//
// The opening delimiter must be the very first line and the block must be
// closed; an unterminated one is ordinary content — a lone `---` on line 1 is a
// legal thematic break, and reading the rest of the file as metadata because of
// it would be far worse than treating a genuinely broken block as prose. A byte
// order mark before the opening delimiter is not part of it (see pageLines):
// Hugo and the gray-matter readers MDX sites use both strip it.
func frontmatterLines(contentLines []string) int {
	if len(contentLines) == 0 {
		return 0
	}
	delim := frontmatterDelimiter(contentLines[0])
	if delim == "" {
		return 0
	}
	for i := 1; i < len(contentLines); i++ {
		if closesFrontmatter(contentLines[i], delim) {
			return i + 1
		}
	}
	return 0
}

// frontmatterDelimiter returns the delimiter a page's first line opens
// frontmatter with, "---" or "+++", or "" when it opens none. A byte order
// mark and trailing blanks are not part of it.
func frontmatterDelimiter(first string) string {
	delim := strings.TrimRight(strings.TrimPrefix(first, "\ufeff"), " \t")
	if delim != "---" && delim != "+++" {
		return ""
	}
	return delim
}

// closesFrontmatter reports whether line closes frontmatter opened with delim.
func closesFrontmatter(line, delim string) bool {
	return strings.TrimRight(line, " \t") == delim
}

// hasContent reports whether any line is more than whitespace.
func hasContent(lines []string) bool {
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			return true
		}
	}
	return false
}

// parseParagraphs splits content into paragraph-level chunks.
//
// A paragraph chunk exists to carry the blame of its lines, and a chunk with
// none would have nothing to date, so chunks whose Lines came back empty used
// to be dropped. But blame covers every line of a file: empty Lines can only
// mean the file has no resolvable history — an untracked file that was never
// committed, a tree outside any repository, a blame failure — and dropping
// every chunk then collapsed a headerless file into one whole-file row,
// erasing exactly the structure the chunking exists to show. A shallow clone
// does not do this: blame there still dates every line, to the tip commit.
// With no history every chunk is unknown regardless, so the structure is kept
// instead: the empty-Lines guard only applies when there is blame to compare
// against.
func parseParagraphs(contentLines []string, linesInfo []git.LineInfo, parentTitle string, lineOffset int, rp *ReusablePatterns) []Chunk {
	var chunks []Chunk
	var currentStart int
	var inParagraph bool
	paragraphNum := 0
	keepChunk := len(linesInfo) > 0

	for i, line := range contentLines {
		trimmed := strings.TrimSpace(line)
		isEmpty := trimmed == ""

		if !isEmpty && !inParagraph {
			// Start of a new paragraph
			currentStart = i
			inParagraph = true
		} else if isEmpty && inParagraph {
			// End of paragraph
			paragraphNum++
			chunk := createParagraphChunk(contentLines, linesInfo, currentStart, i-1, lineOffset, parentTitle, paragraphNum, rp)
			if len(chunk.Lines) > 0 || !keepChunk {
				chunks = append(chunks, chunk)
			}
			inParagraph = false
		}
	}

	// Handle last paragraph if file doesn't end with blank line
	if inParagraph {
		paragraphNum++
		chunk := createParagraphChunk(contentLines, linesInfo, currentStart, len(contentLines)-1, lineOffset, parentTitle, paragraphNum, rp)
		if len(chunk.Lines) > 0 || !keepChunk {
			chunks = append(chunks, chunk)
		}
	}

	// If no paragraphs found, return the whole content as one chunk. With no
	// history this can only be an all-blank span: a headerless file with
	// paragraphs now keeps them (see keepChunk above).
	if len(chunks) == 0 && len(contentLines) > 0 {
		startLine := lineOffset + 1
		endLine := lineOffset + len(contentLines)
		var chunkLines []git.LineInfo
		for _, li := range linesInfo {
			if li.LineNumber >= startLine && li.LineNumber <= endLine {
				chunkLines = append(chunkLines, li)
			}
		}
		chunks = append(chunks, Chunk{
			Title:     parentTitle,
			StartLine: startLine,
			EndLine:   endLine,
			Lines:     chunkLines,
			Reusables: findReusables(strings.Join(contentLines, "\n"), rp, false),
		})
	}

	return chunks
}

// createParagraphChunk builds one paragraph chunk from
// contentLines[start:end+1], carrying the blame of the lines it covers and
// the references found in its content.
func createParagraphChunk(contentLines []string, linesInfo []git.LineInfo, start, end, lineOffset int, parentTitle string, paragraphNum int, rp *ReusablePatterns) Chunk {
	startLine := lineOffset + start + 1
	endLine := lineOffset + end + 1

	var chunkLines []git.LineInfo
	for _, li := range linesInfo {
		if li.LineNumber >= startLine && li.LineNumber <= endLine {
			chunkLines = append(chunkLines, li)
		}
	}

	chunkContent := strings.Join(contentLines[start:end+1], "\n")
	reusables := findReusables(chunkContent, rp, false)

	// Check if this paragraph starts with a header
	title := fmt.Sprintf("%s (L%d)", parentTitle, startLine)
	isHeader := false
	if match := headerPattern.FindStringSubmatch(contentLines[start]); match != nil {
		title = strings.TrimSpace(match[2])
		isHeader = true
	}

	return Chunk{
		Title:     title,
		StartLine: startLine,
		EndLine:   endLine,
		Lines:     chunkLines,
		Reusables: reusables,
		IsHeader:  isHeader,
	}
}

// CalculateSectionStaleness calculates the effective staleness date for a chunk
// of sourceFile (the absolute path of the file the chunk came from, "" when it
// is not known — a path-resolved reusable then loses its relative-to-the-page
// fallback). Takes into account both the chunk's own lines and any reusable
// components.
func CalculateSectionStaleness(section *Chunk, sourceFile string, rp *ReusablePatterns) *time.Time {
	var dates []time.Time

	// Get the most recent line date in the section
	if lastUpdated := section.LastUpdated(); lastUpdated != nil {
		dates = append(dates, *lastUpdated)
	}

	// Check reusable freshness
	for _, reusable := range section.Reusables {
		if info := GetReusableInfo(reusable, sourceFile, rp); info != nil {
			dates = append(dates, info.LastModified)
		}
	}

	if len(dates) == 0 {
		return nil
	}

	// Return the most recent date
	latest := dates[0]
	for _, d := range dates[1:] {
		if d.After(latest) {
			latest = d
		}
	}
	return &latest
}
