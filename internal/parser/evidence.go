package parser

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/noemaforge/rustydocs/internal/config"
	"github.com/noemaforge/rustydocs/internal/git"
)

// Dependency is one rendered reference occurrence, with every supporting file
// visited by the existing resolver. Locations are one-based byte columns.
type Dependency struct {
	Reference    string
	Line, Column int
	Status       string
	Files        []DependencyFile
	Issues       []SupportIssue
	MissingPaths []string // repository-relative targets, only for review dependency scans
}

// DependencyFile retains one supporting file, its Git evidence and working-tree hash.
type DependencyFile struct {
	Path        string
	Info        *git.FileInfo
	Fingerprint string
}

// Fingerprint normalizes CRLF to LF, removes leading/trailing blank lines and terminal
// newlines, then hashes UTF-8 bytes with SHA-256. Internal whitespace is retained.
func Fingerprint(content string) string {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(content, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// maskImportDeclarations blanks decls, which importDeclarations found in a
// text of content's length and line structure, preserving line positions and
// any rendered content around them. The returned set holds the masked line
// numbers. Callers that mask fenced lines first pass the declarations of the
// unmasked text, so every caller judges the same text.
func maskImportDeclarations(content string, decls []importDeclaration) (string, map[int]bool) {
	ignored := map[int]bool{}
	masked := []byte(content)
	for _, d := range decls {
		for line := d.startLine; line <= d.endLine; line++ {
			ignored[line] = true
		}
		for i := d.start; i < d.end; i++ {
			if content[i] != '\n' {
				masked[i] = ' '
			}
		}
	}
	return string(masked), ignored
}

// reviewComments ignores comment delimiters shown inside code examples.
// Work in original byte offsets so a live tag after a comment keeps its column.
func reviewComments(src string, fences, inline [][2]int, mdx bool) [][2]int {
	var spans [][2]int
	text := &jsText{src: src}
	for i := 0; i < len(src); {
		if src[i] != '<' && src[i] != '{' {
			i++
			continue
		}
		if end, ok := spanEnd(fences, i); ok {
			i = end
			continue
		}
		if end, ok := spanEnd(inline, i); ok {
			i = end
			continue
		}
		end := i
		if strings.HasPrefix(src[i:], "<!--") {
			if n := strings.Index(src[i+4:], "-->"); n >= 0 {
				end = i + 4 + n + 3
			} else {
				end = len(src)
			}
		} else if mdx && src[i] == '{' {
			end, _ = mdxCommentEnd(src, i, text)
		}
		if end > i {
			spans = append(spans, [2]int{i, end})
			i = end
		} else {
			i++
		}
	}
	return spans
}

// enrichChunks attaches heading identities, own-content hashes and located references.
// page is original as MDX reads it, read when rp has an import map.
//
// Fences are read once, on the whole page: a chunk read alone loses the
// frontmatter, MDX comments and code lines around it, so a fence a comment
// opens could hide the references after it.
func enrichChunks(chunks []Chunk, original string, page mdxReading, rp *ReusablePatterns, keepText bool) {
	lines := strings.Split(original, "\n")
	own := original
	if rp != nil && rp.importMap {
		own, _ = maskImportDeclarations(original, page.decls)
	}
	ownLines := strings.Split(own, "\n")
	referenceContent := own
	if rp != nil && (rp.removedPaths != nil || rp.capabilities.MaskFencedChunking || rp.capabilities.SkipFencedCaptures) {
		masked := []byte(referenceContent)
		fences := fencedSpansFor(referenceContent, page.fenceRules(rp.importMap))
		spans := fences
		// Examples cannot establish that a page renders a removed snippet.
		if rp.removedPaths != nil {
			inline := legacyInlineCode(referenceContent, fences, 0)
			comments := reviewComments(referenceContent, fences, inline, rp.importMap)
			spans = append(spans, inline...)
			spans = append(spans, comments...)
		}
		for _, span := range spans {
			for i := span[0]; i < span[1]; i++ {
				if masked[i] != '\n' {
					masked[i] = ' '
				}
			}
		}
		referenceContent = string(masked)
	}
	referenceLines := strings.Split(referenceContent, "\n")
	type heading struct {
		level int
		title string
	}
	var stack []heading
	occurrences := map[string]int{}
	for i := range chunks {
		c := &chunks[i]
		if c.IsHeader && c.Level > 0 {
			for len(stack) > 0 && stack[len(stack)-1].level >= c.Level {
				stack = stack[:len(stack)-1]
			}
			stack = append(stack, heading{c.Level, c.Title})
		}
		c.HeadingPath = make([]string, 0, len(stack))
		for _, h := range stack {
			c.HeadingPath = append(c.HeadingPath, h.title)
		}
		key, _ := json.Marshal(c.HeadingPath)
		kind := "section"
		if !c.IsHeader {
			kind = "paragraph"
			if len(stack) == 0 {
				kind = "preamble"
			}
		}
		base := string(key) + ":" + kind
		occurrences[base]++
		c.LogicalKey = base + ":" + strconv.Itoa(occurrences[base])
		start, end := max(0, c.StartLine-1), min(len(lines), c.EndLine)
		if start > end {
			continue
		}
		text := strings.Join(ownLines[start:end], "\n")
		c.Fingerprint = Fingerprint(text)
		if keepText {
			c.Text = text
		}
		// The text is masked already; reading its fences again, without
		// the page around it, would only lose context.
		c.Dependencies = findDependencies(strings.Join(referenceLines[start:end], "\n"), c.StartLine, rp, false)
		c.Reusables = findReusables(strings.Join(referenceLines[start:end], "\n"), rp, false)
	}
}

// FindDependencies locates rendered reference captures while retaining their original spelling.
// content is read on its own: a fence in it hides what follows.
func FindDependencies(content string, startLine int, rp *ReusablePatterns) []Dependency {
	return findDependencies(content, startLine, rp, true)
}

// findDependencies is FindDependencies; readFences false means content's
// fences are masked already.
func findDependencies(content string, startLine int, rp *ReusablePatterns, readFences bool) []Dependency {
	out := []Dependency{}
	if rp == nil {
		rp = DefaultReusablePatterns()
	}
	var fences [][2]int
	if readFences && rp.capabilities.SkipFencedCaptures {
		fences = fencedSpansFor(content, fenceRules{mdxComments: rp.importMap})
	}
	seen := map[string]bool{}
	for i, pattern := range rp.patterns {
		for _, m := range pattern.FindAllStringSubmatchIndex(content, -1) {
			if len(m) < 4 || m[2] < 0 || inSpans(fences, m[0]) {
				continue
			}
			ref := content[m[2]:m[3]]
			if rp.capabilities.SkipURLCaptures && strings.Contains(ref, "://") {
				continue
			}
			if !rp.isComponentPattern(i) {
				rp.noteIncludeCapture(ref)
			}
			key := strconv.Itoa(m[2]) + ":" + ref
			if seen[key] {
				continue
			}
			seen[key] = true
			before := content[:m[2]]
			col := m[2] - strings.LastIndex(before, "\n")
			if startLine == 1 && !strings.Contains(before, "\n") && strings.HasPrefix(content, "\ufeff") {
				col -= len("\ufeff") // a byte order mark is no part of the line's text
			}
			out = append(out, Dependency{Reference: ref, Line: startLine + strings.Count(before, "\n"), Column: col, Files: []DependencyFile{}})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		return out[i].Column < out[j].Column
	})
	return out
}

// RemovedPaths indexes old paths once for all pages in the pinned tree.
// Its keys are absolute candidates. Only repository-relative values leave the parser.
type RemovedPaths struct {
	repo    string // the review root the paths lie in
	paths   map[string]string
	layouts []string
	legacy  legacyPaths
}

// NewRemovedPaths preserves the lookup order even when a whole directory
// disappeared. A sorted theme list also handles a deleted theme's last file.
func NewRemovedPaths(repo string, paths map[string]string, root, dir string, extensions []string) *RemovedPaths {
	r := &RemovedPaths{repo: repo, paths: paths, legacy: make(legacyPaths)}
	themes := filepath.Join(root, "themes")
	var names, legacy []string
	for path := range paths {
		if root != "" {
			if rel, ok := relUnder(themes, path); ok {
				if theme, rest, ok := strings.Cut(rel, "/"); ok && strings.HasPrefix(rest, "layouts/shortcodes/") {
					names = append(names, theme)
				}
			}
		}
		if dir != "" && relWithin(dir, path) && slices.Contains(extensions, filepath.Ext(path)) {
			legacy = append(legacy, path)
		}
	}
	sort.Strings(names)
	r.layouts = []string{filepath.Join(root, "layouts")}
	for _, theme := range slices.Compact(names) {
		r.layouts = append(r.layouts, filepath.Join(themes, theme, "layouts"))
	}
	// WalkDir visits a directory's children before its next sibling.
	slices.SortFunc(legacy, func(a, b string) int {
		key := func(path string) string { return strings.ReplaceAll(filepath.ToSlash(path), "/", "\x00") }
		return strings.Compare(key(a), key(b))
	})
	for _, path := range legacy {
		r.legacy.add(dir, path, filepath.Ext(path))
	}
	return r
}

func (r *RemovedPaths) lookup(path string) string {
	if r == nil {
		return ""
	}
	return r.paths[path]
}

// removed returns the old Git path at candidate when it lies inside base.
func (rp *ReusablePatterns) removed(base, candidate string) string {
	if old := rp.removedPaths.lookup(candidate); old != "" && relWithin(base, candidate) {
		return old
	}
	return ""
}

// firstRemoved returns the first candidate that is a removed path inside the
// project root.
func (rp *ReusablePatterns) firstRemoved(candidates iter.Seq[string]) string {
	for candidate := range candidates {
		if old := rp.removed(rp.root, candidate); old != "" {
			return old
		}
	}
	return ""
}

// RemovedImport is an import declaration naming a removed path.
type RemovedImport struct {
	Path         string // repository-relative
	Line, Column int    // of the module specifier, one-based; Column counts bytes
}

// RemovedImports returns the page's imports of paths the review removed, in
// source order. Unlike a missing dependency, such an import needs no use of
// the name it binds and may name a file of any kind, such as a component:
// either way the page does not build without the file. Only a pinned review
// under an import map knows removed paths.
func (rp *ReusablePatterns) RemovedImports(source string) []RemovedImport {
	if !rp.importMap || rp.removedPaths == nil || len(rp.removedPaths.paths) == 0 {
		return nil
	}
	data, err := os.ReadFile(filepath.Clean(source))
	if err != nil {
		return nil
	}
	src := strings.ReplaceAll(string(data), "\r\n", "\n")
	var out []RemovedImport
	for _, d := range importDeclarations(src) {
		if d.tentative {
			continue // MDX binds nothing there, so the page may build
		}
		old := rp.removedImport(d.specifier, source)
		if old == "" {
			continue
		}
		before := src[:d.specifierAt]
		start := strings.LastIndex(before, "\n") + 1
		if start == 0 {
			start = len(byteOrderMark(src)) // no part of the first line's text
		}
		out = append(out, RemovedImport{Path: old, Line: 1 + strings.Count(before, "\n"), Column: d.specifierAt - start + 1})
	}
	return out
}

// removedImport returns the removed path an import specifier names, or "".
// Files are tried in a bundler's order, so an import that another file still
// satisfies is not reported: code files first, then, for a specifier that can
// name content, content files. Outside the project root, only a specifier that
// names one of Git's old paths has the files beside that path looked at.
func (rp *ReusablePatterns) removedImport(ref, source string) string {
	ref = rp.moduleName(ref, source)
	if isBareModuleSpecifier(ref) {
		return ""
	}
	code, content := rp.importFiles(ref, source)
	oldCode, oldContent := rp.removedAmong(code), rp.removedAmong(content)
	if oldCode == "" && oldContent == "" || rp.fileExists(rp.removedPaths.repo, code) {
		return ""
	}
	if oldCode != "" {
		return oldCode
	}
	if rp.fileExists(rp.removedPaths.repo, content) {
		return ""
	}
	return oldContent
}

// importFiles returns the code files and the content files a normalized
// specifier can name. One without an extension that leaves the project root
// names no content (see resolveImportPath).
func (rp *ReusablePatterns) importFiles(ref, source string) (code, content []string) {
	importable, extensionless := isImportableContent(ref), filepath.Ext(ref) == ""
	if !importable || extensionless {
		code = rp.codeCandidates(ref, source)
	}
	if importable && !(extensionless && rp.leavesRoot(rp.namedImportPath(ref, source))) {
		content = rp.importCandidates(ref, source)
	}
	return code, content
}

// removedAmong returns the first of the paths that Git had before the change
// and has no more. It opens nothing, so a path may lie anywhere.
func (rp *ReusablePatterns) removedAmong(paths []string) string {
	for _, path := range paths {
		if old := rp.removedPaths.lookup(path); old != "" {
			return old
		}
	}
	return ""
}

// missingPath follows resolver precedence when several possible targets
// disappeared together. Only consider old Git paths, without opening them.
func (rp *ReusablePatterns) missingPath(ref, source string) string {
	if rp.importMap && !rp.fromIncludePattern(ref) {
		if target, ok := rp.importsFor(source)[ref]; ok {
			// A removed component is RemovedImports' alone.
			if old := rp.removedImport(target.missingRef, source); isImportableContent(old) {
				return old
			}
			return ""
		}
	}
	if rp.resolver == config.ResolverPath || rp.capabilities.PathCapturesOnly {
		if old := rp.firstRemoved(rp.directCandidates(ref, source)); old != "" {
			return old
		}
	}
	if rp.capabilities.PathCapturesOnly {
		return ""
	}
	name := normalizeReusableName(ref)
	if rp.reusablesDir != "" {
		for _, stem := range []string{name, filepath.Join(name, "index")} {
			for _, ext := range rp.extensions {
				if old := rp.removed(rp.reusablesDir, filepath.Join(rp.reusablesDir, stem+ext)); old != "" {
					return old
				}
			}
		}
	}
	if rp.resolver == config.ResolverHugo && rp.root != "" {
		for _, layouts := range rp.removedPaths.layouts {
			for _, candidate := range shortcodeCandidates(layouts, name) {
				if old := rp.removed(rp.root, candidate); old != "" {
					return old
				}
			}
		}
	}
	return rp.removedPaths.lookup(rp.removedPaths.legacy[name])
}

// ResolveDependency uses precisely the existing resolution/freshness strategy.
func ResolveDependency(d Dependency, source string, rp *ReusablePatterns) Dependency {
	if rp == nil {
		d.Status = "unresolved"
		return d
	}
	rp.traceFiles = nil
	rp.traceRoots = map[string]string{}
	rp.supportIssues = nil
	rp.traceMissing = nil
	d.MissingPaths = nil
	d.Files = nil
	d.Issues = nil
	rp.collectTrace = true
	defer func() { rp.collectTrace = false }()
	_, status := ResolveReusable(d.Reference, source, rp)
	d.Status = map[Resolution]string{ResolutionResolved: "resolved", ResolutionUnresolved: "unresolved", ResolutionSkipped: "skipped"}[status]

	sort.Strings(rp.traceFiles)
	previous := ""
	for _, path := range rp.traceFiles {
		if path == previous {
			continue
		}
		previous = path
		// Reauthorize at the fingerprint boundary and read the physical target.
		target, status := supportingTarget(path, rp.traceRoots[path])
		if status != "" {
			rp.noteSupportIssue("reusable_support_"+status, "supporting file")
			continue
		}
		data, err := os.ReadFile(target)
		if err != nil {
			rp.noteSupportIssue("reusable_support_missing", "supporting file")
			continue
		}
		fi, _ := rp.cache.ContentLastModified(target)
		d.Files = append(d.Files, DependencyFile{Path: path, Info: fi, Fingerprint: Fingerprint(string(data))})
	}
	d.Issues = append([]SupportIssue{}, rp.supportIssues...)
	if status == ResolutionUnresolved && rp.removedPaths != nil && len(rp.removedPaths.paths) > 0 {
		if old := rp.missingPath(d.Reference, source); old != "" {
			d.MissingPaths = []string{old}
		}
	}
	d.MissingPaths = append(d.MissingPaths, rp.traceMissing...)
	if len(d.Issues) > 0 && d.Status == "resolved" {
		d.Status = "partial"
	}
	return d
}
