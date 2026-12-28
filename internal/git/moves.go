package git

import (
	"bytes"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode"
)

// repositoryCommit identifies one commit of one repository.
type repositoryCommit struct{ root, commit string }

// movesEntry holds what one commit moved unchanged, old path by new path, and
// the dates those old paths had before it.
type movesEntry struct {
	once  sync.Once
	moves map[string]string

	earlierOnce sync.Once
	earlier     map[string]FileInfo
}

// ContentLastModified is FileLastModified for a file whose text matters and
// whose path does not, such as a snippet: a commit that only moved the file is
// passed over, and the file is dated by the last commit that changed its text.
// Without that, moving a snippet makes every section including it look newly
// updated. Blame follows moves in the same way, so a page and the snippets it
// includes are dated alike.
//
// Only an exact move is passed over: the commit removes a file and adds one
// with the same content. A move that also edits the file is an edit. When Git
// cannot answer for an earlier path, the date of the move stands.
func (c *FileInfoCache) ContentLastModified(filePath string) (*FileInfo, error) {
	if c == nil {
		c = NewFileInfoCache()
	}
	entry := c.lookedUp(filePath)
	if entry.info == nil {
		return nil, entry.err
	}
	entry.contentOnce.Do(func() { entry.content = c.beforeMoves(filePath, entry.info) })
	return withPath(entry.content, filePath), entry.err
}

// beforeMoves follows filePath back from info, its last commit, through the
// commits that only moved it.
func (c *FileInfoCache) beforeMoves(filePath string, info *FileInfo) *FileInfo {
	root, err := c.GitRoot(filePath)
	if err != nil {
		return info
	}
	rel, err := filepath.Rel(root, normaliseCachePath(filePath))
	if err != nil {
		return info
	}
	path, spelled := filepath.ToSlash(rel), false
	for {
		commit := c.commitMoves(root, info.LastCommit)
		if len(commit.moves) == 0 {
			return info
		}
		if !spelled {
			path, spelled = c.gitSpelling(root, path), true
		}
		from, moved := commit.moves[path]
		if !moved {
			return info
		}
		earlier := c.beforeCommit(root, info.LastCommit, from, commit)
		if earlier == nil {
			return info
		}
		info, path = earlier, from
	}
}

// gitSpelling returns the name Git records for a path read from disk. They
// differ on macOS alone, where Git composes the accents a file name on disk may
// hold decomposed.
func (c *FileInfoCache) gitSpelling(root, path string) string {
	if runtime.GOOS != "darwin" || !strings.ContainsFunc(path, func(r rune) bool { return r > unicode.MaxASCII }) {
		return path
	}
	out, err := c.gitOutput(root, "", "--literal-pathspecs", "ls-files", "-z", "--", path)
	if name, rest, _ := strings.Cut(string(out), "\x00"); err == nil && name != "" && rest == "" {
		return name
	}
	return path
}

// maxPathArguments bounds the bytes of paths given to one command, below the
// 32 KiB Windows allows a command line.
const maxPathArguments = 16 << 10

// beforeCommit dates path, which the commit moved away, as of the commit's
// parent: a commit that moves a file is not a merge, so ^ is its one parent.
// It returns nil when Git has no answer. A commit often moves many files, so
// with a batch they are dated together.
func (c *FileInfoCache) beforeCommit(root, commit, path string, moved *movesEntry) *FileInfo {
	if len(moved.moves) > 1 && c.lastModified && c.batch(root).files != nil {
		moved.earlierOnce.Do(func() {
			paths, size := make([]string, 0, len(moved.moves)), 0
			for _, from := range moved.moves {
				paths = append(paths, from)
				size += len(from) + 1
			}
			if size > maxPathArguments {
				paths = nil // the whole tree
			}
			moved.earlier = c.readLastModified(root, commit+"^", paths...)
			commits := map[string]bool{}
			for _, from := range moved.moves {
				if info, ok := moved.earlier[from]; ok {
					commits[info.LastCommit] = true
				}
			}
			c.preloadMoves(root, commits)
		})
		if info, ok := moved.earlier[path]; ok {
			return &info
		}
	}
	out, err := c.gitOutput(root, "", "--literal-pathspecs", "log", "-1", logFormat, commit+"^", "--", path)
	if err != nil {
		return nil
	}
	info, err := parseLogInfo(path, out)
	if err != nil {
		return nil
	}
	return info
}

// commitMoves returns the commit's entry with its moves read. With a batch,
// the commits that date the repository's files are read together on the first
// call.
func (c *FileInfoCache) commitMoves(root, commit string) *movesEntry {
	key := repositoryCommit{root, commit}
	c.mu.Lock()
	if c.moves == nil {
		c.moves = make(map[repositoryCommit]*movesEntry)
	}
	entry := c.moves[key]
	if entry == nil {
		entry = &movesEntry{}
		c.moves[key] = entry
	}
	c.mu.Unlock()
	entry.once.Do(func() {
		if c.lastModified {
			batch := c.batch(root)
			batch.movesOnce.Do(func() {
				commits := map[string]bool{}
				for _, info := range batch.files {
					commits[info.LastCommit] = true
				}
				c.preloadMoves(root, commits)
			})
		}
		c.mu.Lock()
		moves, known := c.readMoves[key]
		c.mu.Unlock()
		if !known {
			moves = c.loadMoves(root, map[string]bool{commit: true})[commit]
		}
		entry.moves = moves
	})
	return entry
}

// preloadMoves reads the moves of several commits with one command, for the
// commitMoves calls to come.
func (c *FileInfoCache) preloadMoves(root string, commits map[string]bool) {
	unread := make(map[string]bool, len(commits))
	c.mu.Lock()
	for commit := range commits {
		if _, known := c.readMoves[repositoryCommit{root, commit}]; !known {
			unread[commit] = true
		}
	}
	c.mu.Unlock()
	loaded := c.loadMoves(root, unread)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.readMoves == nil {
		c.readMoves = make(map[repositoryCommit]map[string]string, len(loaded))
	}
	for commit, moves := range loaded {
		c.readMoves[repositoryCommit{root, commit}] = moves
	}
}

// loadMoves reads the unchanged moves of each commit. diff-tree takes no
// rename or format setting from the user's configuration, lists nothing for a
// merge or a root commit, and compares object names only, since every move it
// is asked for is exact. The result has an entry for every commit asked
// about, and is nil when Git fails or prints something unexpected.
func (c *FileInfoCache) loadMoves(root string, commits map[string]bool) map[string]map[string]string {
	if len(commits) == 0 {
		return nil
	}
	moves := make(map[string]map[string]string, len(commits))
	var input strings.Builder
	for commit := range commits {
		moves[commit] = nil
		input.WriteString(commit + "\n")
	}
	out, err := c.gitOutput(root, input.String(), "diff-tree", "--stdin", "-r", "-z", "--find-renames=100%", "--diff-filter=R")
	if err != nil {
		return nil
	}
	// A commit's name comes before its records: ":<modes> <blobs> R100", the
	// old path and the new path. Every field ends in NUL.
	var commit string
	for len(out) > 0 {
		var field, from, to []byte
		field, out, _ = bytes.Cut(out, []byte{0})
		if !bytes.HasPrefix(field, []byte(":")) {
			if commit = string(field); !commits[commit] {
				return nil
			}
			continue
		}
		from, out, _ = bytes.Cut(out, []byte{0})
		to, out, _ = bytes.Cut(out, []byte{0})
		if commit == "" || !bytes.HasSuffix(field, []byte(" R100")) || len(from) == 0 || len(to) == 0 {
			return nil
		}
		if moves[commit] == nil {
			moves[commit] = map[string]string{}
		}
		moves[commit][string(to)] = string(from)
	}
	return moves
}
