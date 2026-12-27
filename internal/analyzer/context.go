package analyzer

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/noemaforge/rustydocs/internal/git"
	"github.com/noemaforge/rustydocs/internal/parser"
)

// Location never contains a runner-specific absolute path.
type Location struct {
	RepositoryID *string `json:"repository_id"`
	Path         string  `json:"path"`
}

// Repository captures revision and history availability without exporting absolute roots.
type Repository struct {
	ID       string  `json:"id"`
	Path     string  `json:"path"`
	Revision *string `json:"revision"`
	Dirty    *bool   `json:"dirty"`
	Shallow  *bool   `json:"shallow"`
	Status   string  `json:"status"`
}

// physicalPath canonicalizes checkout paths before repository association.
func physicalPath(path string) string {
	abs, err := filepath.Abs(path)
	if err == nil {
		path = abs
	}
	if phys, err := filepath.EvalSymlinks(path); err == nil {
		path = phys
	}
	return filepath.Clean(path)
}

// relativePath returns a portable location even when volumes cannot be related.
func relativePath(base, path string) string {
	rel, err := filepath.Rel(base, path)
	if err != nil {
		return filepath.ToSlash(filepath.Base(path))
	}
	return filepath.ToSlash(rel)
}

// gitOutput captures optional repository metadata without turning absence into a scan failure.
func gitOutput(root string, args ...string) (string, bool) {
	data, err := git.Command(root, args...).Output()
	return string(data), err == nil
}

// changedPaths reads porcelain v1 with NUL termination. Rename and copy records
// list the destination first, followed by a separate source path.
func changedPaths(status string) map[string]bool {
	paths := map[string]bool{}
	for status != "" {
		var entry string
		entry, status, _ = strings.Cut(status, "\x00")
		if len(entry) < 4 {
			continue
		}
		paths[entry[3:]] = true
		if strings.ContainsAny(entry[:2], "RC") {
			var source string
			source, status, _ = strings.Cut(status, "\x00")
			if strings.ContainsRune(entry[:2], 'R') && source != "" {
				paths[source] = true
			}
		}
	}
	return paths
}

// HasUncommittedChanges checks the captured working-tree and index status for an analysis path.
func (r *Results) HasUncommittedChanges(path string) bool {
	return r.uncommittedPaths[path]
}

// regularTreePaths keeps exact regular-file names from a NUL-terminated
// ls-tree listing. Directories, symlinks and gitlinks cannot supply file evidence.
func regularTreePaths(tree string) map[string]bool {
	if tree != "" && !strings.HasSuffix(tree, "\x00") {
		return nil
	}
	paths := map[string]bool{}
	for entry := range strings.SplitSeq(tree, "\x00") {
		header, path, ok := strings.Cut(entry, "\t")
		if ok && path != "" && (strings.HasPrefix(header, "100644 blob ") || strings.HasPrefix(header, "100755 blob ")) {
			paths[path] = true
		}
	}
	return paths
}

// SupportingFileAtRevision reports whether a captured supporting path was a
// regular file in the repository's recorded revision and whether that is known.
func (r *Results) SupportingFileAtRevision(path string) (present, known bool) {
	present, known = r.supportAtRevision[path]
	return present, known
}

// captureContext snapshots repository metadata at analysis time. Export never
// re-queries Git or rereads content, so later checkout changes cannot alter it.
func (r *Results) captureContext(cache *git.FileInfoCache, baseDir string, review bool, reviewRoot string, captureRoots bool) {
	r.Locations = map[string]Location{}
	r.Repositories = []Repository{}
	r.RootCommits = make(map[string]map[string]bool)
	r.uncommittedPaths = map[string]bool{}
	r.supportAtRevision = map[string]bool{}
	baseDir = physicalPath(baseDir)
	anchor := baseDir
	if reviewRoot != "" {
		anchor = reviewRoot
	} else if root, err := cache.GitRoot(filepath.Join(baseDir, "_scan_context")); err == nil {
		anchor = root
	} else if r.Config.ProjectRoot != "" {
		anchor = physicalPath(r.Config.ProjectRoot)
	}
	repositoriesByRoot := map[string]Repository{}
	revisionFilesByRoot := map[string]map[string]bool{}
	supportPaths := map[string]bool{}
	changed := map[string]map[string]bool{}
	paths := []string{baseDir, r.Config.ContentDir}
	for _, dir := range []string{r.Config.ProjectRoot, r.Config.Reusables.Dir, r.Config.ReusablesDir} {
		if dir != "" {
			paths = append(paths, dir)
		}
	}
	for _, f := range r.Files {
		paths = append(paths, f.Path)
		for _, s := range f.Sections {
			for _, d := range s.Dependencies {
				for _, dep := range d.Files {
					paths = append(paths, dep.Path)
					if dep.Info != nil {
						supportPaths[dep.Path] = true
					}
				}
			}
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		if _, ok := r.Locations[path]; ok {
			continue
		}
		phys := physicalPath(path)
		// A pinned review snapshot has one repository, including paths
		// that do not exist there. Submodules are never materialized.
		root := reviewRoot
		if root == "" {
			// GitRoot expects a file, so directory context gets a dummy child.
			probe := phys
			if st, err := os.Stat(phys); err == nil && st.IsDir() {
				probe = filepath.Join(phys, "_scan_context")
			}
			var err error
			root, err = cache.GitRoot(probe)
			if err != nil {
				r.Locations[path] = Location{Path: relativePath(baseDir, phys)}
				continue
			}
		}
		repo, ok := repositoriesByRoot[root]
		if !ok {
			rel := relativePath(anchor, root)
			id := "repo:" + strings.TrimPrefix(parser.Fingerprint(rel), "sha256:")
			repo = Repository{ID: id, Path: rel, Status: "available"}
			if out, ok := gitOutput(root, "rev-parse", "--verify", "HEAD"); ok {
				revision := strings.TrimSpace(out)
				repo.Revision = &revision
			} else {
				repo.Status = "partial"
			}
			status := []string{"status", "--porcelain=v1", "-z", "--untracked-files=normal"}
			if review {
				// A review replaces this one file of its snapshot, whichever
				// case it is spelled in where that names the same file.
				status = append([]string{"--no-literal-pathspecs"}, status...)
				status = append(status, "--", ".", ":(top,exclude,icase)"+git.IgnoreRevsFile)
			}
			if out, ok := gitOutput(root, status...); ok {
				dirty := out != ""
				repo.Dirty = &dirty
				if dirty {
					changed[root] = changedPaths(out)
				}
			} else {
				repo.Status = "partial"
			}
			out, ok := gitOutput(root, "rev-parse", "--is-shallow-repository")
			out = strings.TrimSpace(out)
			if ok && (out == "true" || out == "false") {
				shallow := out == "true"
				repo.Shallow = &shallow
			} else {
				repo.Status = "partial"
			}
			// A shallow boundary looks like a parentless commit to rev-list.
			if captureRoots && repo.Revision != nil && repo.Shallow != nil && !*repo.Shallow {
				if roots, ok := gitOutput(root, "rev-list", "--max-parents=0", *repo.Revision); ok {
					for _, hash := range strings.Fields(roots) {
						if r.RootCommits[id] == nil {
							r.RootCommits[id] = make(map[string]bool)
						}
						r.RootCommits[id][hash] = true
					}
				}
			}
			repositoriesByRoot[root] = repo
			r.Repositories = append(r.Repositories, repo)
		}
		rel := relativePath(root, phys)
		r.Locations[path] = Location{RepositoryID: &repo.ID, Path: rel}
		if changed[root][rel] {
			r.uncommittedPaths[path] = true
		}
		if !supportPaths[path] || repo.Revision == nil || *repo.Revision == "" {
			continue
		}
		revisionFiles, checked := revisionFilesByRoot[root]
		if !checked {
			if out, ok := gitOutput(root, "ls-tree", "--full-tree", "-r", "-z", *repo.Revision); ok {
				revisionFiles = regularTreePaths(out)
			}
			revisionFilesByRoot[root] = revisionFiles
		}
		if revisionFiles != nil {
			if gitPath, err := filepath.Rel(root, phys); err == nil {
				r.supportAtRevision[path] = revisionFiles[filepath.ToSlash(gitPath)]
			}
		}
	}
	sort.Slice(r.Repositories, func(i, j int) bool { return r.Repositories[i].ID < r.Repositories[j].ID })
}
