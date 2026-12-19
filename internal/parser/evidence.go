package parser

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"sort"
	"strconv"
	"strings"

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

// enrichChunks attaches heading identities, own-content hashes and located references.
// page is original as MDX reads it, read when rp has an import map.
//
// Fences are read once, on the whole page: a chunk read alone loses the
// frontmatter, MDX comments and code lines around it, so a fence a comment
// opens could hide the references after it.
func enrichChunks(chunks []Chunk, original string, page mdxReading, rp *ReusablePatterns) {
	lines := strings.Split(original, "\n")
	own := original
	if rp != nil && rp.importMap {
		own, _ = maskImportDeclarations(original, page.decls)
	}
	ownLines := strings.Split(own, "\n")
	referenceContent := own
	if rp != nil && (rp.capabilities.MaskFencedChunking || rp.capabilities.SkipFencedCaptures) {
		masked := []byte(referenceContent)
		for _, span := range fencedSpansFor(referenceContent, page.fenceRules(rp.importMap)) {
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
		c.Fingerprint = Fingerprint(strings.Join(ownLines[start:end], "\n"))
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

// ResolveDependency uses precisely the existing resolution/freshness strategy.
func ResolveDependency(d Dependency, source string, rp *ReusablePatterns) Dependency {
	if rp == nil {
		d.Status = "unresolved"
		return d
	}
	rp.traceFiles = nil
	rp.traceRoots = map[string]string{}
	rp.supportIssues = nil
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
		fi, _ := rp.cache.FileLastModified(target)
		d.Files = append(d.Files, DependencyFile{Path: path, Info: fi, Fingerprint: Fingerprint(string(data))})
	}
	d.Issues = append([]SupportIssue{}, rp.supportIssues...)
	if len(d.Issues) > 0 && d.Status == "resolved" {
		d.Status = "partial"
	}
	return d
}
