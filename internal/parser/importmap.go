package parser

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// importContentExtensions are the imports the map follows: documentation, whose
// commit date legitimately belongs to the section that includes it.
//
// Everything else — .jsx, .js, .css, and any extension not listed — is detected
// and deliberately skipped. This is the load-bearing rule of #68, and it is an
// allowlist rather than a list of skips so a new asset kind is out of scope by
// default rather than by omission. The reason is asymmetry: freshness folding
// only ever makes a section look *fresher*. On the measured corpus one
// component, yaml-table.jsx, was imported by 650 pages; resolving it would mark
// every one of them recently updated the next time someone changed its
// styling, destroying the signal exactly where the tool is supposed to provide
// it. Under-reporting freshness is the safe failure direction.
var importContentExtensions = map[string]struct{}{
	".md":  {},
	".mdx": {},
}

// importTarget is what one import resolved to.
//
// The three states are distinct and all three matter. A resolved path folds its
// history into the section. skipped means the import names something that is
// not documentation: out of scope by design, and explicitly *not* an unresolved
// include, because reporting 1,115 React-component imports as broken would be
// as bad as resolving them. An empty path with skipped false is a content
// import that resolved to no file — a genuine defect, reported unknown.
type importTarget struct {
	path    string
	skipped bool
	// named is the file the import *pointed at*, as an absolute path derived
	// from the module specifier, whether or not anything is there. It is set
	// only for a content import that resolved to nothing, and exists for
	// labelling: without it an unresolved import is reported under its bare
	// symbol ("Card"), which is exactly the collapsing DisplayName exists to
	// prevent — two pages importing different files as "Card" would share one
	// row (#68 review).
	named string
}

// isImportableContent reports whether an import path names documentation the
// map should follow. An extensionless path is treated as content: it is what a
// bare "./intro" import means in an MDX tree, and resolveDirectPath will try
// the reusable extensions against it.
func isImportableContent(ref string) bool {
	base := ref
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		base = ref[i+1:]
	}
	ext := strings.ToLower(filepath.Ext(base))
	if ext == "" {
		return true
	}
	_, ok := importContentExtensions[ext]
	return ok
}

// isBareModuleSpecifier reports whether an import path names a package rather
// than a file in the project: in ES module resolution, anything that is not
// root-absolute ("/…") or explicitly relative ("./…", "../…") is a package
// specifier — "react", "@mintlify/components", "@astrojs/starlight/components".
//
// Such an import is skipped, never reported unresolved. It is not a file in the
// docs tree, so failing to find one is not a defect; and it is the form that
// the profiles waiting on this layer lean on hardest, since a Starlight or
// Docusaurus page imports its components from a package on nearly every page.
// Without this rule those imports would be extensionless, hence look like
// content, and every one of them would be counted as a broken include.
func isBareModuleSpecifier(ref string) bool {
	ref = strings.TrimSpace(ref)
	return ref != "" &&
		!strings.HasPrefix(ref, "/") &&
		!strings.HasPrefix(ref, "./") &&
		!strings.HasPrefix(ref, "../")
}

// importsFor returns the symbol -> target map for one page, building it on
// first use and memoizing it.
//
// It is keyed by source file rather than built once because a ReusablePatterns
// is created per analyzed file (see analyzer.analyzeFile) but is also asked
// about the pages that page's own includes live in. The map is deliberately
// built from the *whole* file: imports sit at the top of a page while sections
// are chunked separately, so a section-scoped scan would see the usage and
// never the import.
//
// No locking: a ReusablePatterns belongs to one worker for the duration of one
// file, exactly as filePaths and shortcodeCache already assume.
func (rp *ReusablePatterns) importsFor(sourceFile string) map[string]importTarget {
	if rp.importCache == nil {
		rp.importCache = make(map[string]map[string]importTarget, 1)
	}
	if m, ok := rp.importCache[sourceFile]; ok {
		return m
	}
	m := rp.buildImportMap(sourceFile)
	rp.importCache[sourceFile] = m
	return m
}

// buildImportMap reads sourceFile and resolves every import in it. A file that
// cannot be read yields an empty map: nothing is imported, so every component
// on the page is out of scope, which is the same answer as a page with no
// imports.
//
// The first import of a symbol wins, mirroring how the analyzer keys reusables
// by their first occurrence; a page that binds the same name twice is invalid
// JavaScript anyway.
func (rp *ReusablePatterns) buildImportMap(sourceFile string) map[string]importTarget {
	out := make(map[string]importTarget)
	if sourceFile == "" {
		return out
	}
	data, err := os.ReadFile(filepath.Clean(sourceFile))
	if err != nil {
		return out
	}
	// The same text section parsing and review read: CRLF normalized.
	src := strings.ReplaceAll(string(data), "\r\n", "\n")
	for _, d := range importDeclarations(src) {
		if len(d.bindings) == 0 {
			continue
		}
		target := rp.resolveImportPath(d.specifier, sourceFile)
		for _, sym := range d.bindings {
			if _, exists := out[sym]; !exists {
				out[sym] = target
			}
		}
	}
	return out
}

// proseScanner tells importDeclarations whether an import-looking line starts
// inside Markdown inline code or an MDX {/* comment */}: then it is page text,
// not a declaration. It is asked about increasing offsets and reads the page
// once, in step with those questions, so recognizing a page's imports stays
// linear in its length however many fences, code spans and comments it holds.
//
// Inline code follows CommonMark's pairing, as before: within each paragraph
// of each stretch between fences (after the frontmatter), a backtick run opens
// a span when a later run of the same length closes it, and a backslash
// escapes a run's first backtick outside a span. An MDX comment opens at a
// "{/*" outside fences and inline code and runs to the next "*/}", or to the
// end of the page when there is none. The two are read independently of each
// other, as they always were.
//
// What the scanner adds is the declarations: text inside a recognized one —
// its specifier, its comments, the rest of its line — is JavaScript, not
// Markdown, so a backtick or "{/*" there opens nothing. Without that, a
// backtick in one import's // comment paired with one on the next import line
// and hid that import, and a "{/*" in a // comment hid every import after it.
// importDeclarations reports each recognized declaration (skip) before it
// asks about any later offset, and only a span that opened before a candidate
// can hide it; a span that would open inside the candidate is the
// candidate's own text. Inline code or a comment in real prose still hides an
// import-looking line, and fences still mask imports.
//
// The answers cannot depend on a later decision: a span opened before an
// offset and closing after it hides every candidate in between, so no
// recognized declaration ever lies between a span's delimiters, and the
// pairing read from the unmodified text is the pairing of the text with every
// declaration removed.
type proseScanner struct {
	src    string
	fences [][2]int
	// runs are the backtick runs outside fences after the frontmatter, in page
	// order; closer[i] is the run that closes runs[i] as an opener, or -1.
	runs   []backtickRun
	closer []int
	run    int      // the next run to read
	code   [][2]int // inline code spans read so far, ascending
	// open is the next "{/*" not yet read, or -1 when there is none.
	open     int
	comments [][2]int // MDX comment spans read so far, ascending
	skips    [][2]int // recognized declarations, ascending
}

type backtickRun struct {
	start        int
	end          int
	escapedFirst bool
}

func newProseScanner(src string, fences [][2]int, start int) *proseScanner {
	s := &proseScanner{src: src, fences: fences}
	cursor := start
	for _, fence := range fences {
		if fence[1] <= cursor {
			continue
		}
		if fence[0] > cursor {
			s.readParagraphs(cursor, fence[0])
		}
		cursor = fence[1]
	}
	if cursor < len(src) {
		s.readParagraphs(cursor, len(src))
	}
	s.open = s.nextCommentOpener(start)
	return s
}

// readParagraphs collects the backtick runs of each blank-line separated
// paragraph in [start, end).
func (s *proseScanner) readParagraphs(start, end int) {
	paragraphStart := start
	for pos := start; pos < end; {
		lineEnd, nextLine := end, end
		if newline := strings.IndexByte(s.src[pos:end], '\n'); newline >= 0 {
			lineEnd = pos + newline
			nextLine = lineEnd + 1
		}
		if strings.Trim(s.src[pos:lineEnd], " \t\r") == "" {
			s.readParagraph(paragraphStart, pos)
			paragraphStart = nextLine
		}
		pos = nextLine
	}
	s.readParagraph(paragraphStart, end)
}

// readParagraph appends the backtick runs of one paragraph and pairs each with
// the next run of its opening length. Closing runs are indexed by their raw
// length: inside an already-open code span, backslashes are literal and do
// not escape a closing delimiter.
func (s *proseScanner) readParagraph(start, end int) {
	first := len(s.runs)
	for pos := start; pos < end; {
		next := strings.IndexByte(s.src[pos:end], '`')
		if next < 0 {
			break
		}
		pos += next
		runEnd := pos + 1
		for runEnd < end && s.src[runEnd] == '`' {
			runEnd++
		}
		backslashes := 0
		for i := pos - 1; i >= start && s.src[i] == '\\'; i-- {
			backslashes++
		}
		s.runs = append(s.runs, backtickRun{start: pos, end: runEnd, escapedFirst: backslashes%2 == 1})
		pos = runEnd
	}
	s.closer = append(s.closer, make([]int, len(s.runs)-first)...)
	lastByLength := map[int]int{}
	for i := len(s.runs) - 1; i >= first; i-- {
		r := s.runs[i]
		openingLength := r.end - r.start
		if r.escapedFirst {
			openingLength--
		}
		s.closer[i] = -1
		if openingLength > 0 {
			if next, ok := lastByLength[openingLength]; ok {
				s.closer[i] = next
			}
		}
		lastByLength[r.end-r.start] = i
	}
}

func (s *proseScanner) nextCommentOpener(from int) int {
	if i := strings.Index(s.src[from:], "{/*"); i >= 0 {
		return from + i
	}
	return -1
}

// skip records a recognized declaration spanning [start, end). Nothing in it
// opens inline code or a comment.
func (s *proseScanner) skip(start, end int) {
	s.skips = append(s.skips, [2]int{start, end})
}

// hidden reports whether offset p lies inside inline code or an MDX comment
// that opened before it. Successive calls must not decrease p.
func (s *proseScanner) hidden(p int) bool {
	return s.inCode(p) || s.inComment(p)
}

func (s *proseScanner) inCode(p int) bool {
	if n := len(s.code); n > 0 && s.code[n-1][1] > p {
		return true
	}
	for s.run < len(s.runs) && s.runs[s.run].start < p {
		r, close := s.runs[s.run], s.closer[s.run]
		if close < 0 || inSpans(s.skips, r.start) {
			s.run++
			continue
		}
		spanStart := r.start
		if r.escapedFirst {
			// Outside a code span, the preceding backslash escapes the first
			// tick; any remaining ticks can still open a shorter delimiter.
			spanStart++
		}
		s.code = append(s.code, [2]int{spanStart, s.runs[close].end})
		s.run = close + 1
		if s.runs[close].end > p {
			return true
		}
	}
	return false
}

// inComment must be asked only after inCode(p) reported false, so that every
// code span opening before p has been read.
func (s *proseScanner) inComment(p int) bool {
	if n := len(s.comments); n > 0 && s.comments[n-1][1] > p {
		return true
	}
	for s.open >= 0 && s.open < p {
		q := s.open
		if inSpans(s.fences, q) || inSpans(s.code, q) || inSpans(s.skips, q) {
			s.open = s.nextCommentOpener(q + 1)
			continue
		}
		end := len(s.src)
		if close := strings.Index(s.src[q+3:], "*/}"); close >= 0 {
			end = q + 3 + close + len("*/}")
		}
		s.comments = append(s.comments, [2]int{q, end})
		s.open = s.nextCommentOpener(end)
		if end > p {
			return true
		}
	}
	return false
}

// frontmatterByteEnd returns the original-source byte offset after a closed
// YAML or TOML frontmatter block, using the same boundary rules as section
// parsing. Normalize only for delimiter detection; offsets remain in content.
func frontmatterByteEnd(content string) int {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lineCount := frontmatterLines(strings.Split(normalized, "\n"))
	if lineCount == 0 {
		return 0
	}

	offset := 0
	for i := 0; i < lineCount; i++ {
		newline := strings.IndexByte(content[offset:], '\n')
		if newline < 0 {
			return len(content)
		}
		offset += newline + 1
	}
	return offset
}

// fenceLinePattern matches a fenced code-block delimiter: CommonMark allows up
// to three spaces of indent, then three or more backticks or tildes, then an
// optional info string ("```mdx").
var fenceLinePattern = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")

// A container prefix is consumed on the opening line and then required on
// each continuation line. List markers become indentation on continuation;
// blockquote markers remain literal. Keep offsets in the original source.
type fenceContainer struct {
	quote  bool
	indent int
}

var fenceContainerPattern = regexp.MustCompile(`^ {0,3}(?:> ?|(?:[-+*]|[0-9]{1,9}[.)])( +))`)

// CommonMark indentation treats tabs as four-column tab stops, including the
// space after a blockquote marker. Expand only the line used for matching;
// fencedSpans still returns byte offsets into the unchanged original content.
func expandFenceTabs(line string) string {
	if !strings.ContainsRune(line, '\t') {
		return line
	}
	var out strings.Builder
	column := 0
	for _, ch := range line {
		if ch == '\t' {
			spaces := 4 - column%4
			out.WriteString(strings.Repeat(" ", spaces))
			column += spaces
		} else {
			out.WriteRune(ch)
			column++
		}
	}
	return out.String()
}

func openingFenceLine(line string) (string, []fenceContainer) {
	var containers []fenceContainer
	for {
		m := fenceContainerPattern.FindStringSubmatchIndex(line)
		if m == nil {
			return line, containers
		}
		prefix := line[:m[1]]
		if strings.Contains(prefix, ">") {
			containers = append(containers, fenceContainer{quote: true})
		} else {
			// More than four spaces after a marker mean indented code;
			// only the first space belongs to the list prefix then.
			if m[2] >= 0 && m[3]-m[2] > 4 {
				prefix = prefix[:m[2]+1]
			}
			containers = append(containers, fenceContainer{indent: len(prefix)})
		}
		line = line[len(prefix):]
	}
}

// Return the matched outer prefix as well as the remaining line: exiting an
// inner quote or list does not end the enclosing list or blockquote.
func continuedFenceLine(line string, containers []fenceContainer) (string, int) {
	for matched, c := range containers {
		if c.quote {
			i := 0
			for i < len(line) && i < 3 && line[i] == ' ' {
				i++
			}
			if i == len(line) || line[i] != '>' {
				return line, matched
			}
			line = line[i+1:]
			if len(line) > 0 && line[0] == ' ' {
				line = line[1:]
			}
		} else {
			if strings.TrimSpace(line) == "" {
				return "", len(containers)
			}
			i := 0
			for i < len(line) && i < c.indent && line[i] == ' ' {
				i++
			}
			if i < c.indent {
				return line, matched
			}
			line = line[i:]
		}
	}
	return line, len(containers)
}

// fencedSpans returns the byte ranges of content that sit inside a fenced code
// block, fence lines included, in ascending order.
//
// Why the import scanner cares: an import shown *as an example* inside a fence
// is documentation about an import, not one. Following it folds the imported
// file's commit date into the section, which makes the page look FRESHER than
// it is — the one direction #68 is built never to fail in — and, because the
// first import of a symbol wins, a decoy in a fence also shadows the real
// import below it.
//
// GitBook also uses these spans to hide example directives and headings while
// preserving their original blame lines. General Markdown section parsing is
// still handled by the header regex; replacing it with a parser is #27.
//
// The rules implemented are CommonMark's, minus what cannot matter to an import
// on its own line: an opening fence is three or more backticks or tildes with
// at most three spaces of indent; a backtick fence's info string may not itself
// contain a backtick; a closing fence is the same character, at least as long,
// and carries no info string. Blockquote and list prefixes are tracked, so a
// fence ends at its container boundary or, at top level, the document's end.
func fencedSpans(content string) [][2]int {
	var (
		spans      [][2]int
		open       bool
		fenceChar  byte
		fenceLen   int
		spanStart  int
		containers []fenceContainer
	)
	for pos := 0; pos < len(content); {
		lineEnd, next := len(content), len(content)
		if nl := strings.IndexByte(content[pos:], '\n'); nl >= 0 {
			lineEnd = pos + nl
			next = lineEnd + 1
		}
		text := content[pos:lineEnd]
		if pos == 0 {
			// A byte order mark is not part of the first line (pageLines).
			text = strings.TrimPrefix(text, byteOrderMark(text))
		}
		line := expandFenceTabs(text)
		if open || len(containers) > 0 {
			var matched int
			line, matched = continuedFenceLine(line, containers)
			if matched < len(containers) {
				if open {
					spans = append(spans, [2]int{spanStart, pos})
				}
				open = false
				containers = containers[:matched]
			}
		}
		if !open {
			var added []fenceContainer
			line, added = openingFenceLine(line)
			containers = append(containers, added...)
		}
		if m := fenceLinePattern.FindStringSubmatch(line); m != nil {
			char, length := m[1][0], len(m[1])
			info := strings.TrimSpace(m[2])
			switch {
			case open:
				if char == fenceChar && length >= fenceLen && info == "" {
					spans = append(spans, [2]int{spanStart, next})
					open = false
				}
			case char == '`' && strings.Contains(info, "`"):
				// Not an opening fence: "`` `x` ``" and friends.
			default:
				open, fenceChar, fenceLen, spanStart = true, char, length, pos
			}
		}
		pos = next
	}
	if open {
		spans = append(spans, [2]int{spanStart, len(content)})
	}
	return spans
}

// inSpans reports whether offset falls inside any of the (ascending, disjoint)
// ranges. It is a binary search: callers ask once per match or per line.
func inSpans(spans [][2]int, offset int) bool {
	i := sort.Search(len(spans), func(i int) bool { return spans[i][1] > offset })
	return i < len(spans) && spans[i][0] <= offset
}

// resolveImportPath turns one module path into a target. A leading "/" is
// project-root relative and a "./" or "../" path is relative to the importing
// page, which is exactly what resolveDirectPath already implements — including
// the containment check that keeps an import from reaching outside the project
// root. That reuse is the point: the import map is a symbol-to-path layer over
// the existing resolver, not a second resolver.
func (rp *ReusablePatterns) resolveImportPath(ref, sourceFile string) importTarget {
	if isBareModuleSpecifier(ref) || !isImportableContent(ref) {
		return importTarget{skipped: true}
	}
	resolved, ok := rp.resolveDirectPath(ref, sourceFile)
	if !ok {
		return importTarget{named: rp.namedImportPath(ref, sourceFile)}
	}
	return importTarget{path: resolved}
}

// namedImportPath returns the absolute path an unresolved content import names,
// for labelling only — nothing is stat'ed, because the whole point is that the
// file is not there. The two spellings resolveDirectPath honours for an import
// are honoured here too: a leading "/" is project-root relative, and "./" or
// "../" is relative to the importing page. Anything the caller could not place
// (no root, or a relative import with no known page) yields "", and the report
// falls back to the raw capture.
//
// Escapes are not filtered here: DisplayName already rejects a path that lands
// outside the project root, and it is the only caller.
func (rp *ReusablePatterns) namedImportPath(ref, sourceFile string) string {
	ref = strings.TrimSpace(ref)
	if rootRel, ok := strings.CutPrefix(ref, "/"); ok {
		if root := rp.resolvedRootPath(); root != "" && rootRel != "" {
			return filepath.Join(root, filepath.FromSlash(rootRel))
		}
		return ""
	}
	if ref == "" || sourceFile == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(sourceFile), filepath.FromSlash(ref))
}
