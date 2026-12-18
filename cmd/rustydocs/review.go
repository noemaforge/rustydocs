package main

import (
	"crypto/rand"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/noemaforge/rustydocs/internal/analyzer"
	"github.com/noemaforge/rustydocs/internal/config"
	"github.com/noemaforge/rustydocs/internal/git"
	"github.com/noemaforge/rustydocs/internal/report"
)

// repositoryRelative recognizes aliases above the repository (such as /var
// on macOS) while leaving paths inside the checkout entirely lexical.
func repositoryRelative(repo, path string) (rel string, inRepo bool) {
	if rel, err := filepath.Rel(repo, path); err == nil && filepath.IsLocal(rel) {
		return rel, true
	}
	volume := filepath.VolumeName(path)
	prefix := volume + string(filepath.Separator)
	rest := strings.TrimPrefix(strings.TrimPrefix(path, volume), string(filepath.Separator))
	for rest != "" {
		var component string
		component, rest, _ = strings.Cut(rest, string(filepath.Separator))
		prefix = filepath.Join(prefix, component)
		resolved, err := filepath.EvalSymlinks(prefix)
		if err != nil {
			break
		}
		if rel, err := filepath.Rel(repo, resolved); err == nil && filepath.IsLocal(rel) {
			return filepath.Join(rel, rest), true
		}
	}
	return "", false
}

// openReviewOutput anchors checkout-relative writes to the repository, even
// when the requested path contains a symlink. An explicit absolute directory
// outside the checkout is caller-controlled and may use system path aliases.
func openReviewOutput(cwd, repo, output string) (*os.Root, error) {
	path := filepath.Clean(output)
	absolute := filepath.IsAbs(path)
	if !absolute {
		path = filepath.Join(cwd, path)
	}
	if rel, ok := repositoryRelative(repo, path); ok {
		return openCheckoutOutput(repo, rel)
	}
	if !absolute {
		return nil, fmt.Errorf("review output path %q is outside the repository; use an absolute path", output)
	}
	if err := os.MkdirAll(path, 0750); err != nil {
		return nil, err
	}
	return os.OpenRoot(path)
}

// Open each component relative to its pinned parent and check that it is
// still the directory observed by Lstat before using its handle.
func openCheckoutOutput(repo, rel string) (*os.Root, error) {
	root, err := os.OpenRoot(repo)
	if err != nil || rel == "." {
		return root, err
	}
	for component := range strings.SplitSeq(rel, string(filepath.Separator)) {
		child, err := openCheckoutOutputChild(root, component)
		_ = root.Close()
		if err != nil {
			return nil, err
		}
		root = child
	}
	return root, nil
}

func openCheckoutOutputChild(parent *os.Root, component string) (*os.Root, error) {
	if err := parent.Mkdir(component, 0750); err != nil && !os.IsExist(err) {
		return nil, err
	}
	info, err := parent.Lstat(component)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("output component %q is not a directory", component)
	}
	child, err := parent.OpenRoot(component)
	if err != nil {
		return nil, err
	}
	opened, err := child.Stat(".")
	if err != nil {
		_ = child.Close()
		return nil, err
	}
	if !os.SameFile(info, opened) {
		_ = child.Close()
		return nil, fmt.Errorf("output directory %q changed while opening it", component)
	}
	return child, nil
}

func writeAtomicOutput(dir *os.Root, name string, write func(io.Writer) error) error {
	temporary := ".rustydocs-" + rand.Text()
	file, err := dir.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Remove(temporary) }()
	writeErr := write(file)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	// Rename replaces a destination symlink or hard link without opening it.
	return dir.Rename(temporary, name)
}

func runReview(argv []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("rustydocs review", flag.ContinueOnError)
	fs.SetOutput(stderr)
	base := fs.String("base", "", "Base revision (required)")
	head := fs.String("head", "", "Head revision (required)")
	configPath := fs.String("config", "", "Trusted JSON configuration file")
	content := fs.String("content-dir", "", "Content directory relative to the caller")
	output := fs.String("output-dir", "", "Directory for review reports")
	compare := fs.Bool("compare", false, "Also write comparison.json for the merge base and head")
	snippetImpact := fs.Bool("snippet-impact", true, "Report consumers of changed snippets across the configured content tree")
	profile := fs.String("profile", "", "Documentation profile")
	extensions := fs.String("extensions", "", "Comma-separated content extensions")
	excludePaths := fs.String("exclude-paths", "", "Comma-separated file paths, relative to the content directory, to exclude exactly; appended to the configuration's exclude_paths")
	if err := fs.Parse(argv); err != nil {
		return err
	}
	if fs.NArg() != 0 || *base == "" || *head == "" {
		return fmt.Errorf("review requires --base and --head and no positional arguments")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return err
	}
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	cmd.Dir = cwd
	raw, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("find repository: %w", err)
	}
	repo, err := filepath.EvalSymlinks(strings.TrimSuffix(string(raw), "\n"))
	if err != nil {
		return err
	}
	cfg := config.DefaultConfig()
	if *configPath != "" {
		cfg, err = config.LoadConfig(*configPath)
		if err != nil {
			return fmt.Errorf("unable to load trusted config: %w", err)
		}
	}
	if *content != "" {
		cfg.ContentDir = *content
	}
	if cfg.ContentDir == "" {
		cfg.ContentDir = "."
	}
	// The content directory as the user spelled it, for messages; it is
	// mapped into the review snapshot below.
	contentLabel := cfg.ContentDir
	if *output != "" {
		cfg.OutputDir = *output
	}
	if *profile != "" {
		cfg.Profile = *profile
	}
	if *extensions != "" {
		cfg.ContentExtensions = strings.Split(*extensions, ",")
	}
	if *excludePaths != "" {
		paths, err := config.ParseExcludePathsFlag(*excludePaths)
		if err != nil {
			return err
		}
		cfg.ExcludePaths = append(cfg.ExcludePaths, paths...)
	}
	// Review always provides sections, independent of scan presentation settings.
	cfg.FileLevelOnly = false
	cfg.ParagraphLevel = false
	if err := cfg.Validate(); err != nil {
		return err
	}
	rv, err := git.PrepareReview(cwd, *base, *head)
	if err != nil {
		return err
	}
	defer rv.Close()
	if err := cfg.MapInputPaths(func(p string) (string, error) {
		path := filepath.Clean(p)
		if !filepath.IsAbs(path) {
			path = filepath.Join(cwd, path)
		}
		rel, ok := repositoryRelative(repo, path)
		if !ok {
			return "", fmt.Errorf("path %q is outside the repository", p)
		}
		return rv.Directory(rel)
	}); err != nil {
		return err
	}
	if info, err := os.Stat(cfg.ContentDir); err != nil {
		return fmt.Errorf("cannot open review content directory: %w", err)
	} else if !info.IsDir() {
		return fmt.Errorf("review content path %q is not a directory", cfg.ContentDir)
	}
	if err := cfg.ApplyProfile(); err != nil {
		return err
	}
	cfg.Normalize()
	candidates := rv.Files
	selected := []string{}
	filtered := make([]git.ReviewFile, 0, len(rv.Files))
	// Each change is judged by its head path (a deletion by the deleted
	// path); a rename's old path only marks an exclude_paths entry as
	// matched. The selector counts what it drops for the coverage (#103).
	selection, err := analyzer.NewReviewSelector(cfg)
	if err != nil {
		return err
	}
	for _, f := range rv.Files {
		if f.OldPath != "" {
			selection.Note(filepath.Join(rv.Root, filepath.FromSlash(f.OldPath)))
		}
		p := filepath.Join(rv.Root, filepath.FromSlash(f.Path))
		if !selection.Select(p) {
			continue
		}
		filtered = append(filtered, f)
		if f.Status != "deleted" {
			selected = append(selected, p)
		}
	}
	selection.NoteOmitted(rv.Root, rv.Omitted)
	rv.Files = filtered
	if err := rv.PopulateRanges(); err != nil {
		return err
	}
	var results *analyzer.Results
	if *compare {
		results, err = analyzer.AnalyzeReviewAt(cfg, selected, rv.Root, time.Now())
	} else {
		results, err = analyzer.AnalyzeSelected(cfg, selected)
	}
	if err != nil {
		return fmt.Errorf("unable to analyze review: %w", err)
	}
	// Changed pages the selection dropped never reach the analysis walk, so
	// record them for the report's coverage (#103).
	selection.ApplyTo(results)
	// stderr only: stdout is reserved for the review's own output.
	if note := describeUnmatchedExcludePaths(contentLabel, results.UnmatchedExcludePaths()); note != "" {
		fmt.Fprintf(stderr, "Note: %s\n", note)
	}
	v, c, _ := buildInfo()
	results.ToolVersion, results.BuildRevision = reportBuildInfo(v, c)
	var comparison *report.Comparison
	var impact *report.SnippetImpact
	indexDependencies := *snippetImpact && len(candidates) > 0 && len(cfg.Reusables.Patterns) > 0
	needsBaseImpact := indexDependencies && needsBaseDependencies(candidates)
	var before *git.Review
	var beforeConfig *config.Config
	if *compare || needsBaseImpact {
		before, err = rv.PrepareBefore()
		if err == nil {
			defer before.Close()
			beforeConfig, err = mergeBaseConfig(cfg, rv.Root, before.Root)
		}
		if err != nil && *compare {
			return fmt.Errorf("unable to prepare merge-base comparison: %w", err)
		}
	}
	if *compare {
		comparison, err = compareReview(before, beforeConfig, rv, cfg, candidates, results)
		if err != nil {
			return fmt.Errorf("unable to compare review: %w", err)
		}
	}
	if indexDependencies {
		headIndex := scanReviewDependencies(cfg, rv, results.GeneratedAt, stderr)
		var baseIndex *report.DependencyIndex
		if needsBaseImpact {
			if beforeConfig != nil {
				baseIndex = scanReviewDependencies(beforeConfig, before, results.GeneratedAt, stderr)
			} else {
				fmt.Fprintln(stderr, "Warning: unable to prepare merge-base snippet impact scan")
			}
		}
		impact = report.BuildSnippetImpact(candidates, headIndex, baseIndex, rv.Head, rv.MergeBase)
	}
	outputRoot, err := openReviewOutput(cwd, repo, cfg.OutputDir)
	if err != nil {
		return fmt.Errorf("unable to open review output directory: %w", err)
	}
	defer func() { _ = outputRoot.Close() }()
	if err := writeAtomicOutput(outputRoot, "review.json", func(w io.Writer) error {
		return report.WriteReviewJSON(w, results, cfg, rv, impact)
	}); err != nil {
		return fmt.Errorf("unable to write review report: %w", err)
	}
	fmt.Fprintf(stdout, "Review report generated: %s\n", filepath.Join(cfg.OutputDir, "review.json"))
	if comparison != nil {
		if err := writeAtomicOutput(outputRoot, "comparison.json", func(w io.Writer) error {
			return encodeComparison(w, comparison)
		}); err != nil {
			return fmt.Errorf("unable to write comparison report: %w", err)
		}
		fmt.Fprintf(stdout, "Comparison report generated: %s\n", filepath.Join(cfg.OutputDir, "comparison.json"))
	}
	const impactName = "snippet-impact.md"
	if impact != nil || hasGeneratedImpact(outputRoot, impactName) {
		if err := writeAtomicOutput(outputRoot, impactName, func(w io.Writer) error {
			return report.WriteSnippetImpactMarkdown(w, impact)
		}); err != nil {
			return fmt.Errorf("unable to write snippet impact report: %w", err)
		}
		if impact != nil {
			fmt.Fprintf(stdout, "Snippet impact report generated: %s\n", filepath.Join(cfg.OutputDir, impactName))
		}
	}
	return nil
}

// Only refresh a previously generated artifact when the current run skips
// impact. A fresh skipped run leaves the companion absent.
func hasGeneratedImpact(dir *os.Root, name string) bool {
	info, err := dir.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := dir.Open(name)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	const marker = report.SnippetImpactMarker + "\n"
	data := make([]byte, len(marker))
	_, err = io.ReadFull(f, data)
	return err == nil && string(data) == marker
}

func needsBaseDependencies(changes []git.ReviewFile) bool {
	for _, change := range changes {
		if change.Status == "deleted" || change.Status == "renamed" {
			return true
		}
	}
	return false
}

func scanReviewDependencies(cfg *config.Config, tree *git.Review, at time.Time, warnings io.Writer) *report.DependencyIndex {
	results, err := analyzer.AnalyzeReviewDependencies(cfg, tree.Root, at)
	if err != nil {
		fmt.Fprintf(warnings, "Warning: unable to scan snippet consumers at %s\n", tree.Head)
		return nil
	}
	index := report.NewSnapshot(results, cfg).ReusableUsage
	index.MarkOmittedTreeEntries(analyzer.ReviewOmittedPaths(cfg, tree.Root, tree.Omitted))
	return index
}

// mergeBaseConfig maps the effective head configuration to the before tree.
// Keeping one policy and clock isolates changes in the PR from scan settings.
func mergeBaseConfig(headConfig *config.Config, headRoot, beforeRoot string) (*config.Config, error) {
	baseConfig := *headConfig
	if err := baseConfig.MapInputPaths(func(p string) (string, error) {
		rel, err := filepath.Rel(headRoot, p)
		if err != nil {
			return "", err
		}
		if !filepath.IsLocal(rel) {
			return "", fmt.Errorf("path %q is outside the review snapshot", p)
		}
		return filepath.Join(beforeRoot, rel), nil
	}); err != nil {
		return nil, err
	}
	return &baseConfig, nil
}

func compareReview(before *git.Review, baseConfig *config.Config, head *git.Review, headConfig *config.Config, candidates []git.ReviewFile, headResult *analyzer.Results) (*report.Comparison, error) {
	// The before snapshot applies the head's rule to the merge-base side of
	// each change: its old path for a rename, its path otherwise. An added
	// page, or a rename's new path, does not exist there and only marks an
	// exclude_paths entry as matched (#103).
	selection, err := analyzer.NewReviewSelector(baseConfig)
	if err != nil {
		return nil, err
	}
	var selected []string
	for _, f := range candidates {
		if f.Status == "added" {
			selection.Note(filepath.Join(before.Root, filepath.FromSlash(f.Path)))
			continue
		}
		path := f.Path
		if f.OldPath != "" {
			path = f.OldPath
			selection.Note(filepath.Join(before.Root, filepath.FromSlash(f.Path)))
		}
		p := filepath.Join(before.Root, filepath.FromSlash(path))
		if selection.Select(p) {
			selected = append(selected, p)
		}
	}
	selection.NoteOmitted(before.Root, before.Omitted)
	baseResult, err := analyzer.AnalyzeReviewAt(baseConfig, selected, before.Root, headResult.GeneratedAt)
	if err != nil {
		return nil, err
	}
	selection.ApplyTo(baseResult)
	beforeReport := report.NewSnapshot(baseResult, baseConfig)
	beforeReport.Review = before // Both analyses are limited to selected Git paths.
	afterReport := report.NewSnapshot(headResult, headConfig)
	afterReport.Review = head
	return report.Compare(&beforeReport, &afterReport)
}
