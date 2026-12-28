package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/testutil"
)

func TestReviewSnapshotAndRanges(t *testing.T) {
	repo := testutil.NewRepo(t)
	old := "# Same\n" + strings.Repeat("context\n", 12) + "end\n"
	name := "old page.md"
	if runtime.GOOS != "windows" {
		name = "old\tpage\n[1].md"
	}
	repo.Commit(time.Now(), "base", map[string]string{
		name: old, "remove.md": "gone", "less.md": "keep\ndelete\nlast\n", "empty.md": "old\n",
	})
	if err := os.Remove(repo.Path(name)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(repo.Path("remove.md")); err != nil {
		t.Fatal(err)
	}
	repo.Commit(time.Now(), "head", map[string]string{
		"renamed page.md": strings.Replace(old, "end\n", "++ plus\nextra", 1),
		"less.md":         "keep\nlast\n", "empty.md": "", "new.md": "# New\nbody", "blank.md": "",
	})
	repo.Write("new.md", "local dirty copy")
	r, err := PrepareReview(repo.Dir, "HEAD~1", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.PopulateRanges(); err != nil {
		t.Fatal(err)
	}
	want := []ReviewFile{
		{Path: "blank.md", Status: "added"},
		{Path: "empty.md", Status: "modified", RemovedLines: []LineRange{{1, 1}}, RemovalAnchors: []int{0}, RemovalRuns: []LineRange{{1, 1}}},
		{Path: "less.md", Status: "modified", HunkLines: []LineRange{{1, 2}}, RemovedLines: []LineRange{{2, 2}}, RemovalAnchors: []int{1}, RemovalRuns: []LineRange{{2, 2}}},
		{Path: "new.md", Status: "added", HunkLines: []LineRange{{1, 2}}, ChangedLines: []LineRange{{1, 2}}},
		{Path: "remove.md", Status: "deleted"},
		{Path: "renamed page.md", OldPath: name, Status: "renamed", HunkLines: []LineRange{{11, 15}}, ChangedLines: []LineRange{{14, 15}}, RemovedLines: []LineRange{{14, 14}}},
	}
	contents := map[string][2]string{"less.md": {"keep\ndelete\nlast\n", "keep\nlast\n"}, "new.md": {"", "# New\nbody"}, "remove.md": {"gone", ""}}
	for i := range r.Files {
		expected, ok := contents[r.Files[i].Path]
		if !ok {
			continue
		}
		base, err := r.BaseContent(&r.Files[i])
		if err != nil {
			t.Fatal(err)
		}
		head, err := r.HeadContent(&r.Files[i])
		if err != nil || string(base) != expected[0] || string(head) != expected[1] || (r.Files[i].Status == "added") != (base == nil) {
			t.Errorf("%s contents: %q %q %v", r.Files[i].Path, base, head, err)
		}
	}
	badBase := ReviewFile{Status: "modified", oldBlob: "bad"}
	if _, err := r.BaseContent(&badBase); err == nil {
		t.Error("read merge-base blob \"bad\"")
	}
	badHead := ReviewFile{Status: "modified", oldBlob: r.Files[1].oldBlob, newBlob: "bad"}
	if _, err := r.HeadContent(&badHead); err == nil {
		t.Error("read head blob \"bad\"")
	}
	for i := range r.Files {
		r.Files[i].oldBlob, r.Files[i].newBlob = "", ""
	}
	if !reflect.DeepEqual(r.Files, want) {
		t.Fatalf("files: %+v, want %+v", r.Files, want)
	}
	for dir, expected := range map[string]string{r.Root: "# New\nbody", repo.Dir: "local dirty copy"} {
		data, err := os.ReadFile(filepath.Join(dir, "new.md"))
		if err != nil || string(data) != expected {
			t.Fatalf("%s: %q, %v", dir, data, err)
		}
	}
	r.Close()
	if _, err := os.Stat(r.Root); !os.IsNotExist(err) {
		t.Fatalf("snapshot still exists: %v", err)
	}
}

func TestReviewOmitsSymlinks(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.Commit(time.Now(), "base", map[string]string{"a.md": "base"})
	if err := os.Symlink(repo.Path("a.md"), repo.Path("link.md")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	repo.Commit(time.Now(), "add symlink", nil)
	r, err := PrepareReview(repo.Dir, "HEAD^", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := os.Lstat(filepath.Join(r.Root, "link.md")); !os.IsNotExist(err) || len(r.Files) != 0 {
		t.Fatalf("symlink in review: %+v, %v", r.Files, err)
	}
}

func TestReviewHistoryErrors(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.Commit(time.Now(), "base", map[string]string{"a.md": "base"})
	repo.Commit(time.Now(), "head", map[string]string{"a.md": "head"})
	shallow := filepath.Join(t.TempDir(), "shallow")
	if data, err := exec.Command("git", "clone", "--no-local", "--depth=1", repo.Dir, shallow).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v %s", err, data)
	}
	if data, err := exec.Command("git", "-C", repo.Dir, "branch", "original-tip").CombinedOutput(); err != nil {
		t.Fatalf("branch: %v %s", err, data)
	}
	if data, err := exec.Command("git", "-C", repo.Dir, "checkout", "--orphan", "unrelated").CombinedOutput(); err != nil {
		t.Fatalf("orphan: %v %s", err, data)
	}
	repo.Commit(time.Now(), "unrelated", map[string]string{"b.md": "b"})
	for _, tc := range []struct{ dir, base, head, message string }{
		{repo.Dir, "--help", "HEAD", "base revision"},
		{repo.Dir, "HEAD", "missing", "head revision"},
		{repo.Dir, "HEAD", "original-tip", "merge base"},
		{shallow, "HEAD", "HEAD", "shallow"},
	} {
		r, err := PrepareReview(tc.dir, tc.base, tc.head)
		if err == nil {
			r.Close()
			t.Fatalf("accepted %+v", tc)
		}
		if !strings.Contains(err.Error(), tc.message) {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}

func TestReviewPatchContext(t *testing.T) {
	var f ReviewFile
	if err := f.readHunks([]byte("+++ b/file\n@@ -1 +1 @@\n-a\n+b\n@@ -10,3 +10,4 @@ text\n context\n+added\n more\n-last\n+new\n\\ No newline at end of file\n")); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.HunkLines, []LineRange{{1, 1}, {10, 13}}) ||
		!reflect.DeepEqual(f.ChangedLines, []LineRange{{1, 1}, {11, 11}, {13, 13}}) {
		t.Fatalf("ranges: %+v", f)
	}
	if !reflect.DeepEqual(f.RemovedLines, []LineRange{{1, 1}, {12, 12}}) || len(f.RemovalAnchors) != 0 {
		t.Fatalf("replacements are not removal anchors: %+v", f)
	}
	for _, bad := range []string{"@@ invalid", "@@ -1 +0,3 @@", "@@ -2 +2,no @@", "@@ -x +1 @@", "@@ 1 +1 @@"} {
		if err := f.readHunks([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

// A run of removed lines that nothing replaced is located by the head line
// before it, so a reader can attribute it to the section that lost text.
func TestReviewRemovalAnchors(t *testing.T) {
	var f ReviewFile
	patch := "--- a/file\n+++ b/file\n" +
		"@@ -1,5 +1,3 @@\n-first\n-second\n keep\n one\n two\n" +
		"@@ -7,6 +5,4 @@\n a\n b\n-gone\n-gone too\n c\n+added\n" +
		"@@ -20,4 +18,3 @@\n x\n y\n z\n-tail\n"
	if err := f.readHunks([]byte(patch)); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.RemovalAnchors, []int{0, 6, 20}) ||
		!reflect.DeepEqual(f.RemovalRuns, []LineRange{{1, 2}, {9, 10}, {23, 23}}) ||
		!reflect.DeepEqual(f.RemovedLines, []LineRange{{1, 2}, {9, 10}, {23, 23}}) ||
		!reflect.DeepEqual(f.ChangedLines, []LineRange{{8, 8}}) {
		t.Fatalf("anchors %v runs %v removed %v changed %v", f.RemovalAnchors, f.RemovalRuns, f.RemovedLines, f.ChangedLines)
	}
}

func TestCommandDisablesInheritedHookSettings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_CONFIG_COUNT", "2")
	t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
	t.Setenv("GIT_CONFIG_VALUE_0", ".myhooks")
	t.Setenv("GIT_CONFIG_KEY_1", "core.fsmonitor")
	t.Setenv("GIT_CONFIG_VALUE_1", ".myhooks/fsmonitor")
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available on PATH")
	}
	for _, tc := range []struct{ key, value string }{
		{"core.hooksPath", filepath.Join(dir, ".git", "rustydocs-disabled-hooks")},
		{"core.fsmonitor", "false"},
	} {
		out, err := Command(dir, "config", "--get", tc.key).Output()
		if err != nil || strings.TrimSpace(string(out)) != tc.value {
			t.Fatalf("%s resolved to %q, %v", tc.key, out, err)
		}
	}
}

func TestReviewBlankContextWithInheritedConfig(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.Commit(time.Now(), "base", map[string]string{"a.md": "# A\n\nold\nlast\n"})
	repo.Commit(time.Now(), "head", map[string]string{"a.md": "# A\n\nnew\nlast\n"})
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "diff.suppressBlankEmpty")
	t.Setenv("GIT_CONFIG_VALUE_0", "true")
	r, err := PrepareReview(repo.Dir, "HEAD^", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.PopulateRanges(); err != nil {
		t.Fatal(err)
	}
	if len(r.Files) != 1 || !reflect.DeepEqual(r.Files[0].ChangedLines, []LineRange{{3, 3}}) ||
		!reflect.DeepEqual(r.Files[0].HunkLines, []LineRange{{1, 4}}) {
		t.Fatalf("wrong ranges with inherited diff.suppressBlankEmpty: %+v", r.Files)
	}
}

// The list of commits blame passes over comes from the merge base, whatever
// the change under review does to the file.
func TestReviewBlameUsesMergeBaseIgnoreRevs(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.Commit(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), "add", map[string]string{"a.md": "# A\n\ntext\n"})
	repo.Commit(time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC), "reformat", map[string]string{"a.md": "# A\n\n  text\n"})
	reformat := strings.TrimSpace(string(lastModifiedTestGit(t, repo.Dir, nil, "rev-parse", "HEAD")))
	lastModifiedTestGit(t, repo.Dir, nil, "branch", "-M", "trunk")

	textYear := func(dir string) int {
		t.Helper()
		lines, err := GetReviewBlameInfo(filepath.Join(dir, "a.md"))
		if err != nil || len(lines) != 3 {
			t.Fatalf("review blame: %v, %v", lines, err)
		}
		return lines[2].Timestamp.UTC().Year()
	}
	head := map[string]func(){
		"malformed": func() { repo.Write(IgnoreRevsFile, "not a hash\n") },
		"listed":    func() { repo.Write(IgnoreRevsFile, reformat+"\n") },
		"deleted":   func() { _ = os.Remove(repo.Path(IgnoreRevsFile)) },
		"directory": func() { _ = os.Remove(repo.Path(IgnoreRevsFile)); repo.Write(IgnoreRevsFile+"/x", "x\n") },
		"untouched": func() {},
	}
	for _, base := range []string{"", reformat + "\n"} {
		lastModifiedTestGit(t, repo.Dir, nil, "checkout", "-q", "trunk")
		if base != "" {
			repo.Commit(time.Now(), "list the reformat", map[string]string{IgnoreRevsFile: base})
		}
		// What this Git does with the merge base's own file.
		scan, err := GetBlameInfo(repo.Path("a.md"))
		if err != nil {
			t.Fatal(err)
		}
		want := scan[2].Timestamp.UTC().Year()
		for name, change := range head {
			lastModifiedTestGit(t, repo.Dir, nil, "checkout", "-q", "-B", "change", "trunk")
			change()
			repo.Commit(time.Now(), name, map[string]string{"b.md": name + "\n"})
			r, err := PrepareReview(repo.Dir, "trunk", "HEAD")
			if err != nil {
				t.Fatal(err)
			}
			before, err := r.PrepareBefore()
			if err != nil {
				t.Fatal(err)
			}
			if got, was := textYear(r.Root), textYear(before.Root); got != want || was != want {
				t.Errorf("%s with base %q: text dated %d, %d before, want %d", name, base, got, was, want)
			}
			before.Close()
			r.Close()
			lastModifiedTestGit(t, repo.Dir, nil, "checkout", "-q", "trunk")
		}
	}
	// A list Git cannot parse counts as empty, so its repair can be reviewed.
	lastModifiedTestGit(t, repo.Dir, nil, "checkout", "-q", "-B", "broken", "trunk~1")
	repo.Commit(time.Now(), "break the list", map[string]string{IgnoreRevsFile: "not a hash\n"})
	for _, name := range []string{"listed", "deleted", "untouched"} {
		lastModifiedTestGit(t, repo.Dir, nil, "checkout", "-q", "-B", "change", "broken")
		head[name]()
		repo.Commit(time.Now(), name, map[string]string{"b.md": name + "\n"})
		r, err := PrepareReview(repo.Dir, "broken", "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		before, err := r.PrepareBefore()
		if err != nil {
			t.Fatal(err)
		}
		if got, was := textYear(r.Root), textYear(before.Root); got != 2021 || was != 2021 || !r.IgnoreRevsUnusable {
			t.Errorf("broken base, %s: text dated %d, %d before, unusable %v", name, got, was, r.IgnoreRevsUnusable)
		}
		before.Close()
		r.Close()
	}
	// A configuration naming the file must not fail when the change adds it.
	lastModifiedTestGit(t, repo.Dir, nil, "checkout", "-q", "-B", "change", "trunk~1")
	repo.Commit(time.Now(), "add the list", map[string]string{IgnoreRevsFile: "not a hash\n"})
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "blame.ignoreRevsFile")
	t.Setenv("GIT_CONFIG_VALUE_0", IgnoreRevsFile)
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
	if got, was := textYear(r.Root), textYear(before.Root); got != 2021 || was != 2021 {
		t.Errorf("configured list: text dated %d, %d before, want 2021", got, was)
	}
	// The checkout's own configuration counts too, which Git before 2.98 needs.
	t.Setenv("GIT_CONFIG_COUNT", "0")
	lastModifiedTestGit(t, repo.Dir, nil, "config", "blame.ignoreRevsFile", IgnoreRevsFile)
	repo.Commit(time.Now(), "list the reformat", map[string]string{IgnoreRevsFile: reformat + "\n"})
	repo.Commit(time.Now(), "unlist it", map[string]string{IgnoreRevsFile: "\n"})
	// A file GIT_CONFIG names is neither read for it nor written.
	const others = "[blame]\n\tignoreRevsFile = a ; mine\n\tignoreRevsFile = b\n"
	other := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(other, []byte(others), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG", other)
	named, err := PrepareReview(repo.Dir, "HEAD^", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	defer named.Close()
	if got, err := os.ReadFile(other); err != nil || string(got) != others {
		t.Errorf("GIT_CONFIG file now %q, %v", got, err)
	}
	if out, err := named.git(nil, "config", "--local", "blame.ignoreRevsFile"); err != nil || strings.TrimSpace(string(out)) != IgnoreRevsFile {
		t.Errorf("snapshot names %q, %v", out, err)
	}
	if got := textYear(named.Root); got != 2020 {
		t.Errorf("list named by the checkout: text dated %d, want 2020", got)
	}
	// Nor when it is a symlink, which a snapshot leaves out.
	if err := os.Remove(repo.Path(IgnoreRevsFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("listed", repo.Path(IgnoreRevsFile)); err != nil {
		t.Skip(err)
	}
	repo.Commit(time.Now(), "link the list", map[string]string{"listed": reformat + "\n"})
	repo.Commit(time.Now(), "change", map[string]string{"b.md": "linked\n"})
	linked, err := PrepareReview(repo.Dir, "HEAD^", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	defer linked.Close()
	if got := textYear(linked.Root); got != 2021 || !linked.IgnoreRevsUnusable {
		t.Errorf("linked list: text dated %d, unusable %v", got, linked.IgnoreRevsUnusable)
	}
}

func TestValidIgnoreRevs(t *testing.T) {
	const oid = "8eee4b4203e554735a9df8e0c908e072df7d9e9e"
	for list, want := range map[string]bool{
		"": true, "\n\n": true, "# only a comment": true, oid: true, oid + "\r\n": true,
		"\t" + strings.ToUpper(oid) + "  # why\n" + oid + "\n": true,
		"not a hash\n": false, oid[:12] + "\n": false, oid + " x\n": false, "\f" + oid: false, "# a\x00\n": false,
		oid + "\n" + oid + oid[:24] + "\n": false,
	} {
		if got := validIgnoreRevs([]byte(list), len(oid)); got != want {
			t.Errorf("%q: %v, want %v", list, got, want)
		}
	}
}

// A partial clone holds the files of its checkout only. The merge base's list
// comes from the clone's remote, and a review survives not getting it.
func TestReviewIgnoreRevsInPartialClone(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.Commit(day(1), "add", map[string]string{"a.md": "# A\n", IgnoreRevsFile: "# none yet\n"})
	repo.Commit(day(2), "extend the list", map[string]string{"b.md": "# B\n", IgnoreRevsFile: "# still none\n"})
	lastModifiedTestGit(t, repo.Dir, nil, "config", "uploadpack.allowFilter", "true")
	lastModifiedTestGit(t, repo.Dir, nil, "config", "uploadpack.allowAnySHA1InWant", "true")
	clone := filepath.Join(t.TempDir(), "clone")
	lastModifiedTestGit(t, repo.Dir, nil, "clone", "-q", "--filter=blob:none", "file://"+filepath.ToSlash(repo.Dir), clone)
	for _, offline := range []bool{true, false} { // the second review fetches the file
		if offline {
			t.Setenv("GIT_NO_LAZY_FETCH", "1")
		} else {
			t.Setenv("GIT_NO_LAZY_FETCH", "0")
		}
		r, err := PrepareReview(clone, "HEAD^", "HEAD")
		if err != nil {
			t.Fatalf("offline %v: %v", offline, err)
		}
		if r.IgnoreRevsUnusable != offline {
			t.Errorf("offline %v: unusable %v", offline, r.IgnoreRevsUnusable)
		}
		r.Close()
	}
}
