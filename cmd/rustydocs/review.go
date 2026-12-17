package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/noemaforge/rustydocs/internal/analyzer"
	"github.com/noemaforge/rustydocs/internal/config"
	"github.com/noemaforge/rustydocs/internal/git"
	"github.com/noemaforge/rustydocs/internal/report"
)

// snapshotPath translates a caller-relative path into the isolated tree and
// rejects paths outside the source repository.
func snapshotPath(cwd, repo, root, value string) (string, error) {
	if value == "" {
		return "", nil
	}
	var err error
	repo, err = filepath.EvalSymlinks(repo)
	if err != nil {
		return "", err
	}
	p := value
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	// Resolve an existing ancestor even for a directory deleted at head.
	p = filepath.Clean(p)
	ancestor := p
	for {
		resolved, resolveErr := filepath.EvalSymlinks(ancestor)
		if resolveErr == nil {
			suffix, relErr := filepath.Rel(ancestor, p)
			if relErr != nil {
				return "", relErr
			}
			p = filepath.Join(resolved, suffix)
			break
		}
		if !os.IsNotExist(resolveErr) {
			return "", resolveErr
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return "", resolveErr
		}
		ancestor = parent
	}
	rel, err := filepath.Rel(repo, filepath.Clean(p))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("path %q is outside the repository", value)
	}
	return filepath.Join(root, rel), nil
}

func runReview(argv []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("rustydocs review", flag.ContinueOnError)
	fs.SetOutput(stderr)
	base := fs.String("base", "", "Base revision (required)")
	head := fs.String("head", "", "Head revision (required)")
	configPath := fs.String("config", "", "Trusted JSON configuration file")
	content := fs.String("content-dir", "", "Content directory relative to the caller")
	output := fs.String("output-dir", "", "Directory for review.json")
	profile := fs.String("profile", "", "Documentation profile")
	extensions := fs.String("extensions", "", "Comma-separated content extensions")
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
	if *output != "" {
		cfg.OutputDir = *output
	}
	if *profile != "" {
		cfg.Profile = *profile
	}
	if *extensions != "" {
		cfg.ContentExtensions = strings.Split(*extensions, ",")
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
	if err := cfg.MapInputPaths(func(p string) (string, error) { return snapshotPath(cwd, repo, rv.Root, p) }); err != nil {
		return err
	}
	if err := cfg.ApplyProfile(); err != nil {
		return err
	}
	cfg.Normalize()
	selected := []string{}
	filtered := make([]git.ReviewFile, 0, len(rv.Files))
	for _, f := range rv.Files {
		p := filepath.Join(rv.Root, filepath.FromSlash(f.Path))
		if !analyzer.ReviewFileIncluded(cfg, p) {
			continue
		}
		filtered = append(filtered, f)
		if f.Status != "deleted" {
			selected = append(selected, p)
		}
	}
	rv.Files = filtered
	if err := rv.PopulateRanges(); err != nil {
		return err
	}
	results, err := analyzer.AnalyzeSelected(cfg, selected)
	if err != nil {
		return fmt.Errorf("unable to analyze review: %w", err)
	}
	v, c, _ := buildInfo()
	results.ToolVersion, results.BuildRevision = reportBuildInfo(v, c)
	out := filepath.Join(cfg.OutputDir, "review.json")
	if err := report.GenerateReviewJSON(results, cfg, out, rv); err != nil {
		return fmt.Errorf("unable to write review report: %w", err)
	}
	fmt.Fprintf(stdout, "Review report generated: %s\n", out)
	return nil
}
