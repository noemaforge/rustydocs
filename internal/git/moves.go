package git

import (
	"bytes"
	"path/filepath"
	"strings"
	"sync"
)

// repositoryCommit identifies one commit of one repository.
type repositoryCommit struct{ root, commit string }

type movesEntry struct {
	once  sync.Once
	moves map[string]string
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
	for path := filepath.ToSlash(rel); ; {
		from, moved := c.movedBy(root, info.LastCommit)[path]
		if !moved {
			return info
		}
		// A commit that moves a file is not a merge, so ^ is its one parent.
		out, err := c.gitOutput(root, "", "--literal-pathspecs", "log", "-1", logFormat, info.LastCommit+"^", "--", from)
		if err != nil {
			return info
		}
		earlier, err := parseLogInfo(filePath, out)
		if err != nil || earlier == nil {
			return info
		}
		info, path = earlier, from
	}
}

// movedBy returns the files a commit moved unchanged, old path by new path.
// With a batch, the commits that date the repository's files are read
// together on the first call.
func (c *FileInfoCache) movedBy(root, commit string) map[string]string {
	if c.lastModified {
		batch := c.batch(root)
		batch.movesOnce.Do(func() {
			commits := map[string]bool{}
			for _, info := range batch.files {
				commits[info.LastCommit] = true
			}
			batch.moves = c.loadMoves(root, commits)
		})
		if moves, known := batch.moves[commit]; known {
			return moves
		}
	}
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
	entry.once.Do(func() { entry.moves = c.loadMoves(root, map[string]bool{commit: true})[commit] })
	return entry.moves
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
