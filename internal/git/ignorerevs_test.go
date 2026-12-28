package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/noemaforge/rustydocs/internal/testutil"
)

// The list of commits to pass over gives every Git the same dates, and one
// that cannot be used costs no page its dates.
func TestBlameReadsIgnoreRevsWithEveryGit(t *testing.T) {
	lastModifiedTestEnvironment(t)
	repo := testutil.NewRepo(t)
	const page = "docs/guides/a.md"
	repo.Commit(day(1), "add", map[string]string{page: "# A\n\ntext\n"})
	repo.Commit(day(2), "reformat", map[string]string{page: "# A\n\n  text\n"})
	reformat := strings.TrimSpace(string(lastModifiedTestGit(t, repo.Dir, nil, "rev-parse", "HEAD")))
	mine := filepath.ToSlash(filepath.Join(t.TempDir(), "mine"))
	if err := os.WriteFile(filepath.FromSlash(mine), []byte(reformat+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	list := repo.Path(IgnoreRevsFile)

	// Git before 2.98 reads the configured lists before it forgets them.
	probe := exec.Command("git", "-c", "blame.ignoreRevsFile=missing", "blame", "--ignore-revs-file=", page)
	probe.Dir = repo.Dir
	readsFirst := probe.Run() != nil

	for _, test := range []struct {
		name, content string
		config        []string
		want          int  // day the text is dated to
		unusable      bool // the list counts as empty
		configuredBad bool // blame fails with a Git that reads it first
	}{
		{name: "no list", want: 2},
		{name: "listed", content: reformat + "\n", want: 1},
		{name: "listed with comments", content: "# style\n\n" + strings.ToUpper(reformat) + " # why\r\n", want: 1},
		{name: "listed and named", content: reformat + "\n", config: []string{IgnoreRevsFile}, want: 1},
		{name: "turned off", content: reformat + "\n", config: []string{""}, want: 2},
		{name: "turned off and named again", content: reformat + "\n", config: []string{"", IgnoreRevsFile}, want: 1},
		{name: "named and turned off", content: reformat + "\n", config: []string{IgnoreRevsFile, ""}, want: 2},
		{name: "empty", content: "\n", want: 2},
		{name: "malformed", content: "not a commit\n", want: 2, unusable: true},
		{name: "abbreviated", content: reformat[:12] + "\n", want: 2, unusable: true},
		{name: "named and turned off, beside another list", content: reformat + "\n", config: []string{IgnoreRevsFile, "", mine}, want: 1},
		{name: "another list turned off", config: []string{mine, ""}, want: 2},
		{name: "hashes of another length", content: strings.Repeat(reformat, 2)[:64] + "\n", want: 2, unusable: true},
		{name: "malformed and turned off", content: "not a commit\n", config: []string{""}, want: 2},
		{name: "malformed beside another list", content: "not a commit\n", config: []string{mine}, want: 1, unusable: true},
		{name: "malformed and named", content: "not a commit\n", config: []string{IgnoreRevsFile, mine}, want: 1, unusable: true, configuredBad: true},
		{name: "malformed and spelled another way", content: "not a commit\n", config: []string{"./" + IgnoreRevsFile}, want: 2, unusable: true, configuredBad: true},
		{name: "malformed and named in full", content: "not a commit\n", config: []string{filepath.ToSlash(list)}, want: 2, unusable: true, configuredBad: true},
		{name: "turned off and spelled another way", content: reformat + "\n", config: []string{"", "./" + IgnoreRevsFile}, want: 1},
		{name: "missing and named", config: []string{IgnoreRevsFile}, want: 2, configuredBad: true},
		{name: "another list", config: []string{mine}, want: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := os.RemoveAll(list); err != nil {
				t.Fatal(err)
			}
			if test.content != "" {
				repo.Write(IgnoreRevsFile, test.content)
			}
			for _, value := range test.config {
				lastModifiedTestGit(t, repo.Dir, nil, "config", "--add", "blame.ignoreRevsFile", value)
			}
			if len(test.config) > 0 {
				defer lastModifiedTestGit(t, repo.Dir, nil, "config", "--unset-all", "blame.ignoreRevsFile")
			}
			cache := NewFileInfoCache()
			for _, blame := range []func(string) ([]LineInfo, error){cache.BlameInfo, GetBlameInfo} {
				lines, err := blame(repo.Path(page))
				if test.configuredBad && readsFirst {
					if err == nil {
						t.Error("blame read past a bad list the configuration names")
					}
					continue
				}
				if err != nil || len(lines) != 3 {
					t.Fatalf("blame: %v, %v", lines, err)
				}
				if got := lines[2].Timestamp.UTC().Day(); got != test.want {
					t.Errorf("text dated day %d, want %d", got, test.want)
				}
			}
			var want []string
			if test.unusable {
				want = []string{list}
			}
			if got := cache.UnusableIgnoreRevs(); !reflect.DeepEqual(got, want) {
				t.Errorf("unusable %q, want %q", got, want)
			}
		})
	}
	if got := (*FileInfoCache)(nil).UnusableIgnoreRevs(); got != nil {
		t.Errorf("nil cache reports %q", got)
	}
}

// Git does not follow a symlink to the list by itself, and neither a symlink
// nor a directory in its place stops blame.
func TestBlamePassesByIgnoreRevsThatIsNoFile(t *testing.T) {
	lastModifiedTestEnvironment(t)
	repo := testutil.NewRepo(t)
	repo.Commit(day(1), "add", map[string]string{"a.md": "text\n"})
	repo.Commit(day(2), "reformat", map[string]string{"a.md": "  text\n"})
	repo.Write("listed", string(lastModifiedTestGit(t, repo.Dir, nil, "rev-parse", "HEAD")))
	check := func(name string) {
		t.Helper()
		cache := NewFileInfoCache()
		lines, err := cache.BlameInfo(repo.Path("a.md"))
		if err != nil || len(lines) != 1 || lines[0].Timestamp.UTC().Day() != 2 || cache.UnusableIgnoreRevs() != nil {
			t.Errorf("%s: %+v, %v, unusable %q", name, lines, err, cache.UnusableIgnoreRevs())
		}
	}
	repo.Write(IgnoreRevsFile+"/x", "x\n")
	check("directory")
	if err := os.RemoveAll(repo.Path(IgnoreRevsFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("listed", repo.Path(IgnoreRevsFile)); err != nil {
		t.Skip(err)
	}
	check("symlink")
}

// Object names are longer in a SHA-256 repository.
func TestBlameReadsIgnoreRevsOfSHA256(t *testing.T) {
	lastModifiedTestEnvironment(t)
	t.Setenv("GIT_DEFAULT_HASH", "sha256")
	repo := testutil.NewRepo(t)
	repo.Commit(day(1), "add", map[string]string{"a.md": "text\n"})
	repo.Commit(day(2), "reformat", map[string]string{"a.md": "  text\n"})
	reformat := string(lastModifiedTestGit(t, repo.Dir, nil, "rev-parse", "HEAD"))
	if len(reformat) != 65 {
		t.Skip("this Git has no SHA-256 repositories")
	}
	for list, want := range map[string]int{reformat: 1, reformat[:40]: 2} {
		repo.Write(IgnoreRevsFile, list)
		cache := NewFileInfoCache()
		lines, err := cache.BlameInfo(repo.Path("a.md"))
		if err != nil || len(lines) != 1 || lines[0].Timestamp.UTC().Day() != want || (cache.UnusableIgnoreRevs() == nil) != (want == 1) {
			t.Errorf("%q: %+v, %v, unusable %q", list, lines, err, cache.UnusableIgnoreRevs())
		}
	}
}

// A review uses the lists a scan of the checkout does, except that the change
// under review cannot supply, edit or remove one.
func TestReviewUsesTheCheckoutsIgnoreRevs(t *testing.T) {
	lastModifiedTestEnvironment(t)
	repo := testutil.NewRepo(t)
	repo.Commit(day(1), "add", map[string]string{"a.md": "text\n"})
	repo.Commit(day(2), "reformat", map[string]string{"a.md": "  text\n"})
	reformat := string(lastModifiedTestGit(t, repo.Dir, nil, "rev-parse", "HEAD"))
	repo.Commit(day(3), "list it", map[string]string{"listed.txt": reformat, "removed.txt": reformat, "added.txt": "\n", "docs/b.md": "b\n", "cfg/revs": reformat, "own/revs": reformat})
	if err := os.Remove(repo.Path("removed.txt")); err != nil {
		t.Fatal(err)
	}
	// A directory becomes a link, to one with another list or in the tree.
	elsewhere := t.TempDir()
	if err := os.WriteFile(filepath.Join(elsewhere, "revs"), []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for dir, target := range map[string]string{"cfg": elsewhere, "own": "docs"} {
		if err := os.Symlink(target, repo.Path("link")); err != nil {
			break // not permitted, and the cases below hold without
		}
		if err := os.RemoveAll(repo.Path(dir)); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(repo.Path("link"), repo.Path(dir)); err != nil {
			t.Fatal(err)
		}
	}
	repo.Commit(day(4), "supply lists", map[string]string{"listed.txt": "junk\n", "added.txt": reformat, "docs/revs": "\n", IgnoreRevsFile: reformat})

	// The checkout is also reached through a symlink.
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(repo.Dir, alias); err != nil {
		alias = repo.Dir
	}
	outer := t.TempDir()
	for name, content := range map[string]string{"mine": reformat, "junk": "junk\n"} {
		if err := os.WriteFile(filepath.Join(outer, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	physical, err := filepath.EvalSymlinks(outer)
	if err != nil {
		t.Fatal(err)
	}
	climb, err := filepath.Rel(repo.Dir, filepath.Join(physical, "mine"))
	if err != nil {
		t.Fatal(err)
	}
	mine, junk := filepath.ToSlash(filepath.Join(outer, "mine")), filepath.ToSlash(filepath.Join(outer, "junk"))
	aliased := func(name string) string { return filepath.ToSlash(filepath.Join(alias, name)) }

	// Git before 2.98 reads the configured lists before it forgets them, and
	// so fails on a bad one whatever the options say.
	probe := exec.Command("git", "-c", "blame.ignoreRevsFile=missing", "blame", "--ignore-revs-file=", "a.md")
	probe.Dir = repo.Dir
	readsFirst := probe.Run() != nil

	for _, test := range []struct {
		name                string
		global, local, envs []string
		want                int
		unusable            []string
		bad                 bool // in a snapshot, for a Git that reads it first
	}{
		{name: "relative, edited", global: []string{"listed.txt"}, want: 1, bad: true},
		{name: "relative, from the environment", envs: []string{"added.txt"}, want: 2},
		{name: "in the checkout, edited", global: []string{aliased("listed.txt")}, want: 1, bad: true},
		{name: "in the checkout, supplied", global: []string{aliased("added.txt")}, want: 2},
		{name: "in the checkout, removed", global: []string{aliased("removed.txt")}, want: 1, bad: true},
		{name: "optional, removed", global: []string{":(optional)removed.txt"}, want: 1, bad: true},
		{name: "optional, removed, in full", global: []string{":(optional)" + aliased("removed.txt")}, want: 1, bad: true},
		{name: "optional, turned off", global: []string{":(optional)removed.txt"}, local: []string{""}, want: 2},
		{name: "optional, never there", global: []string{":(optional)none.txt"}, want: 2},
		{name: "in a directory that became a link", global: []string{"cfg/revs"}, want: 1, bad: true},
		{name: "in a directory that became a link in the tree", global: []string{"own/revs"}, want: 1, bad: true},
		{name: "in a directory that became a link, in full", global: []string{aliased("cfg/revs")}, want: 1, bad: true},
		{name: "in the checkout, from the environment", envs: []string{aliased("added.txt")}, want: 2},
		{name: "the checkout's own", global: []string{aliased(IgnoreRevsFile)}, want: 2},
		{name: "the user's", global: []string{mine}, want: 1},
		{name: "beside the checkout", local: []string{filepath.ToSlash(climb)}, want: 1},
		{name: "named by the checkout", local: []string{mine}, want: 1},
		{name: "turned off by the checkout", global: []string{mine}, local: []string{""}, want: 2},
		{name: "missing", local: []string{mine + "-gone"}, want: 2, unusable: []string{mine + "-gone"}},
		{name: "malformed", local: []string{junk, mine}, want: 1, unusable: []string{junk}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "config"))
			for scope, values := range map[string][]string{"--global": test.global, "--local": test.local} {
				for _, value := range values {
					lastModifiedTestGit(t, repo.Dir, nil, "config", scope, "--add", "blame.ignoreRevsFile", value)
				}
			}
			if len(test.local) > 0 {
				defer lastModifiedTestGit(t, repo.Dir, nil, "config", "--local", "--unset-all", "blame.ignoreRevsFile")
			}
			for _, value := range test.envs {
				t.Setenv("GIT_CONFIG_COUNT", "1")
				t.Setenv("GIT_CONFIG_KEY_0", "blame.ignoreRevsFile")
				t.Setenv("GIT_CONFIG_VALUE_0", value)
			}
			r, err := PrepareReview(repo.Path("docs"), "HEAD^", "HEAD")
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			before, err := r.PrepareBefore()
			if err != nil {
				t.Fatal(err)
			}
			defer before.Close()
			if !reflect.DeepEqual(r.UnusableIgnoreRevs, test.unusable) {
				t.Errorf("unusable %q, want %q", r.UnusableIgnoreRevs, test.unusable)
			}
			for _, snapshot := range []*Review{r, before} {
				lines, err := NewFileInfoCache().ReviewBlameInfo(filepath.Join(snapshot.Root, "a.md"))
				if err != nil && test.bad && readsFirst {
					continue
				}
				if err != nil || len(lines) != 1 || lines[0].Timestamp.UTC().Day() != test.want {
					t.Errorf("%+v, %v, want day %d", lines, err, test.want)
				}
			}
		})
	}
}

// Each repository in a tree has its own list.
func TestBlameReadsEachRepositorysIgnoreRevs(t *testing.T) {
	lastModifiedTestEnvironment(t)
	cache := NewFileInfoCache()
	for _, listed := range []bool{true, false} {
		repo := testutil.NewRepo(t)
		repo.Commit(day(1), "add", map[string]string{"a.md": "text\n"})
		repo.Commit(day(2), "reformat", map[string]string{"a.md": "  text\n"})
		want := 2
		if listed {
			repo.Write(IgnoreRevsFile, string(lastModifiedTestGit(t, repo.Dir, nil, "rev-parse", "HEAD")))
			want = 1
		}
		lines, err := cache.BlameInfo(repo.Path("a.md"))
		if err != nil || len(lines) != 1 || lines[0].Timestamp.UTC().Day() != want {
			t.Errorf("listed %v: %+v, %v", listed, lines, err)
		}
	}
}

// The checkout can turn the list off, and a review follows it.
func TestReviewFollowsIgnoreRevsTurnedOff(t *testing.T) {
	lastModifiedTestEnvironment(t)
	repo := testutil.NewRepo(t)
	repo.Commit(day(1), "add", map[string]string{"a.md": "text\n"})
	repo.Commit(day(2), "reformat", map[string]string{"a.md": "  text\n"})
	repo.Commit(day(3), "list it", map[string]string{IgnoreRevsFile: string(lastModifiedTestGit(t, repo.Dir, nil, "rev-parse", "HEAD"))})
	repo.Commit(day(4), "change", map[string]string{"b.md": "b\n"})
	for _, off := range []bool{false, true} {
		want := 1
		if off {
			lastModifiedTestGit(t, repo.Dir, nil, "config", "blame.ignoreRevsFile", "")
			want = 2
		}
		r, err := PrepareReview(repo.Dir, "HEAD^", "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		lines, err := NewFileInfoCache().ReviewBlameInfo(filepath.Join(r.Root, "a.md"))
		if err != nil || len(lines) != 1 || lines[0].Timestamp.UTC().Day() != want || r.UnusableIgnoreRevs != nil {
			t.Errorf("off %v: %+v, %v, unusable %v", off, lines, err, r.UnusableIgnoreRevs)
		}
		r.Close()
	}
}

// A hook the user's configuration defines must not run in a snapshot, where
// the change under review supplies the file a relative command names.
func TestReviewRunsNoConfiguredHook(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	lastModifiedTestEnvironment(t)
	repo := testutil.NewRepo(t)
	marker := filepath.Join(t.TempDir(), "ran")
	repo.Commit(day(1), "add", map[string]string{"a.md": "# A\n"})
	repo.Write("hook.sh", "#!/bin/sh\ntouch '"+marker+"'\n")
	if err := os.Chmod(repo.Path("hook.sh"), 0o700); err != nil {
		t.Fatal(err)
	}
	repo.Commit(day(2), "supply the hook", map[string]string{"a.md": "# B\n"})
	config := filepath.Join(t.TempDir(), "config")
	const hooks = "[hook \"lint\"]\n\tevent = post-index-change\n\tcommand = ./hook.sh\n" +
		"[hook \"odd = na.me\"]\n\tevent = post-index-change\n\tcommand = ./hook.sh\n" +
		"[hook \"caf\xe9\"]\n\tevent = post-index-change\n\tcommand = ./hook.sh\n" +
		"[hook \"refs\"]\n\tevent = reference-transaction\n\tcommand = ./hook.sh\n"
	// This one shows up only in a repository below the temporary directory.
	temp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, temp)
	}
	const late = "[hook \"late\"]\n\tevent = post-index-change\n\tcommand = ./hook.sh\n"
	include := "[includeIf \"gitdir:" + temp + "/\"]\n\tpath = late\n"
	for name, content := range map[string]string{config: hooks + include, filepath.Join(filepath.Dir(config), "late"): late} {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", config)

	lastModifiedTestGit(t, repo.Dir, nil, "read-tree", "HEAD")
	if _, err := os.Stat(marker); err != nil {
		t.Skip("this Git runs no configured hooks")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	r, err := PrepareReview(repo.Dir, "HEAD^", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	before, err := r.PrepareBefore()
	if err != nil {
		t.Fatal(err)
	}
	defer before.Close()
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("the hook ran in a snapshot (%v)", err)
	}
	if len(r.hooksOff) != 5 || len(before.hooksOff) != 5 {
		t.Errorf("hooks turned off by name: %q, %q", r.hooksOff, before.hooksOff)
	}
}

// Every command turns the events off, with a Git that has a switch for them.
func TestCommandRunsNoConfiguredHook(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	lastModifiedTestEnvironment(t)
	repo := testutil.NewRepo(t)
	marker := filepath.Join(t.TempDir(), "ran")
	repo.Commit(day(1), "add", map[string]string{"a.md": "# A\n"})
	for event, args := range map[string][]string{
		"post-index-change":     {"read-tree", "HEAD"},
		"reference-transaction": {"update-ref", "refs/heads/other", "HEAD"},
	} {
		lastModifiedTestGit(t, repo.Dir, nil, "config", "hook.mark.event", event)
		lastModifiedTestGit(t, repo.Dir, nil, "config", "hook.mark.command", "touch '"+marker+"'")
		ran := func(run func()) bool {
			t.Helper()
			run()
			lastModifiedTestGit(t, repo.Dir, nil, "-c", "hook.mark.enabled=false", "update-ref", "-d", "refs/heads/other")
			_, err := os.Stat(marker)
			_ = os.Remove(marker)
			return err == nil
		}
		if !ran(func() { lastModifiedTestGit(t, repo.Dir, nil, args...) }) {
			t.Skip("this Git runs no configured hooks")
		}
		if ran(func() {
			lastModifiedTestGit(t, repo.Dir, nil, append([]string{"-c", "hook." + event + ".enabled=false"}, args...)...)
		}) {
			t.Skip("this Git has no switch for an event")
		}
		if ran(func() {
			if out, err := Command(repo.Dir, args...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}) {
			t.Errorf("%s: the hook ran", event)
		}
	}
}
