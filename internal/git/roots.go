package git

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// repositoryRoots answers which repository owns a directory, for one run. Git
// is asked once per repository rather than once per directory: its own search
// walks up from the directory it starts in, so a directory holding nothing
// that could stop the search has its parent's answer, a failure included. The
// zero value is ready to use and safe for concurrent use.
type repositoryRoots struct {
	mu   sync.Mutex
	dirs map[string]*repositoryRoot
	// ask is the query Git answers. Nil means askGitRoot; tests set it to
	// count the questions, before the value is shared.
	ask func(dir string) (string, error)
}

type repositoryRoot struct {
	once sync.Once
	root string
	err  error
}

// GitRoot returns the root of the repository that owns path, the same answer
// as GetGitRootForPath, remembered for the run. A nil cache asks Git.
func (c *FileInfoCache) GitRoot(path string) (string, error) {
	if c == nil {
		return GetGitRootForPath(path)
	}
	// Git resolves the directory it starts in, so the physical directory is
	// the one whose parents it searches.
	return c.roots.of(normaliseCachePath(filepath.Dir(path)))
}

func (r *repositoryRoots) of(dir string) (string, error) {
	r.mu.Lock()
	if r.dirs == nil {
		r.dirs = make(map[string]*repositoryRoot)
	}
	entry := r.dirs[dir]
	if entry == nil {
		entry = &repositoryRoot{}
		r.dirs[dir] = entry
	}
	r.mu.Unlock()
	// A nested call is always for the parent directory, so concurrent
	// callers wait for one another in one direction only.
	entry.once.Do(func() {
		if parent := filepath.Dir(dir); parent != dir && searchContinuesAbove(dir, parent) {
			entry.root, entry.err = r.of(parent)
			return
		}
		ask := r.ask
		if ask == nil {
			ask = askGitRoot
		}
		entry.root, entry.err = ask(dir)
	})
	return entry.root, entry.err
}

// searchContinuesAbove reports whether Git, started in dir, would find no
// repository there and go on to parent. Whenever that is not certain it
// reports false and Git is asked.
func searchContinuesAbove(dir, parent string) bool {
	// These settings make the answer depend on the directory Git starts in.
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_CEILING_DIRECTORIES"} {
		if os.Getenv(name) != "" {
			return false
		}
	}
	// A directory is a repository through its .git entry, or, for the bare
	// layout, by holding HEAD beside objects and refs.
	for _, name := range []string{".git", "HEAD"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	// The search stops where a file system ends. A missing directory is an
	// error Git reports.
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	parentInfo, err := os.Stat(parent)
	return err == nil && sameFileSystem(info, parentInfo)
}

// askGitRoot has Git name the root of the repository dir is in. The path is
// everything before the final newline: a directory name may end in a space.
func askGitRoot(dir string) (string, error) {
	output, err := Command(dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(string(output), "\n"), nil
}
