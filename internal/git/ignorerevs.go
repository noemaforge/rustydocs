package git

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// IgnoreRevsFile lists commits that git blame passes over, such as one that
// only reformatted the files. It is read from the root of the working tree.
const IgnoreRevsFile = ".git-blame-ignore-revs"

// ignoreRevsSetting is what the configuration that applies in a repository
// says about the lists of commits blame passes over.
type ignoreRevsSetting struct {
	any    bool     // there is a value
	off    bool     // an empty value turned IgnoreRevsFile off
	named  bool     // a value names IgnoreRevsFile
	others []string // the values that name other lists
	length int      // of the repository's object names
}

func readIgnoreRevsSetting(root string) ignoreRevsSetting {
	s := ignoreRevsSetting{length: 40}
	// The type expands "~/" and leaves out an ":(optional)" file that is
	// missing. Git exits 1 when there is no value, which is no error here.
	out, _ := Command(root, "config", "--null", "--type=path", "--get-regexp",
		`^(blame\.ignorerevsfile|extensions\.objectformat)$`).Output()
	for rest := string(out); rest != ""; {
		var entry string
		entry, rest, _ = strings.Cut(rest, "\x00")
		key, value, _ := strings.Cut(entry, "\n")
		if key == "extensions.objectformat" {
			if value == "sha256" {
				s.length = 64
			}
			continue
		}
		s.any = true
		switch {
		case value == "":
			s.off, s.named, s.others = true, false, nil
		case isIgnoreRevsFile(root, value):
			s.off, s.named = false, true
		default:
			s.others = append(s.others, value)
		}
	}
	return s
}

// missingOptionalIgnoreRevs returns the lists readIgnoreRevsSetting leaves out.
// The change under review may have removed one that the merge base has.
func missingOptionalIgnoreRevs(root string) []string {
	var lists []string
	out, _ := Command(root, "config", "--null", "--get-all", "blame.ignoreRevsFile").Output()
	for value := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		if value == "" {
			lists = nil
			continue
		}
		path, optional := strings.CutPrefix(value, ":(optional)")
		if path = filepath.FromSlash(path); !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		_, err := os.Stat(path)
		if _, inside := pathInTree(root, path); optional && inside && err != nil {
			lists = append(lists, filepath.ToSlash(path))
		}
	}
	return lists
}

// isIgnoreRevsFile reports whether a configured path is root's IgnoreRevsFile.
func isIgnoreRevsFile(root, path string) bool {
	path = filepath.FromSlash(path)
	if !filepath.IsAbs(path) {
		return filepath.Clean(path) == IgnoreRevsFile
	}
	list := filepath.Join(root, IgnoreRevsFile)
	if filepath.Clean(path) == list {
		return true
	}
	a, errA := os.Lstat(path)
	b, errB := os.Lstat(list)
	return errA == nil && errB == nil && os.SameFile(a, b)
}

const (
	forgetIgnoreRevs = "--ignore-revs-file="
	useIgnoreRevs    = "--ignore-revs-file=" + IgnoreRevsFile
)

// blameOptions returns the options that make git blame in root pass over the
// commits its IgnoreRevsFile lists. Git reads the file by itself from version
// 2.98 on. Naming it gives a line the same date with every Git.
//
// Blame stops at a list it cannot parse, and at a named one that is missing.
// Neither may cost a scan its dates, so such a list counts as empty. unusable
// reports the first case. The empty option makes Git forget the configured
// lists, which are then named again. Git before 2.98 still reads them first:
// if the configuration names a bad one, blame fails and the scan reports that.
func blameOptions(root string) (options []string, unusable bool) {
	setting := readIgnoreRevsSetting(root)
	path := filepath.Join(root, IgnoreRevsFile)
	info, err := os.Lstat(path)
	if err != nil && !setting.any {
		return nil, false
	}
	options = []string{forgetIgnoreRevs}
	for _, other := range setting.others {
		options = append(options, "--ignore-revs-file="+other)
	}
	if err != nil || setting.off {
		return options, false
	}
	switch {
	case info.Mode().IsRegular():
		revs, err := os.ReadFile(path)
		if err != nil || !validIgnoreRevs(revs, setting.length) {
			return options, true
		}
	case !setting.named || info.Mode()&os.ModeSymlink == 0:
		// Git by itself passes by a symlink, and follows one it is told to.
		return options, false
	}
	return append(options, useIgnoreRevs), false
}

// validIgnoreRevs reports whether git blame can parse a list of commits: one
// full object name to a line, with space around it and "#" comments allowed.
// A NUL byte is not, even in a comment.
func validIgnoreRevs(revs []byte, length int) bool {
	if bytes.IndexByte(revs, 0) >= 0 {
		return false
	}
	for line := range strings.SplitSeq(string(revs), "\n") {
		line, _, _ = strings.Cut(line, "#")
		if line = strings.Trim(line, " \t\r"); line == "" {
			continue
		}
		if len(line) != length || strings.Trim(line, "0123456789abcdefABCDEF") != "" {
			return false
		}
	}
	return true
}

// blameEntry is one repository's blameOptions, asked for once in a run.
type blameEntry struct {
	once     sync.Once
	options  []string
	unusable bool
}

// BlameInfo returns GetBlameInfo(filePath), reading the repository's list of
// commits to pass over once per run.
func (c *FileInfoCache) BlameInfo(filePath string) ([]LineInfo, error) {
	var options []string
	// Without a root blame fails as well, and says why.
	if root, err := c.GitRoot(filePath); err == nil {
		options = c.blameOptions(filepath.FromSlash(root))
	}
	return blame(filePath, options, "--no-textconv", "--line-porcelain", filePath)
}

// ReviewBlameInfo reads committed lines from the pinned review tree, passing
// over the commits Review.pinIgnoreRevs listed there and no others.
func (c *FileInfoCache) ReviewBlameInfo(filePath string) ([]LineInfo, error) {
	options := []string{forgetIgnoreRevs}
	if root, err := c.GitRoot(filePath); err == nil {
		info, err := os.Lstat(filepath.Join(filepath.FromSlash(root), IgnoreRevsFile))
		if err == nil && info.Mode().IsRegular() {
			options = append(options, useIgnoreRevs)
		}
	}
	return blame(filePath, options, "--line-porcelain", "HEAD", "--", "./"+filepath.Base(filePath))
}

func blame(filePath string, options []string, args ...string) ([]LineInfo, error) {
	return readBlame(Command(filepath.Dir(filePath), slices.Concat([]string{"blame"}, options, args)...))
}

func (c *FileInfoCache) blameOptions(root string) []string {
	if c == nil {
		options, _ := blameOptions(root)
		return options
	}
	c.mu.Lock()
	if c.blame == nil {
		c.blame = make(map[string]*blameEntry)
	}
	entry := c.blame[root]
	if entry == nil {
		entry = &blameEntry{}
		c.blame[root] = entry
	}
	c.mu.Unlock()
	entry.once.Do(func() { entry.options, entry.unusable = blameOptions(root) })
	return entry.options
}

// UnusableIgnoreRevs returns the IgnoreRevsFile of each repository whose list
// BlameInfo counted as empty because it could not be read or parsed, sorted. Call it
// after the lookups are done.
func (c *FileInfoCache) UnusableIgnoreRevs() []string {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var lists []string
	for root, entry := range c.blame {
		if entry.unusable {
			lists = append(lists, filepath.Join(root, IgnoreRevsFile))
		}
	}
	slices.Sort(lists)
	return lists
}
