---
title: Release notes
description: What changed in each Rustydocs release and what to check when you upgrade.
---
To upgrade, follow the [installation guide](../installation/) for your platform. The [changelog](https://github.com/noemaforge/rustydocs/blob/main/CHANGELOG.md) lists every change, and [GitHub releases](https://github.com/noemaforge/rustydocs/releases) has the downloads and checksums.

## v0.12.0

### Fail a scan when docs are too stale

Add `--fail-on critical` to make a scan exit with status 3 when a section has that severity, or `--max-stale-sections 20` to allow a fixed number of stale sections. Both are off by default, and the reports are written first. If you set one and Rustydocs cannot trust the ages, such as in a shallow clone, the scan exits with status 1 instead of passing. See [exit statuses](../cli/#automate-a-scan).

### See results on the lines in GitHub

Add `--github-actions` to a scan or a review to get annotations and a job summary without a script. A review warns when a pull request edits a section that was already stale. The edit gives the whole section a new date, so this is the moment to check the text around it. It also reports an error for each page that still uses a file the pull request deleted or renamed. [Annotate lines in GitHub](../github-actions/#annotate-lines-in-github) shows how to add it to a workflow.

### Adjust a review from the command line

`rustydocs review` accepts `--threshold-days` and `--exclude-dirs`, as a scan does.

### Upgrade notes

- If the output directory is inside the content directory, a scan no longer analyzes the reports of the previous run. Your page and section counts can drop.
- A `--content-dir` that is a symlink now works for scans. It used to find no files. A review still needs the path of the real directory.
- Section age alone never fails a review, so `review` does not accept `--fail-on` or `--max-stale-sections`.
- JSON reports stay on schema 2.0 and agent context stays on 1.0, with no new fields.
- Once v0.12.0 is published, set `VERSION` to `0.12.0` in the [example workflow](https://github.com/noemaforge/rustydocs/blob/main/examples/rustydocs.yml) or use `ghcr.io/noemaforge/rustydocs:v0.12.0`.

## v0.11.0

_Released December 28, 2026._

### Moving a snippet no longer makes pages look fresh

If you move or rename a snippet without editing it, the snippet keeps its old date. The sections that use it keep their ages too. Before, one commit that tidied up a snippets folder could make every page using those snippets look freshly updated.

### Reformatting commits are passed over with every Git

List a commit that only reformats pages in `.git-blame-ignore-revs`, and Rustydocs dates the lines by the commits before it. Git reads that file by itself only from version 2.98 on, so a scan on your laptop and one in CI could report different ages. Now both read it.

### A failed `git blame` is reported

When `git blame` fails, the sections of that page have no date and drop out of the stale count. A scan could end with far fewer stale sections and no explanation. It now prints a warning with Git's reason, and the Markdown and HTML reports show how many pages are affected. See [troubleshooting](../troubleshooting/#a-section-has-an-unknown-age).

### Find imports a pull request left behind

When a PR deletes or renames a file, open **Broken imports at head** in `snippet-impact.md`. It lists the pages that still import the old path, including pages that no longer use the imported name and imports of `.jsx` components. Any of them breaks the site build.

### Safer Git calls

Rustydocs turns off Git hooks and ignores Git configuration that comes with the content it scans. Release binaries are built with Go 1.27.5.

### Upgrade notes

- Some ages change without an edit to the page. Sections look older if their snippet was only moved, or if your repository has a `.git-blame-ignore-revs` file and you use Git older than 2.98.
- JSON reports stay on schema 2.0 and agent context stays on 1.0. If your parser rejects unknown fields, allow `broken_imports`.
- Use Git 2.38 or later. An older Git ignores the setting that keeps configuration in the scanned content from being used.
- In the [example workflow](https://github.com/noemaforge/rustydocs/blob/main/examples/rustydocs.yml), set `VERSION` to `0.11.0`. The container image is `ghcr.io/noemaforge/rustydocs:v0.11.0`.

## v0.10.0

_Released December 23, 2026._

### See when Git history limits an age

Suppose you imported your docs into a new repository 200 days ago. If a section still has only its original text, Rustydocs reports **at least 200 days**. The text could be older than the repository. A snippet edited yesterday can still give that section an effective age of one day. [Read the reports](../reports/#when-an-age-is-a-lower-bound) explains how to interpret both ages.

### Find pages that still use a removed snippet

When a PR deletes or renames a snippet, open **Broken consumers at head** in `snippet-impact.md`. You can see which pages still need a fix, including pages the PR added or left untouched. The merge-base list remains available for checking who used the snippet before the change.

### Upgrade notes

- JSON reports stay on schema 2.0 and agent context stays on 1.0. If your parser rejects unknown fields, allow `own_age_is_lower_bound`, `age_is_lower_bound` and `broken_consumers`. See the [JSON examples](../json/#find-consumers-of-a-snippet).
- In the [example workflow](https://github.com/noemaforge/rustydocs/blob/main/examples/rustydocs.yml), set `VERSION` to `0.10.0`. The container image is `ghcr.io/noemaforge/rustydocs:v0.10.0`.

## v0.9.1

_Released December 19, 2026._

This patch fixes how Rustydocs reads MDX imports on Mintlify, Starlight and Docusaurus sites. Rustydocs uses imports to fold a snippet's last change into the sections that use it, and to report snippets that point at missing files. It now finds imports where MDX itself reads them, so fewer broken snippets go unreported and fewer sections get a snippet's date by mistake.

### Imports Rustydocs now finds

- An import with a trailing comment, such as `import Note from '/snippets/note.mdx' // shared`.
- An import on the line after a side-effect import with no `;`, such as `import './styles.css'`.
- A second import after a `;` on the same line, or an import after an `export` statement.
- An import on the first line of a file that starts with a UTF-8 byte order mark.

Each one now dates the sections that use it. If its file is missing, the scan reports it as unresolved instead of skipping it.

### Lines that are no longer read as imports

MDX renders these lines as text, so Rustydocs no longer binds them:

- An indented import.
- An import right below a paragraph line.
- An import inside a list item, block quote, MDX comment or inline code.
- An import inside example code, such as in ``<Code code={`…`} />``.
- An import line in frontmatter.

A page whose import or export block MDX cannot compile binds no imports.

### Headings and fences

- A code fence inside frontmatter, an MDX comment or a multi-line JSX attribute no longer hides the headings after it.
- On MDX profiles, `#` lines inside export blocks, MDX comments and multi-line JSX no longer start sections.

### Pull request reviews

`review --agent-context` now reports an import change even when no import line changed. One example is deleting the blank line above an import, which turns it into paragraph text.

### Upgrade notes

- Most pages report exactly what they did in v0.9.0. Section text and fingerprints change only on pages with the shapes above.
- In the [example workflow](https://github.com/noemaforge/rustydocs/blob/main/examples/rustydocs.yml), set `VERSION` to `0.9.1`. The container image is `ghcr.io/noemaforge/rustydocs:v0.9.1`.

## v0.9.0

_Released December 19, 2026._

Rustydocs can now review a pull request. A weekly scan still finds pages that have aged. `rustydocs review` looks at the pages a pull request changes, reports every section on those pages, and separates the lines that changed from older text around them. A one-line edit can leave outdated instructions three sections down, and the review shows them.

### Review the pages a pull request changes

```bash
rustydocs review --base origin/main --head HEAD --config rustydocs.json
```

The command resolves the base, head and merge-base commits, analyzes the changed pages at the head commit, and writes `review.json`. Sections use the JSON 2.0 format and carry the changed lines and diff hunks from the merge base. Deleted pages are listed without head ranges.

A review with no documentation changes succeeds. Missing revisions, an unavailable merge base, and a shallow clone are errors. Section age alone never fails a review. See [Review a pull request](../cli/#review-a-pull-request) and the [GitHub Actions guide](../github-actions/#review-only-changed-pages), which reads trusted configuration from the base commit.

### Compare sections before and after

Add `--compare` to write `comparison.json`, which matches each section at the merge base with its counterpart at the head and says whether its text, its included snippets, or both changed. `rustydocs compare --before last-week.json --after this-week.json --output comparison.json` does the same for two saved JSON 2.0 scans. See [Compare scans](../json/#compare-scans).

### Own age and snippet freshness

Every report now shows a section's own age, from its committed lines, next to its effective age, which includes the snippets it uses. When a recently updated snippet is the only reason a section looks fresh, the report says so, and it flags sections whose evidence is incomplete. This applies to the JSON, HTML and Markdown reports.

### Pages that use a changed snippet

Full scans index which pages and sections use each snippet. In a review, `snippet-impact.md` lists the consumers of every changed snippet, including pages the pull request did not touch. Pass `--snippet-impact=false` to skip the consumer scan. See [Find consumers of a snippet](../json/#find-consumers-of-a-snippet).

### Exclude exact file paths

`exclude_paths` and `--exclude-paths` skip individual files by their path relative to the content directory:

```json
{
  "exclude_paths": ["index.mdx", "archive/intro.mdx"]
}
```

`index.mdx` skips the root page only, so `guides/index.mdx` is still analyzed. Matching is exact and case-sensitive on every OS. Globs are not expanded, and a backslash is treated as a path separator. Absolute paths, paths that leave the content directory, and directory names are configuration errors. An entry that matches no file produces a note on stderr and an `exclude_path_unmatched` diagnostic, and the run continues.

A review applies only the configuration it loads, so keep separate files when weekly scans and pull request reviews need different selections. See [Exact file paths](../configuration/#exact-file-paths) and [Use separate weekly and pull request selections](../github-actions/#use-separate-weekly-and-pull-request-selections).

### Hand a review to an agent

`rustydocs review --agent-context` prints one compact JSON document to stdout for a reviewer such as Claude or Codex. Notices, warnings and progress go to stderr. The `rustydocs.agent-context` 1.0 document covers:

- Revisions, the effective file selection, and how many changed paths each rule excluded.
- Changed lines and hunks, the sections they touch, and the untouched sections elsewhere on each page.
- Own and effective age evidence, the merge-base comparison, and snippet impact.
- A `status` of `reviewed`, `no_documentation_changes`, `incomplete` or `failed`, with coverage, caveats and diagnostics.

`incomplete` means evidence about the change itself is missing. Gaps elsewhere in the content tree are listed as caveats. The document never assigns a verdict or priority from age, and it contains no page bodies or absolute paths. A failed review, including an argument error, still prints a document with a stable error code. `review.json` is still written.

The [agent context reference](https://github.com/noemaforge/rustydocs/blob/main/docs/agent-context.md) describes every field. [Hand the review to an agent](../github-actions/#hand-the-review-to-an-agent) shows a CI handoff that treats pull request content as data.

### Upgrade notes

- JSON 2.0 reports gain `config.exclude_paths`, `coverage.path_excluded_files` and the `exclude_path_unmatched` diagnostic. These additions are backward compatible, and `rustydocs compare` still accepts snapshots written by earlier versions.
- In the [example workflow](https://github.com/noemaforge/rustydocs/blob/main/examples/rustydocs.yml), set `VERSION` to `0.9.0`. The container image is `ghcr.io/noemaforge/rustydocs:v0.9.0`.
- `review` needs the full Git history of both commits. In GitHub Actions, check out with `fetch-depth: 0`.

## Earlier releases

See the [changelog](https://github.com/noemaforge/rustydocs/blob/main/CHANGELOG.md) for v0.8.0 and earlier.
