package git

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/testutil"
)

func moveFile(t *testing.T, repo *testutil.Repo, from, to string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(repo.Path(to)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(repo.Path(from), repo.Path(to)); err != nil {
		t.Fatal(err)
	}
}

func day(n int) time.Time { return time.Date(2024, 1, n, 12, 0, 0, 0, time.UTC) }

// contentCaches are the ways a run can look dates up.
func contentCaches() map[string]func() *FileInfoCache {
	return map[string]func() *FileInfoCache{
		"per file":     NewFileInfoCache,
		"batch":        NewFileInfoCacheWithLastModified,
		"review":       func() *FileInfoCache { return NewReviewFileInfoCache(false) },
		"review batch": func() *FileInfoCache { return NewReviewFileInfoCache(true) },
		"none":         func() *FileInfoCache { return nil },
	}
}

func assertContentDates(t *testing.T, repo *testutil.Repo, want map[string]time.Time) {
	t.Helper()
	for name, newCache := range contentCaches() {
		c := newCache()
		for range 2 {
			for path, date := range want {
				info, err := c.ContentLastModified(repo.Path(path))
				if err != nil || info == nil {
					t.Fatalf("%s: %s: %v, %v", name, path, info, err)
				}
				if !info.LastModified.Equal(date) || info.Path != repo.Path(path) {
					t.Errorf("%s: %s dated %s, want %s", name, path, info.LastModified, date)
				}
			}
		}
	}
}

func TestContentLastModifiedPassesOverMoves(t *testing.T) {
	lastModifiedTestEnvironment(t)
	repo := testutil.NewRepo(t)
	repo.Commit(day(1), "add", map[string]string{
		"snippets/moved.mdx": "moved\n", "snippets/chain.mdx": "chain\n", "snippets/edited.mdx": "one\ntwo\nthree\nfour\n",
		"snippets/still.mdx": "still\n", "snippets/[id].mdx": "magic\n",
	})
	repo.Commit(day(2), "edit", map[string]string{"snippets/chain.mdx": "chain edited\n"})
	moveFile(t, repo, "snippets/chain.mdx", "snippets/a/chain.mdx")
	repo.Commit(day(3), "move once", nil)
	moveFile(t, repo, "snippets/moved.mdx", "snippets/a/moved.mdx")
	moveFile(t, repo, "snippets/a/chain.mdx", "snippets/b/link.mdx")
	moveFile(t, repo, "snippets/edited.mdx", "snippets/a/edited.mdx")
	moveFile(t, repo, "snippets/[id].mdx", "snippets/a/[id].mdx")
	repo.Commit(day(4), "move again", map[string]string{"snippets/a/edited.mdx": "one\ntwo\nthree\nfour\nfive\n", "snippets/new.mdx": "new\n"})
	repo.Commit(day(5), "reuse the old path", map[string]string{"snippets/moved.mdx": "another file\n"})

	assertContentDates(t, repo, map[string]time.Time{
		"snippets/a/moved.mdx":  day(1),
		"snippets/b/link.mdx":   day(2),
		"snippets/a/[id].mdx":   day(1),
		"snippets/a/edited.mdx": day(4), // the move also changed its text
		"snippets/new.mdx":      day(4),
		"snippets/still.mdx":    day(1),
		"snippets/moved.mdx":    day(5),
	})
	// The date of the file itself, as opposed to its text, is unchanged.
	info, err := NewFileInfoCache().FileLastModified(repo.Path("snippets/a/moved.mdx"))
	if err != nil || !info.LastModified.Equal(day(4)) {
		t.Errorf("FileLastModified = %+v, %v", info, err)
	}
}

// A deleted line leaves no line behind to date, so the commit, not the newest
// surviving line, must supply the date.
func TestContentLastModifiedKeepsDeletionOnlyEdit(t *testing.T) {
	lastModifiedTestEnvironment(t)
	repo := testutil.NewRepo(t)
	repo.Commit(day(1), "add", map[string]string{"snippets/s.mdx": "one\ntwo\n"})
	repo.Commit(day(2), "delete a line", map[string]string{"snippets/s.mdx": "one\n"})
	moveFile(t, repo, "snippets/s.mdx", "snippets/t.mdx")
	repo.Commit(day(3), "move", nil)
	assertContentDates(t, repo, map[string]time.Time{"snippets/t.mdx": day(2)})
}

func TestContentLastModifiedAcrossMerge(t *testing.T) {
	lastModifiedTestEnvironment(t)
	repo := testutil.NewRepo(t)
	repo.Commit(day(1), "add", map[string]string{"snippets/s.mdx": "one\n", "page.md": "page\n"})
	lastModifiedTestGit(t, repo.Dir, nil, "branch", "-M", "trunk")
	lastModifiedTestGit(t, repo.Dir, nil, "checkout", "-q", "-b", "side")
	moveFile(t, repo, "snippets/s.mdx", "snippets/t.mdx")
	repo.Commit(day(3), "move", nil)
	lastModifiedTestGit(t, repo.Dir, nil, "checkout", "-q", "trunk")
	repo.Commit(day(2), "page", map[string]string{"page.md": "edited\n"})
	lastModifiedTestGit(t, repo.Dir, nil, "merge", "-q", "--no-ff", "-m", "merge", "side")
	assertContentDates(t, repo, map[string]time.Time{"snippets/t.mdx": day(1), "page.md": day(2)})
}

func TestContentLastModifiedWithoutAnswer(t *testing.T) {
	lastModifiedTestEnvironment(t)
	repo := testutil.NewRepo(t)
	repo.Commit(day(1), "add", map[string]string{"snippets/s.mdx": "one\n"})
	moveFile(t, repo, "snippets/s.mdx", "snippets/t.mdx")
	repo.Commit(day(2), "move", nil)
	repo.Write("snippets/uncommitted.mdx", "new\n")
	if info, _ := NewFileInfoCache().ContentLastModified(repo.Path("snippets/uncommitted.mdx")); info != nil {
		t.Errorf("uncommitted file dated %+v", info)
	}
	for _, fault := range []string{"diff-tree", "--literal-pathspecs"} {
		c := NewFileInfoCache()
		c.runGit = func(root, input string, args ...string) ([]byte, error) {
			if args[0] == fault {
				return nil, errors.New("failed")
			}
			t.Fatalf("unexpected command %v", args)
			return nil, nil
		}
		if fault != "diff-tree" {
			hash := lastModifiedTestGit(t, repo.Dir, nil, "rev-parse", "HEAD")
			c.runGit = func(root, input string, args ...string) ([]byte, error) {
				if args[0] == fault {
					return nil, errors.New("failed")
				}
				return []byte(string(hash[:len(hash)-1]) + "\x00:100644 100644 a a R100\x00snippets/s.mdx\x00snippets/t.mdx\x00"), nil
			}
		}
		info, err := c.ContentLastModified(repo.Path("snippets/t.mdx"))
		if err != nil || info == nil || !info.LastModified.Equal(day(2)) {
			t.Errorf("%s failed: %+v, %v, want the date of the move", fault, info, err)
		}
	}
}

func TestLoadMovesRejectsUnexpectedOutput(t *testing.T) {
	const oid = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for _, output := range []string{
		"other\x00", ":100644 100644 a a R100\x00a\x00b\x00", oid + "\x00:100644 100644 a b M\x00a\x00b\x00",
		oid + "\x00:100644 100644 a a R100\x00a\x00", oid + "\x00:100644 100644 a a R100\x00",
	} {
		c := NewFileInfoCache()
		c.runGit = func(string, string, ...string) ([]byte, error) { return []byte(output), nil }
		if moves := c.loadMoves(".", map[string]bool{oid: true}); moves != nil {
			t.Errorf("%q read as %v", output, moves)
		}
	}
}

// Files a run asks about share the commands: the batch reads every commit's
// moves together, and without it each commit is read once.
func TestContentLastModifiedCommandCount(t *testing.T) {
	lastModifiedTestEnvironment(t)
	repo := testutil.NewRepo(t)
	files := map[string]string{"a.mdx": "a\n", "b.mdx": "b\n", "c.mdx": "c\n"}
	repo.Commit(day(1), "add", files)
	repo.Commit(day(2), "edit", map[string]string{"a.mdx": "a edited\n"})
	batch, single := NewFileInfoCacheWithLastModified(), NewFileInfoCache()
	want := map[*FileInfoCache]int{batch: 1, single: 2}
	probe := exec.Command("git", "last-modified", "-r", "-z", "HEAD")
	probe.Dir = repo.Dir
	if probe.Run() != nil {
		delete(want, batch)
	}
	for c, calls := range want {
		counts, mu := observeLastModified(c)
		for range 2 {
			for name := range files {
				if _, err := c.ContentLastModified(repo.Path(name)); err != nil {
					t.Fatal(err)
				}
			}
		}
		mu.Lock()
		if counts["diff-tree"] != calls {
			t.Errorf("diff-tree ran %d times, want %d", counts["diff-tree"], calls)
		}
		mu.Unlock()
	}
}

// One commit can move many snippets. A batch dates them together, however
// many the run asks about, and through a second move too.
func TestContentLastModifiedBatchesMovedFiles(t *testing.T) {
	lastModifiedTestEnvironment(t)
	repo := testutil.NewRepo(t)
	probe := exec.Command("git", "last-modified", "-r", "-z", "HEAD")
	const count = 12
	// Every snippet has a last edit of its own.
	want := map[string]time.Time{"c/s0.mdx": day(2)}
	for i := range count {
		when := day(1).Add(time.Duration(i) * time.Minute)
		repo.Commit(when, "add", map[string]string{fmt.Sprintf("a/s%d.mdx", i): fmt.Sprintf("snippet %d\n", i)})
		if i > 0 {
			want[fmt.Sprintf("c/s%d.mdx", i)] = when
		}
	}
	repo.Commit(day(2), "edit", map[string]string{"a/s0.mdx": "snippet 0, edited\n"})
	moveFile(t, repo, "a", "b")
	repo.Commit(day(3), "move", nil)
	moveFile(t, repo, "b", "c")
	repo.Commit(day(4), "move again", nil)
	assertContentDates(t, repo, want)

	if probe.Dir = repo.Dir; probe.Run() != nil {
		t.Skip("this Git has no batch lookup")
	}
	c := NewFileInfoCacheWithLastModified()
	counts, mu := observeLastModified(c)
	for path := range want {
		if _, err := c.ContentLastModified(repo.Path(path)); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	total := 0
	for _, n := range counts {
		total += n
	}
	if total > 16 {
		t.Errorf("%d commands for %d snippets in two moves: %v", total, count, counts)
	}
}

// macOS file systems keep the decomposed name a program wrote, while Git
// records the composed one.
func TestContentLastModifiedDecomposedName(t *testing.T) {
	lastModifiedTestEnvironment(t)
	repo := testutil.NewRepo(t)
	const name = "e\u0301.mdx"
	repo.Commit(day(1), "add", map[string]string{"a/" + name: "accent\n"})
	moveFile(t, repo, "a/"+name, "b/"+name)
	repo.Commit(day(2), "move", nil)
	assertContentDates(t, repo, map[string]time.Time{"b/" + name: day(1)})
}

// More paths than one command line can hold are dated all the same. Each one is
// short enough for Git on Windows, which stops at 260 characters by default.
func TestContentLastModifiedManyLongPaths(t *testing.T) {
	lastModifiedTestEnvironment(t)
	repo := testutil.NewRepo(t)
	files, want, size := map[string]string{}, map[string]time.Time{}, 0
	for i := 0; size <= maxPathArguments; i++ {
		name := fmt.Sprintf("%s/s%d.mdx", strings.Repeat("d", 60), i)
		files["a/"+name] = fmt.Sprintf("snippet %d\n", i)
		want["b/"+name] = day(1)
		size += len(name)
	}
	repo.Commit(day(1), "add", files)
	moveFile(t, repo, "a", "b")
	repo.Commit(day(2), "move", nil)
	c := NewFileInfoCacheWithLastModified()
	for path, date := range want {
		if info, err := c.ContentLastModified(repo.Path(path)); err != nil || !info.LastModified.Equal(date) {
			t.Fatalf("%s: %+v, %v", path, info, err)
		}
	}
}
