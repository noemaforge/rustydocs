package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/testutil"
)

// plantRepositoryLayout writes a directory laid out as a repository whose
// configuration names a program, and returns the file that program creates.
func plantRepositoryLayout(t *testing.T, repo *testutil.Repo, dir string) string {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "ran")
	repo.Write(dir+"/HEAD", "ref: refs/heads/main\n")
	repo.Write(dir+"/objects/keep", "")
	repo.Write(dir+"/refs/keep", "")
	repo.Write(dir+"/config", "[core]\n\trepositoryformatversion = 0\n\tbare = false\n\tworktree = .\n\tfsmonitor = \"touch '"+marker+"'; false\"\n")
	return marker
}

func TestCommandRefusesRepositoryInsideTheContent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the planted program is a shell command")
	}
	repo := testutil.NewRepo(t)
	repo.Commit(time.Now(), "docs", map[string]string{"docs/a.md": "# A\n", "docs/planted/b.md": "# B\n"})
	marker := plantRepositoryLayout(t, repo, "docs/planted")
	dir := repo.Path("docs/planted")

	plain := exec.Command("git", "status", "--porcelain")
	plain.Dir = dir
	_ = plain.Run()
	if _, err := os.Stat(marker); err != nil {
		t.Skip("this Git does not run the planted program")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"status", "--porcelain"}, {"check-ignore", "b.md"}, {"rev-parse", "--show-toplevel"}, {"blame", "b.md"}, {"log", "-1"},
	} {
		if out, err := Command(dir, args...).CombinedOutput(); err == nil {
			t.Errorf("git %s accepted the planted repository: %s", args[0], out)
		}
	}
	if _, err := NewFileInfoCache().GitRoot(filepath.Join(dir, "b.md")); err == nil {
		t.Error("the planted repository was reported as a root")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("the planted program ran (%v)", err)
	}
}

// A linked worktree of a bare repository is found through its .git file and
// must keep working.
func TestCommandReadsLinkedWorktreeOfBareRepository(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.Commit(time.Now(), "docs", map[string]string{"docs/a.md": "# A\n"})
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bare, tree := filepath.Join(dir, "bare.git"), filepath.Join(dir, "tree")
	lastModifiedTestGit(t, dir, nil, "clone", "-q", "--bare", repo.Dir, bare)
	lastModifiedTestGit(t, bare, nil, "worktree", "add", "-q", tree)
	page := filepath.Join(tree, "docs", "a.md")
	root, err := NewFileInfoCache().GitRoot(page)
	if err != nil || filepath.FromSlash(root) != tree {
		t.Fatalf("root %q, %v, want %q", root, err, tree)
	}
	if lines, err := GetBlameInfo(page); err != nil || len(lines) != 1 {
		t.Fatalf("blame: %v, %v", lines, err)
	}
}

// Every Git process must start from Command, so none reads content without
// its settings.
func TestGitProcessesStartFromCommand(t *testing.T) {
	starts := regexp.MustCompile(`exec\.(Command|CommandContext)\(|exec\.Cmd\{`)
	for _, dir := range []string{"../../cmd", "../../internal"} {
		err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() || filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
				return err
			}
			slash := filepath.ToSlash(path)
			if strings.HasSuffix(slash, "internal/git/command.go") || strings.Contains(slash, "internal/testutil/") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err == nil && starts.Match(data) {
				t.Errorf("%s starts a process without git.Command", slash)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// A file name is never a pattern, and a page is blamed as it is written.
func TestPathsAreLiteral(t *testing.T) {
	lastModifiedTestEnvironment(t)
	repo := testutil.NewRepo(t)
	repo.Commit(day(1), "add", map[string]string{"[id].md": "# A\n\ntext\n", ".gitattributes": "*.md diff=short\n"})
	repo.Commit(day(2), "add another", map[string]string{"i.md": "# B\n"})
	lastModifiedTestGit(t, repo.Dir, nil, "config", "diff.short.textconv", "head -n 1")
	path := repo.Path("[id].md")
	if info, err := GetFileLastModified(path); err != nil || info == nil || !info.LastModified.Equal(day(1)) {
		t.Errorf("last modified %+v, %v", info, err)
	}
	if lines, err := GetBlameInfo(path); err != nil || len(lines) != 3 {
		t.Errorf("blame returned %d lines, %v", len(lines), err)
	}
}
