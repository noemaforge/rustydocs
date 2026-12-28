package parser

import (
	"iter"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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

// moduleExtensions are the extensions a bundler adds to an extensionless
// specifier, in Vite's order. They only tell a component import apart from a
// missing content import; the map follows no code file.
var moduleExtensions = []string{".mjs", ".js", ".mts", ".ts", ".jsx", ".tsx", ".json"}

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
	named      string
	missingRef string // original specifier for candidate lookup in a pinned review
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
// A page that binds one name twice does not compile, and binds nothing
// (importDeclarations); the first import of a symbol is kept regardless.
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

// frontmatterByteEnd returns the byte offset after a closed YAML or TOML
// frontmatter block: after the line frontmatterLines would count last, by the
// same delimiter rules (frontmatterDelimiter), so the two agree on every page.
// A "\r" before a line's "\n" is not part of the line, as CRLF-normalized
// section parsing reads it.
func frontmatterByteEnd(content string) int {
	first := lineEndAfter(content, 0)
	delim := frontmatterDelimiter(strings.TrimSuffix(strings.TrimSuffix(content[:first], "\n"), "\r"))
	if delim == "" {
		return 0
	}
	for pos := first; pos < len(content); {
		next := lineEndAfter(content, pos)
		if closesFrontmatter(strings.TrimSuffix(strings.TrimSuffix(content[pos:next], "\n"), "\r"), delim) {
			return next
		}
		pos = next
	}
	return 0
}

// fenceLinePattern matches a fenced code-block delimiter: CommonMark allows up
// to three spaces of indent, then three or more backticks or tildes, then an
// optional info string ("```mdx"). mdxFenceLinePattern allows any indent, as
// MDX does: it has no indented code.
var (
	fenceLinePattern    = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
	mdxFenceLinePattern = regexp.MustCompile("^ *(`{3,}|~{3,})(.*)$")
)

// fenceRules selects how fencedSpansFor reads fences beyond CommonMark.
type fenceRules struct {
	// mdxComments: no fence opens inside an MDX comment, {/* … */}, that
	// starts a line (after any container prefix and indent) outside a fence.
	// The comment runs to its closing brace, blank lines included, or to the
	// end of the page when it never closes; an expression starting with a
	// comment and holding more counts only when it closes before the next
	// blank line (fenceTracker.comment). Set where the profile reads MDX
	// comments: under an import map.
	mdxComments bool
	// anyIndent: a fence line may be indented any amount, as in MDX. Only
	// import recognition sets it; section parsing keeps CommonMark's limit.
	anyIndent bool
	// code holds line ranges MDX reads as JavaScript or JSX (mdxReading's
	// code): no fence opens or closes on a range's later lines. Its first
	// line is read, as import recognition reads it, before it is known to
	// start code.
	code [][2]int
	// noFence holds line ranges, disjoint from code's, read as Markdown but
	// where, as on code's, no fence opens or closes on a range's later
	// lines (mdxReading's noFence).
	noFence [][2]int
}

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
// block, fence lines included, in ascending order, read by CommonMark's rules;
// fencedSpansFor reads them by the given rules.
//
// Fences are read after the frontmatter (frontmatterByteEnd): a fence-like
// line in a YAML block scalar is metadata and opens nothing, so it cannot
// swallow the closing delimiter and every heading after it.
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
	return fencedSpansFor(content, fenceRules{})
}

func fencedSpansFor(content string, rules fenceRules) [][2]int {
	ft := newFenceTracker(rules)
	body := frontmatterByteEnd(content)
	line, code, noFence := 1+strings.Count(content[:body], "\n"), rules.code, rules.noFence
	for pos := body; pos < len(content); {
		for len(code) > 0 && code[0][1] < line {
			code = code[1:]
		}
		for len(noFence) > 0 && noFence[0][1] < line {
			noFence = noFence[1:]
		}
		eol := lineEnd(content, pos)
		next := min(eol+1, len(content))
		resume := next
		if !laterLine(code, line) && !laterLine(noFence, line) {
			resume, _ = ft.line(content, pos, eol, next)
		}
		line += strings.Count(content[pos:resume], "\n")
		pos = resume
	}
	return ft.finish(len(content))
}

// laterLine reports whether line is one of the later lines of ranges' first
// range, the first one not ending before it.
func laterLine(ranges [][2]int, line int) bool {
	return len(ranges) > 0 && line > ranges[0][0] && line <= ranges[0][1]
}

// fenceTracker reads fences a line at a time, so a reader that knows lines
// MDX does not read as Markdown — an ESM block, a multi-line JSX tag — can
// leave them out (importDeclarations); fencedSpansFor feeds it every line.
type fenceTracker struct {
	rules      fenceRules
	pattern    *regexp.Regexp
	open       bool
	fenceChar  byte
	fenceLen   int
	spanStart  int
	containers []fenceContainer
	spans      [][2]int
	// comments and blanks read MDX comments (comment); broken is where the
	// last expression read failed.
	comments *jsText
	blanks   blankLines
	broken   int
}

func newFenceTracker(rules fenceRules) *fenceTracker {
	pattern := fenceLinePattern
	if rules.anyIndent {
		pattern = mdxFenceLinePattern
	}
	return &fenceTracker{rules: rules, pattern: pattern}
}

// line reads the line at pos, which ends at eol; next is the offset of the
// line after it. It returns where reading resumes — next, or past an MDX
// comment the line opens — and whether the line belongs to a fence, its
// opening and closing lines included.
func (f *fenceTracker) line(content string, pos, eol, next int) (resume int, fenced bool) {
	text := content[pos:eol]
	if pos == 0 {
		// A byte order mark is not part of the first line (pageLines).
		text = strings.TrimPrefix(text, byteOrderMark(text))
	}
	line := expandFenceTabs(text)
	if f.open || len(f.containers) > 0 {
		var matched int
		line, matched = continuedFenceLine(line, f.containers)
		if matched < len(f.containers) {
			if f.open {
				f.spans = append(f.spans, [2]int{f.spanStart, pos})
			}
			f.open = false
			f.containers = f.containers[:matched]
		}
	}
	wasOpen := f.open
	if !f.open {
		var added []fenceContainer
		line, added = openingFenceLine(line)
		f.containers = append(f.containers, added...)
	}
	if !f.open && f.rules.mdxComments && strings.HasPrefix(strings.TrimLeft(line, " \t"), "{/*") {
		if resume, ok := f.comment(content, pos+strings.Index(content[pos:eol], "{/*"), eol); ok {
			return resume, false
		}
	}
	if m := f.pattern.FindStringSubmatch(line); m != nil {
		char, length := m[1][0], len(m[1])
		info := strings.TrimSpace(m[2])
		switch {
		case f.open:
			if char == f.fenceChar && length >= f.fenceLen && info == "" {
				f.spans = append(f.spans, [2]int{f.spanStart, next})
				f.open = false
				return next, true
			}
		case char == '`' && strings.Contains(info, "`"):
			// Not an opening fence: "`` `x` ``" and friends.
		default:
			f.open, f.fenceChar, f.fenceLen, f.spanStart = true, char, length, pos
			return next, true
		}
	}
	return next, wasOpen
}

// comment reads the expression starting with a comment whose "{" is at at,
// on a line ending at eol, and returns where reading resumes after it. An MDX
// comment's lines are its text, whatever they look like, blank ones included;
// one never closed runs to the end of the page, where MDX fails. An
// expression holding more than comments is skipped only when it closes
// before the next blank line (mdxFlowEnd); ok is false when it is read as
// Markdown.
func (f *fenceTracker) comment(content string, at, eol int) (resume int, ok bool) {
	if f.comments == nil {
		f.comments, f.blanks = &jsText{src: content}, blankLines{src: content}
	}
	if at < f.broken {
		return 0, false
	}
	switch end, kind := mdxCommentEnd(content, at, f.comments); kind {
	case commentClosed:
		return lineEndAfter(content, end-1), true
	case commentUnclosed:
		return len(content), true
	}
	end, closed := mdxExpressionEnd(content, at, f.blanks.after(eol))
	if !closed {
		f.broken = end // no expression starting before it is read again
		return 0, false
	}
	return lineEndAfter(content, end-1), true
}

// finish closes a fence still open at the end, and returns the spans.
func (f *fenceTracker) finish(end int) [][2]int {
	if f.open {
		f.spans = append(f.spans, [2]int{f.spanStart, end})
		f.open = false
	}
	return f.spans
}

// inSpans reports whether offset falls inside any of the (ascending, disjoint)
// ranges. It is a binary search: callers ask once per match or per line.
func inSpans(spans [][2]int, offset int) bool {
	i := sort.Search(len(spans), func(i int) bool { return spans[i][1] > offset })
	return i < len(spans) && spans[i][0] <= offset
}

// resolveImportPath turns one module path into a target. The candidates are
// importCandidates'; the checks on them, including the containment check that
// keeps an import from reaching outside the project root, are the path
// resolver's (firstFile). That reuse is the point: the import map is a
// symbol-to-path layer over the existing resolver, not a second resolver.
//
// An extensionless import that names a code file ("./Setup" beside Setup.jsx)
// is a component import, skipped like one that spells the extension out. A
// bundler tries code files alone, so one wins over a content file of the same
// name, which is still accepted where no code file is.
func (rp *ReusablePatterns) resolveImportPath(ref, sourceFile string) importTarget {
	ref = rp.moduleName(ref, sourceFile)
	if isBareModuleSpecifier(ref) || !isImportableContent(ref) {
		return importTarget{skipped: true}
	}
	named := rp.namedImportPath(ref, sourceFile)
	if filepath.Ext(ref) == "" {
		// Outside the project nothing is looked at, and only a component can
		// be there: no bundler adds a content extension.
		if rp.leavesRoot(named) || rp.fileExists(rp.resolvedRootPath(), rp.codeCandidates(ref, sourceFile)) {
			return importTarget{skipped: true}
		}
	}
	if resolved, ok := rp.firstFile(rp.inRoot(rp.importCandidates(ref, sourceFile))); ok {
		return importTarget{path: resolved}
	}
	target := importTarget{missingRef: ref}
	if relWithin(rp.resolvedRootPath(), named) {
		target.named = named
	}
	return target
}

// leavesRoot reports whether an import's path, from namedImportPath, lies
// outside a known project root.
func (rp *ReusablePatterns) leavesRoot(named string) bool {
	return rp.root != "" && named != "" && !relWithin(rp.resolvedRootPath(), named)
}

// moduleName returns a normalized specifier without what follows "?" or "#",
// which a bundler reads as an option of the import. A "#" before any "?" may
// belong to the file's name instead, so the whole specifier is kept when it
// names a file, present or removed. A content file it names without the
// extension comes last, since a bundler does not find it. As in removedImport,
// files outside the project root are looked at only beside a removed one.
func (rp *ReusablePatterns) moduleName(ref, sourceFile string) string {
	ref = normalizeSpecifier(ref)
	at := strings.IndexAny(ref, "?#")
	if at < 0 || isBareModuleSpecifier(ref) {
		return ref
	}
	name := normalizeSpecifier(ref[:at])
	if ref[at] == '?' {
		return name
	}
	code, content := rp.importFiles(ref, sourceFile)
	if filepath.Ext(ref) != "" {
		code, content = slices.Concat(code, content), nil // the exact name
	}
	cut, cutContent := rp.importFiles(name, sourceFile)
	base := rp.resolvedRootPath()
	if rp.removedAmong(slices.Concat(code, content, cut, cutContent)) != "" {
		base = rp.removedPaths.repo
	}
	names := func(files []string) bool {
		return rp.removedAmong(files) != "" || rp.fileExists(base, files)
	}
	if names(code) || !names(cut) && names(content) {
		return ref
	}
	return name
}

// normalizeSpecifier returns a module specifier in slash form. One that names
// a directory, as a final "." or ".." does, ends in a slash.
func normalizeSpecifier(ref string) string {
	ref = filepath.ToSlash(strings.TrimSpace(ref))
	if last := ref[strings.LastIndex(ref, "/")+1:]; last == "." || last == ".." {
		ref += "/"
	}
	return ref
}

// importBase returns the directory a normalized specifier starts from, with
// symlinks resolved, and the rest of the specifier. A leading "/" is
// project-root relative, and "./" or "../" is relative to the importing page,
// at its real path: that is where a bundler reads a page reached through a
// symlink. The directory is "" when it is not known.
func (rp *ReusablePatterns) importBase(ref, sourceFile string) (dir, rest string) {
	if rootRel, ok := strings.CutPrefix(ref, "/"); ok {
		return rp.resolvedRootPath(), rootRel
	}
	if sourceFile == "" {
		return "", ref
	}
	page := absClean(sourceFile)
	if resolved, err := filepath.EvalSymlinks(page); err == nil {
		page = resolved
	}
	return filepath.Dir(page), ref
}

// inRoot yields the paths, whose directory importBase returned, that lie inside
// the project root, spelled from rp.root. Nothing is looked at outside it.
func (rp *ReusablePatterns) inRoot(paths []string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for _, path := range paths {
			if rel, ok := relUnder(rp.resolvedRootPath(), path); ok && !yield(filepath.Join(rp.root, rel)) {
				return
			}
		}
	}
}

// importCandidates returns the content files a normalized specifier can name,
// in lookup order, trying the reusable extensions when it carries none. Its
// base is importBase's and nothing else: the shared directories directPathBases
// also searches belong to include captures, and falling back to them here would
// report an import left behind by a move into snippets/ as resolved. A path
// may lie outside the project root.
func (rp *ReusablePatterns) importCandidates(ref, sourceFile string) []string {
	dir, rest := rp.importBase(ref, sourceFile)
	if dir == "" || rest == "" {
		return nil
	}
	if strings.HasSuffix(rest, "/") {
		rest += "index"
	}
	return rp.pathCandidates(dir, rest, rp.extensions)
}

// typeScriptSources are the extensions of the files a specifier spelled with a
// JavaScript extension also names under ImportsTypeScriptSources: TypeScript
// code imports a module by the name its compiled file would have.
var typeScriptSources = map[string][]string{
	".js": {".ts", ".tsx"}, ".jsx": {".tsx", ".ts"}, ".mjs": {".mts"}, ".cjs": {".cts"},
}

// codeCandidates returns the files a bundler tries for a normalized specifier
// of anything but content: the exact name when it has an extension, its
// TypeScript source, the name with each of moduleExtensions added, since
// "./Button.v2" may be Button.v2.jsx, and a directory's index file. A
// package.json there may name another file, so it counts as one too. A path may
// lie outside the project root.
func (rp *ReusablePatterns) codeCandidates(ref, sourceFile string) []string {
	dir, rest := rp.importBase(ref, sourceFile)
	if dir == "" || rest == "" {
		return nil
	}
	name := filepath.Join(dir, filepath.FromSlash(rest))
	var paths []string
	if ext := filepath.Ext(rest); ext != "" {
		paths = append(paths, name)
		if rp.capabilities.ImportsTypeScriptSources {
			for _, source := range typeScriptSources[ext] {
				paths = append(paths, strings.TrimSuffix(name, ext)+source)
			}
		}
	}
	stems := []string{name, filepath.Join(name, "index")}
	if strings.HasSuffix(rest, "/") {
		stems = stems[1:]
	}
	for _, stem := range stems {
		for _, ext := range moduleExtensions {
			paths = append(paths, stem+ext)
		}
	}
	return append(paths, filepath.Join(name, "package.json"))
}

// fileExists reports whether one of the paths is a file below base, spelled as
// the file system spells it. A path outside base is not looked at. The file is
// not read, so unlike firstFile's it may be a symlink out of the project.
func (rp *ReusablePatterns) fileExists(base string, paths []string) bool {
	for _, path := range paths {
		if !relWithin(base, path) {
			continue
		}
		if info, err := os.Stat(path); err == nil && !info.IsDir() && rp.caseExactUnder(base, path) {
			return true
		}
	}
	return false
}

// namedImportPath returns the absolute path an import names as it is written,
// without looking for a file there, or "" when importBase does not know where
// to start. The path may lie outside the project root.
func (rp *ReusablePatterns) namedImportPath(ref, sourceFile string) string {
	dir, rest := rp.importBase(ref, sourceFile)
	if dir == "" || rest == "" {
		return ""
	}
	return filepath.Join(dir, filepath.FromSlash(rest))
}
