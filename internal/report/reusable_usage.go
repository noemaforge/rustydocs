package report

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// DependencyCoverage describes discovery within the configured tree or the
// selected review files. Scan exclusions remain visible in either scope.
type DependencyCoverage struct {
	Scope                string   `json:"scope"`
	Status               string   `json:"status"`
	UnresolvedReferences int      `json:"unresolved_references"`
	PartialReferences    int      `json:"partial_references"`
	SkippedReferences    int      `json:"skipped_references"`
	OmittedTreeEntries   int      `json:"omitted_tree_entries,omitempty"`
	Limitations          []string `json:"limitations"`
	JSONCoverage
}

// DependencyIndex maps each observed supporting file to its consumers.
type DependencyIndex struct {
	Coverage  DependencyCoverage `json:"coverage"`
	Reusables []ReusableUsage    `json:"reusables"`

	rootRepository string
	missing        map[string][]ReusableConsumer
	missingImports map[string][]ReusableImport
}

// MarkOmittedTreeEntries records entries within the configured content scope
// that the pinned review tree did not materialize.
func (index *DependencyIndex) MarkOmittedTreeEntries(count int) {
	if count <= 0 {
		return
	}
	if index.Coverage.OmittedTreeEntries == 0 {
		index.Coverage.limit("Symbolic links or submodule entries in scope could lead to additional consuming pages.")
	}
	index.Coverage.OmittedTreeEntries += count
}

// ReusableUsage uses the same identity and path as the snapshot's reusable.
type ReusableUsage struct {
	ReusableID   string             `json:"reusable_id"`
	RepositoryID *string            `json:"repository_id"`
	Path         string             `json:"path"`
	PageCount    int                `json:"page_count"`
	SectionCount int                `json:"section_count"`
	Consumers    []ReusableConsumer `json:"consumers"`
}

// ReusableConsumer groups all reference occurrences in one section.
type ReusableConsumer struct {
	FileID       string              `json:"file_id"`
	RepositoryID *string             `json:"repository_id"`
	Path         string              `json:"path"`
	SectionID    string              `json:"section_id"`
	Title        string              `json:"title"`
	HeadingPath  []string            `json:"heading_path"`
	StartLine    int                 `json:"start_line"`
	References   []ReferenceLocation `json:"references"`
}

// ReusableImport groups a page's imports of one missing file. An import
// belongs to the page: no section covers it.
type ReusableImport struct {
	FileID       string              `json:"file_id"`
	RepositoryID *string             `json:"repository_id"`
	Path         string              `json:"path"`
	References   []ReferenceLocation `json:"references"`
}

// ReferenceLocation is the captured one-based source line and column.
type ReferenceLocation struct {
	Line   int `json:"line"`
	Column int `json:"column"`
}

// NewDependencyIndex reverses the captured dependency evidence without
// querying Git or accessing the working tree. History can be absent for a
// supporting file whose path was located.
func NewDependencyIndex(scan JSONReport) *DependencyIndex {
	index := &DependencyIndex{
		Coverage: DependencyCoverage{
			Scope: "configured_tree", Status: "complete", Limitations: []string{},
			JSONCoverage: scan.Coverage,
		},
		Reusables: []ReusableUsage{},
		missing:   map[string][]ReusableConsumer{},

		missingImports: map[string][]ReusableImport{},
	}
	for _, repo := range scan.Repositories {
		if repo.Path == "." {
			index.rootRepository = repo.ID
			break
		}
	}
	inventory := make(map[string]JSONReusable, len(scan.Reusables))
	for _, reusable := range scan.Reusables {
		if reusable.ResolutionStatus == "resolved" {
			inventory[reusable.ID] = reusable
		}
	}

	usageByID := map[string]*ReusableUsage{}
	for _, file := range scan.Files {
		imports := map[string][]ReferenceLocation{}
		for _, removed := range file.removedImports {
			imports[removed.Path] = append(imports[removed.Path], ReferenceLocation{Line: removed.Line, Column: removed.Column})
		}
		for path, refs := range imports {
			index.missingImports[path] = append(index.missingImports[path], ReusableImport{
				FileID: file.ID, RepositoryID: file.RepositoryID, Path: file.Path, References: refs,
			})
		}
		for _, section := range file.Sections {
			locations := map[string][]ReferenceLocation{}
			missing := map[string][]ReferenceLocation{}
			for _, dependency := range section.Dependencies {
				loc := ReferenceLocation{Line: dependency.Line, Column: dependency.Column}
				missingSupport := dependency.Status == "resolved" && len(dependency.ReusableIDs) == 0
				for _, id := range dependency.ReusableIDs {
					if _, ok := inventory[id]; !ok {
						missingSupport = true
						continue
					}
					locations[id] = append(locations[id], loc)
				}
				for _, path := range dependency.missingPaths {
					missing[path] = append(missing[path], loc)
				}
				switch {
				case dependency.Status == "unresolved":
					index.Coverage.UnresolvedReferences++
				case dependency.Status == "partial" || missingSupport:
					index.Coverage.PartialReferences++
				case dependency.Status == "skipped":
					index.Coverage.SkippedReferences++
				}
			}
			for id, refs := range locations {
				usage := usageByID[id]
				if usage == nil {
					reusable := inventory[id]
					usage = &ReusableUsage{ReusableID: id, RepositoryID: reusable.RepositoryID, Path: reusable.Name}
					usageByID[id] = usage
				}
				usage.Consumers = append(usage.Consumers, sectionConsumer(file, section, refs))
			}
			for path, refs := range missing {
				index.missing[path] = append(index.missing[path], sectionConsumer(file, section, refs))
			}
		}
	}

	for _, usage := range usageByID {
		pages := map[string]struct{}{}
		for _, consumer := range usage.Consumers {
			pages[consumer.FileID] = struct{}{}
		}
		usage.PageCount = len(pages)
		usage.SectionCount = len(usage.Consumers)
		sortConsumers(usage.Consumers)
		index.Reusables = append(index.Reusables, *usage)
	}
	slices.SortFunc(index.Reusables, func(a, b ReusableUsage) int {
		return cmp.Or(cmp.Compare(b.PageCount, a.PageCount), cmp.Compare(b.SectionCount, a.SectionCount),
			cmp.Compare(a.Path, b.Path), cmp.Compare(a.ReusableID, b.ReusableID))
	})
	for _, consumers := range index.missing {
		sortConsumers(consumers)
	}
	for _, imports := range index.missingImports {
		slices.SortFunc(imports, func(a, b ReusableImport) int {
			return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(optionalID(a.RepositoryID), optionalID(b.RepositoryID)))
		})
	}
	index.Coverage.qualify(scan)
	return index
}

func (c *DependencyCoverage) limit(reason string) {
	c.Status = "partial"
	c.Limitations = append(c.Limitations, reason)
}

func (c *DependencyCoverage) qualify(scan JSONReport) {
	if scan.Review != nil {
		c.Scope = "changed_files"
		c.limit("Only files selected for review were scanned.")
	}
	if scan.Config.FileLevelOnly {
		c.limit("Section-level dependency detection was disabled.")
	}
	if len(scan.Config.Reusables.Patterns) == 0 && !scan.Config.Reusables.ImportMap {
		c.limit("Reusable reference detection was not configured.")
	}
	if c.FailedFiles > 0 {
		c.limit("Some files could not be analyzed.")
	}
	if c.UnresolvedReferences > 0 || c.PartialReferences > 0 {
		c.limit(limitationReferences)
	}
}

// limitationReferences is the one limitation that cannot hide a consumer of
// a file present in the scanned tree. A reference that resolved to no file
// names no file of that revision, and a partial reference still records the
// files it resolved to.
const limitationReferences = "Some references could not be fully resolved."

// mayHideConsumers reports whether a consumer of a file in the scanned tree
// could be missing from the index: the scan was unavailable, or limited by
// anything other than references that did not fully resolve.
func (c DependencyCoverage) mayHideConsumers() bool {
	if c.Status == "unavailable" {
		return true
	}
	for _, limitation := range c.Limitations {
		if limitation != limitationReferences {
			return true
		}
	}
	return false
}

// coverageDescription keeps the scope, resolution gaps, and exclusions
// visible when readers see only the consumer counts.
func coverageDescription(c DependencyCoverage) string {
	scope := "configured tree"
	if c.Scope == "changed_files" {
		scope = "selected review files"
	}
	text := fmt.Sprintf("Coverage %s within the %s", c.Status, scope)
	if c.Status != "unavailable" {
		text += fmt.Sprintf(" (%d files analyzed, %d failed, %d unresolved references, %d partial, %d skipped)",
			c.AnalyzedFiles, c.FailedFiles, c.UnresolvedReferences, c.PartialReferences, c.SkippedReferences)
	}
	text += "."
	if c.ExcludedFiles+c.PathExcludedFiles+c.GitIgnoredFiles+c.ExtensionSkippedFiles+c.DefaultPrunedDirectories+c.ExcludedDirectories > 0 {
		text += fmt.Sprintf(" Scope omitted %d excluded files, %d Git-ignored files, %d files with other documentation extensions, and %d pruned directories.",
			c.ExcludedFiles+c.PathExcludedFiles, c.GitIgnoredFiles, c.ExtensionSkippedFiles, c.DefaultPrunedDirectories+c.ExcludedDirectories)
	}
	if c.OmittedTreeEntries == 1 {
		text += " The pinned review snapshot omitted 1 Git tree entry."
	} else if c.OmittedTreeEntries > 1 {
		text += fmt.Sprintf(" The pinned review snapshot omitted %d Git tree entries.", c.OmittedTreeEntries)
	}
	if len(c.Limitations) > 0 {
		text += " " + strings.Join(c.Limitations, " ")
	}
	return text
}

func sectionConsumer(file JSONFile, section JSONSection, refs []ReferenceLocation) ReusableConsumer {
	slices.SortFunc(refs, func(a, b ReferenceLocation) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column))
	})
	return ReusableConsumer{
		FileID: file.ID, RepositoryID: file.RepositoryID, Path: file.Path,
		SectionID: section.ID, Title: section.Title, HeadingPath: nonnil(section.HeadingPath),
		StartLine: section.StartLine, References: slices.Compact(refs),
	}
}

func sortConsumers(consumers []ReusableConsumer) {
	slices.SortFunc(consumers, func(a, b ReusableConsumer) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(optionalID(a.RepositoryID), optionalID(b.RepositoryID)),
			cmp.Compare(a.StartLine, b.StartLine), cmp.Compare(a.SectionID, b.SectionID))
	})
}
