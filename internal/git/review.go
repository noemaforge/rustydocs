package git

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Review identifies a merge-base diff and its temporary, pinned head tree.
// Call Close after analysis. Root is never part of a portable report.
type Review struct {
	Base      string       `json:"base"`
	Head      string       `json:"head"`
	MergeBase string       `json:"merge_base"`
	Files     []ReviewFile `json:"files"`
	Root      string       `json:"-"`

	// UnusableIgnoreRevs names the lists of commits to pass over that could
	// not be read, or not by Git. They count as empty.
	UnusableIgnoreRevs []string `json:"-"`
	ignoreRevs         []byte   // the other lists, see readIgnoreRevs
	hooksOff           []string // see disableConfiguredHooks
	// Omitted are the symlinks and submodules left out of the pinned tree.
	Omitted []OmittedEntry `json:"-"`
}

// OmittedEntry is one tree entry a pinned snapshot does not materialize.
type OmittedEntry struct {
	// Path is repo-relative and slash-separated.
	Path string
	// Symlink reports a symlink (mode 120000); otherwise the entry is a
	// submodule (mode 160000), which a full scan of a checkout walks into.
	Symlink bool
}

// ReviewFile uses repo-relative Git paths. Deleted entries have no head lines.
type ReviewFile struct {
	oldBlob, newBlob string
	Path             string      `json:"path"`
	OldPath          string      `json:"old_path,omitempty"`
	Status           string      `json:"status"`
	ChangedLines     []LineRange `json:"changed_lines,omitempty"`
	HunkLines        []LineRange `json:"hunk_lines,omitempty"`

	// OldPathUnknown is true when a removed path, or a directory above it, is
	// now a symlink or submodule, or one stands where a reference without an
	// extension would also look. The snapshot omits those, so whether they
	// still supply the file is not known. Not part of review.json.
	OldPathUnknown bool `json:"-"`

	// RemovedLines are the merge-base line ranges the diff removed, in
	// merge-base coordinates. They are not part of review.json.
	RemovedLines []LineRange `json:"-"`
	// RemovalAnchors locate each run of removed lines that nothing replaced:
	// the head line immediately before the run, or 0 when the run was at the
	// start of the file. A removal followed by added lines is a replacement
	// and is located by ChangedLines instead. Not part of review.json.
	RemovalAnchors []int `json:"-"`
	// RemovalRuns are the merge-base line ranges of those runs, index-aligned
	// with RemovalAnchors. Not part of review.json.
	RemovalRuns []LineRange `json:"-"`
	// BaseLeadLines and HeadLeadLines count the lines at the top of the
	// merge-base and head versions that precede the first body line: the
	// frontmatter and the blank lines after it. Zero means none, or not
	// known. The agent context sets them from parser.LeadLines; they are not
	// part of review.json.
	BaseLeadLines int `json:"-"`
	HeadLeadLines int `json:"-"`
	// BaseImportLines and HeadImportLines are the merge-base and head lines
	// of the page's MDX import declarations and of its import block, the
	// import declarations and blank lines between the lead and the first
	// header (parser.PageLead). ImportBindingsChanged are the sorted local
	// names bound by a declaration the diff changed at head or removed at
	// the merge base, or bound differently at the two sides. The agent
	// context sets them under an import map, the line ranges for a side
	// only when the diff changed or removed lines there; they are not part
	// of review.json.
	BaseImportLines       []LineRange `json:"-"`
	HeadImportLines       []LineRange `json:"-"`
	ImportBindingsChanged []string    `json:"-"`
	// ImportDeclarationsChanged is true when the import declarations MDX
	// reads differ between the merge base and head, though no changed or
	// removed line is one: a binding or a side-effect import gained or
	// lost. The names bound differently are in ImportBindingsChanged. The
	// agent context sets it under an import map.
	ImportDeclarationsChanged bool `json:"-"`
}

// LineRange is one-based and inclusive in the head version.
type LineRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// ReviewError classifies a failure to establish the reviewed revisions, so a
// caller can report it without parsing the message. Codes are
// ReviewShallowHistory, ReviewRevisionUnresolved and ReviewMergeBaseUnavailable.
type ReviewError struct {
	Code string
	Err  error
}

// Review failure codes. They are part of the agent context contract.
const (
	ReviewShallowHistory       = "shallow_history"
	ReviewRevisionUnresolved   = "revision_unresolved"
	ReviewMergeBaseUnavailable = "merge_base_unavailable"
)

func (e *ReviewError) Error() string { return e.Err.Error() }
func (e *ReviewError) Unwrap() error { return e.Err }

func (r *Review) Close() {
	_ = os.RemoveAll(r.Root)
}

// PrepareReview resolves the caller's refs once, then works entirely from
// immutable object IDs. The caller filters Files before PopulateRanges.
func PrepareReview(dir, base, head string) (*Review, error) {
	// Other git subprocesses (blame, log, status) inherit the environment.
	// Never let these redirect a snapshot operation to the caller's index.
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY"} {
		if os.Getenv(key) != "" {
			return nil, fmt.Errorf("unset %s before reviewing a separate Git tree", key)
		}
	}
	shallow, err := reviewGit(dir, nil, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return nil, err
	}
	if string(shallow) != "false\n" {
		return nil, &ReviewError{Code: ReviewShallowHistory, Err: errors.New("review requires full Git history, fetch the shallow checkout with fetch-depth: 0")}
	}
	r := &Review{}
	if r.Base, err = resolveCommit(dir, "base", base); err != nil {
		return nil, err
	}
	if r.Head, err = resolveCommit(dir, "head", head); err != nil {
		return nil, err
	}
	merge, err := reviewGit(dir, nil, "merge-base", r.Base, r.Head)
	if err != nil {
		return nil, &ReviewError{Code: ReviewMergeBaseUnavailable, Err: fmt.Errorf("no merge base for %s and %s: %w", r.Base, r.Head, err)}
	}
	r.MergeBase = strings.TrimSpace(string(merge))
	if err := r.materialize(dir); err != nil {
		return nil, fmt.Errorf("prepare review head: %w", err)
	}
	if err = r.readIgnoreRevs(dir); err == nil {
		err = r.pinIgnoreRevs()
	}
	if err != nil {
		r.Close()
		return nil, fmt.Errorf("prepare review blame: %w", err)
	}
	r.Files, err = r.diffFiles()
	if err != nil {
		r.Close()
		return nil, err
	}
	r.markUnknownPaths()
	return r, nil
}

// RemovedPath returns the path the change took away: a deleted file's, or a
// renamed file's old one. It is "" for any other change.
func (f *ReviewFile) RemovedPath() string {
	switch f.Status {
	case "deleted":
		return f.Path
	case "renamed":
		return f.OldPath
	}
	return ""
}

// markUnknownPaths sets OldPathUnknown on each file.
func (r *Review) markUnknownPaths() {
	omitted := make(map[string]bool, len(r.Omitted))
	stems := make(map[string]bool, 2*len(r.Omitted))
	for _, entry := range r.Omitted {
		omitted[entry.Path] = true
		stems[entry.Path], stems[referenceStem(entry.Path)] = true, true
	}
	for i := range r.Files {
		f := &r.Files[i]
		old := f.RemovedPath()
		if old == "" {
			continue
		}
		f.OldPathUnknown = stems[referenceStem(old)]
		for dir := old; dir != "" && !f.OldPathUnknown; {
			f.OldPathUnknown = omitted[dir]
			dir = dir[:max(strings.LastIndexByte(dir, '/'), 0)]
		}
	}
}

// referenceStem returns name as a reference that leaves the extension out
// writes it, "a/b" for "a/b.mdx" and for "a/b/index.mdx".
func referenceStem(name string) string {
	return strings.TrimSuffix(strings.TrimSuffix(name, filepath.Ext(name)), "/index")
}

// PrepareBefore materializes the resolved merge base for section comparison.
func (r *Review) PrepareBefore() (*Review, error) {
	before := &Review{Head: r.MergeBase}
	if err := before.materialize(r.Root); err != nil {
		return nil, fmt.Errorf("prepare review merge base: %w", err)
	}
	before.ignoreRevs = r.ignoreRevs
	if err := before.pinIgnoreRevs(); err != nil {
		before.Close()
		return nil, fmt.Errorf("prepare review merge base blame: %w", err)
	}
	return before, nil
}

func (r *Review) materialize(source string) error {
	root, err := os.MkdirTemp("", "rustydocs-review-")
	if err != nil {
		return err
	}
	r.Root = root
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		r.Close()
		return err
	}
	r.Root = canonical
	if err := r.snapshot(source); err != nil {
		r.Close()
		return err
	}
	return nil
}

func resolveCommit(dir, role, ref string) (string, error) {
	out, err := reviewGit(dir, nil, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", &ReviewError{Code: ReviewRevisionUnresolved, Err: fmt.Errorf("cannot resolve %s revision %q: %w", role, ref, err)}
	}
	oid := strings.TrimSpace(string(out))
	if !isCommitHash(oid) {
		return "", &ReviewError{Code: ReviewRevisionUnresolved, Err: fmt.Errorf("invalid %s revision %q", role, ref)}
	}
	return oid, nil
}

func reviewGit(dir string, input []byte, args ...string) ([]byte, error) {
	return runReviewGit(Command(dir, args...), input, args[0])
}

func (r *Review) git(input []byte, args ...string) ([]byte, error) {
	cmd := Command(r.Root, append(slices.Clip(r.hooksOff), args...)...)
	if len(r.hooksOff) > 0 {
		cmd.Env = append(cmd.Env, hookOffVariable+"=false")
	}
	return runReviewGit(cmd, input, args[0])
}

const hookOffVariable = "RUSTYDOCS_HOOK_ENABLED"

// disableConfiguredHooks turns off, by name, every hook the configuration
// defines. Git from 2.54 on runs such a hook when a command writes the
// snapshot's index, in the snapshot, where a relative path in the hook's
// command names a file the change under review supplies. --config-env takes
// any name, also one with "=" in it, and a pattern for git config would miss
// one that is not valid in the user's locale.
func (r *Review) disableConfiguredHooks() error {
	keys, err := r.git(nil, "config", "--null", "--name-only", "--list")
	if err != nil {
		return err
	}
	r.hooksOff = nil
	for key := range strings.SplitSeq(string(keys), "\x00") {
		if hook, ok := strings.CutSuffix(key, ".event"); ok && strings.HasPrefix(hook, "hook.") {
			r.hooksOff = append(r.hooksOff, "--config-env="+hook+".enabled="+hookOffVariable)
		}
	}
	return nil
}

func runReviewGit(cmd *exec.Cmd, input []byte, operation string) ([]byte, error) {
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok && len(exit.Stderr) > 0 {
			return nil, fmt.Errorf("git %s: %s", operation, bytes.TrimSpace(exit.Stderr))
		}
		return nil, fmt.Errorf("git %s: %w", operation, err)
	}
	return out, nil
}

// Use a private repository with read access to the source object database.
// Unlike registering a linked worktree, this requires no writes to the source
// repository, even during cleanup. Never install templates or run checkout
// hooks, smudge filters, EOL conversion or working-tree encoding on PR data.
func (r *Review) snapshot(dir string) error {
	objects, err := reviewGit(dir, nil, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return err
	}
	if bytes.ContainsAny(bytes.TrimSuffix(objects, []byte("\n")), "\r\n") {
		return fmt.Errorf("unsupported newline in Git object directory")
	}
	format := "sha1"
	if len(r.Head) == 64 {
		format = "sha256"
	}
	// Init raises an event already. Afterwards an includeIf for the snapshot's
	// place can add hooks.
	if err := r.disableConfiguredHooks(); err != nil {
		return err
	}
	if _, err := r.git(nil, "init", "-q", "--template=", "--object-format="+format); err != nil {
		return err
	}
	if err := r.disableConfiguredHooks(); err != nil {
		return err
	}
	gitDir := filepath.Join(r.Root, ".git")
	if err := os.WriteFile(filepath.Join(gitDir, "objects", "info", "alternates"), objects, 0600); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(gitDir, "info"), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(gitDir, "info", "attributes"), []byte("* -filter -text -ident -working-tree-encoding -diff\n"), 0600); err != nil {
		return err
	}
	// Detach HEAD directly without running a reference transaction hook.
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte(r.Head+"\n"), 0600); err != nil {
		return err
	}
	if _, err := r.git(nil, "read-tree", r.Head); err != nil {
		return err
	}
	// Keep symlinks and submodules in the index for status, but never
	// materialize them where profile detection or includes could follow them.
	entries, err := r.git(nil, "ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	var skip bytes.Buffer
	for entry := range bytes.SplitSeq(entries, []byte{0}) {
		if len(entry) == 0 || bytes.HasPrefix(entry, []byte("100")) {
			continue
		}
		_, path, _ := bytes.Cut(entry, []byte{'\t'})
		r.Omitted = append(r.Omitted, OmittedEntry{
			Path:    string(path),
			Symlink: bytes.HasPrefix(entry, []byte("120000 ")),
		})
		skip.Write(path)
		skip.WriteByte(0)
	}
	if skip.Len() > 0 {
		if _, err := r.git(skip.Bytes(), "update-index", "-z", "--skip-worktree", "--stdin"); err != nil {
			return err
		}
	}
	_, err = r.git(nil, "checkout-index", "--all", "--index")
	return err
}

// readIgnoreRevs reads the lists of commits a scan of the source checkout
// passes over, for both snapshots of the review. A list decides which commit a
// line is dated to, and one Git cannot parse stops blame, so the change under
// review must not supply it: a list in the working tree is read from the merge
// base. A list that cannot be used counts as empty, so the change that repairs
// it can be reviewed.
func (r *Review) readIgnoreRevs(source string) error {
	root, err := GetGitRootForPath(filepath.Join(source, "x"))
	if err != nil {
		root = source
	}
	root = normaliseCachePath(filepath.FromSlash(root))
	setting := readIgnoreRevsSetting(root)
	lists := append(setting.others, missingOptionalIgnoreRevs(root)...)
	if !setting.off {
		lists = append(lists, IgnoreRevsFile)
	}
	for _, list := range lists {
		var revs []byte
		path := filepath.FromSlash(list)
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		rel, inside := pathInTree(root, path)
		if inside {
			revs, err = r.readBaseFile(root, rel)
		} else {
			revs, err = os.ReadFile(path)
		}
		if err != nil || !validIgnoreRevs(revs, len(r.Head)) {
			if inside {
				list = rel + " from the merge base"
			}
			r.UnusableIgnoreRevs = append(r.UnusableIgnoreRevs, list)
			continue
		}
		r.ignoreRevs = append(append(r.ignoreRevs, revs...), '\n')
	}
	return nil
}

// pathInTree returns path relative to root, with slashes, if it is a file of
// that tree or leads to one. The file can be missing. The change under review
// may have replaced a directory of the tree with a symlink, so the path counts
// as it is written, and only one that is not in the tree is resolved.
func pathInTree(root, path string) (rel string, inside bool) {
	for _, place := range []string{path, normaliseCachePath(path)} {
		// The outermost directory that is root, however it is spelled.
		for dir := filepath.Dir(place); ; dir = filepath.Dir(dir) {
			if normaliseCachePath(dir) == root {
				if r, err := filepath.Rel(dir, place); err == nil {
					rel, inside = filepath.ToSlash(r), true
				}
			}
			if dir == filepath.Dir(dir) {
				break
			}
		}
		if inside {
			break
		}
	}
	return rel, inside
}

// readBaseFile returns a file of the merge base, or nothing if it has none.
func (r *Review) readBaseFile(source, path string) ([]byte, error) {
	entry, err := r.git(nil, "ls-tree", "--full-tree", "-z", r.MergeBase, "--", path)
	if err != nil {
		return nil, err
	}
	// "100644 blob <oid>\t<path>"
	fields := strings.Fields(string(entry))
	switch {
	case len(fields) > 2 && strings.HasPrefix(fields[0], "100"):
		// A partial clone may lack the file, and only the source repository
		// has a remote to fetch it from.
		return reviewGit(source, nil, "cat-file", "blob", fields[2])
	case len(fields) > 2 && fields[0] == "120000":
		return nil, errors.New("a snapshot follows no symlink")
	}
	return nil, nil
}

// pinIgnoreRevs puts the lists readIgnoreRevs read in place of the snapshot's
// own file, the only one ReviewBlameInfo names. An empty one is written too:
// the user's configuration can name the file, and Git before 2.98 fails when a
// configured file is missing.
func (r *Review) pinIgnoreRevs() error {
	path := filepath.Join(r.Root, IgnoreRevsFile)
	if info, err := os.Lstat(path); err == nil && info.IsDir() && len(bytes.TrimSpace(r.ignoreRevs)) == 0 {
		return nil // ReviewBlameInfo passes by a directory
	}
	if err := os.RemoveAll(path); err != nil {
		return err
	}
	return os.WriteFile(path, r.ignoreRevs, 0600)
}

// Directory restores an empty placeholder for a configured directory that was
// present at the merge base and is absent at head. A symlink or file at head
// cannot serve as a directory, even if it was a directory at the merge base.
func (r *Review) Directory(rel string) (string, error) {
	if !filepath.IsLocal(rel) {
		return "", fmt.Errorf("invalid review directory %q", rel)
	}
	path := filepath.Join(r.Root, rel)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		return path, err
	}
	// Include the exact path only, even if its spelling contains glob magic.
	spec := filepath.ToSlash(rel)
	head, err := r.git(nil, "--literal-pathspecs", "ls-tree", "--full-tree", "-z", r.Head, "--", spec)
	if err != nil {
		return "", err
	}
	if len(head) > 0 {
		return path, nil
	}
	base, err := r.git(nil, "--literal-pathspecs", "ls-tree", "--full-tree", "-z", r.MergeBase, "--", spec)
	if err != nil {
		return "", err
	}
	if bytes.HasPrefix(base, []byte("040000 tree ")) {
		// Do not replace a directory's omitted symlink/submodule ancestor.
		for parent := filepath.Dir(rel); parent != "."; parent = filepath.Dir(parent) {
			entry, err := r.git(nil, "--literal-pathspecs", "ls-tree", "--full-tree", "-z", r.Head, "--", filepath.ToSlash(parent))
			if err != nil {
				return "", err
			}
			if bytes.HasPrefix(entry, []byte("120000 ")) || bytes.HasPrefix(entry, []byte("160000 ")) {
				return path, nil
			}
		}
		if err := os.MkdirAll(path, 0700); err != nil {
			return "", err
		}
	}
	return path, nil
}
