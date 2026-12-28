package git

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/testutil"
)

// countRootQuestions makes the cache record each directory Git is asked about.
func countRootQuestions(c *FileInfoCache) func() []string {
	var mu sync.Mutex
	var asked []string
	c.roots.ask = func(dir string) (string, error) {
		mu.Lock()
		asked = append(asked, dir)
		mu.Unlock()
		return askGitRoot(dir)
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return asked
	}
}

// assertRootsMatchGit compares the cached answer for a file in each directory
// with the one Git gives when it is started there.
func assertRootsMatchGit(t *testing.T, c *FileInfoCache, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		want, wantErr := askGitRoot(dir)
		got, err := c.GitRoot(filepath.Join(dir, "page.md"))
		if got != want || (err == nil) != (wantErr == nil) {
			t.Errorf("%s: root %q (%v), Git says %q (%v)", dir, got, err, want, wantErr)
		}
	}
}

func TestGitRootAsksOncePerRepository(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.Commit(time.Now(), "docs", map[string]string{
		"docs/a/deep/page.md": "a\n", "docs/b/page.md": "b\n", "docs/nested/sub/page.md": "n\n", "other/HEAD": "not a repository\n",
	})
	lastModifiedTestGit(t, repo.Path("docs/nested"), nil, "init", "-q")
	c := NewFileInfoCache()
	asked := countRootQuestions(c)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			assertRootsMatchGit(t, c, repo.Path("docs/a/deep"), repo.Path("docs/a"), repo.Path("docs/b"), repo.Path("docs"),
				repo.Dir, repo.Path("docs/nested/sub"), repo.Path("docs/nested"), repo.Path("other"), repo.Path("docs/missing"))
		})
	}
	wg.Wait()
	// The repository, the nested one, the directory holding a HEAD file and
	// the missing directory, which Git cannot start in.
	if got := asked(); len(got) != 4 {
		t.Errorf("asked Git %d times: %v", len(got), got)
	}
}

func TestGitRootRemembersTreeWithoutRepository(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a/b", "c"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := askGitRoot(dir); err == nil {
		t.Skip("the temporary directory is inside a repository")
	}
	c := NewFileInfoCache()
	asked := countRootQuestions(c)
	for range 2 {
		assertRootsMatchGit(t, c, filepath.Join(dir, "a", "b"), filepath.Join(dir, "a"), filepath.Join(dir, "c"), dir)
	}
	// One question at the top of the file system the directory is on.
	if got := asked(); len(got) != 1 {
		t.Errorf("asked Git %d times: %v", len(got), got)
	}
}

func TestGitRootThroughSubmoduleSymlinkAndEnvironment(t *testing.T) {
	inner := testutil.NewRepo(t)
	inner.Commit(time.Now(), "inner", map[string]string{"guide/page.md": "inner\n"})
	repo := testutil.NewRepo(t)
	spaced := "space "
	if runtime.GOOS == "windows" {
		spaced = " space" // no name ends in a space there
	}
	repo.Commit(time.Now(), "docs", map[string]string{"docs/page.md": "outer\n", spaced + "/docs/page.md": "s\n"})
	lastModifiedTestGit(t, repo.Dir, nil, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", inner.Dir, "docs/sub")
	link := repo.Path("docs/link")
	if err := os.Symlink(filepath.Join(inner.Dir, "guide"), link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	lastModifiedTestGit(t, repo.Path(spaced), nil, "init", "-q")
	dirs := []string{repo.Path("docs"), repo.Path("docs/sub/guide"), link, repo.Path(spaced + "/docs"), repo.Path(spaced)}
	assertRootsMatchGit(t, NewFileInfoCache(), dirs...)

	// Git does not search the ceiling directory, so the answer for a
	// directory below it is not its parent's.
	t.Setenv("GIT_CEILING_DIRECTORIES", repo.Dir)
	assertRootsMatchGit(t, NewFileInfoCache(), append(dirs, repo.Dir)...)
}
