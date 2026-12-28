---
title: Troubleshooting
description: Diagnose zero results, missing Git history, unresolved references and unexpectedly fresh sections.
---
## No files matched

Read the profile and extension list in the terminal. The fallback Markdown profile skips `.mdx`. Check that your working directory contains the expected files.

```bash
git ls-files -- docs
rustydocs --content-dir docs --extensions .md,.mdx
```

If pages are still missing, compare with `--no-default-excludes`. Explicit exclusions still apply. Check `coverage.pruned_directory_names`, `coverage.skipped_extensions` and `coverage.path_excluded_files` in the [JSON report](../json/). A review uses only the configuration you pass it, so a page excluded by the weekly configuration is still reviewed unless the review configuration also lists it.

## A section has an unknown age

Pick a file from the diagnostic and check it from the repository root.

```bash
git rev-parse --is-inside-work-tree
git rev-parse --is-shallow-repository
git log -1 -- docs/setup.md
git blame -- docs/setup.md
```

Check that you have the right checkout, that the file is committed, and that Git can read it. Uncommitted lines have no committed timestamp. A partial result can contain dates for some lines and missing evidence for others.

If the repository is shallow, run `git fetch --unshallow`. In GitHub Actions, set `fetch-depth: 0`. In Docker, mount the whole checkout including Git metadata as described in [Installation](../installation/#docker).

If the scan warns that `git blame` failed, the stale count may be too low, because the affected sections have no date of their own. The warning quotes Git's reason for the first file. A common cause is a `blame.ignoreRevsFile` setting that names a file the repository does not have. Find it with `git config --show-origin --get-all blame.ignoreRevsFile`.

## The report looks too fresh

Inspect `own_last_change` and `effective_last_change` in the JSON. A single recent edit can refresh a long section. Try `--paragraph-level` for a finer view. If a shared file supplied the newest date, check `freshness_sources` and review both the source and surrounding text.

A commit that only reformats pages also makes them look fresh. List its full hash in `.git-blame-ignore-revs` at the repository root, one hash per line. Rustydocs then dates the lines by the commits before it, and so does `git blame` in Git 2.98 or later. To turn the file off, set `blame.ignoreRevsFile` to an empty value.

## A shared file is missing

Check the selected profile, the exact spelling of the path, and the project root. Some aliases and code imports are intentionally skipped. Files outside the permitted root can be rejected. See [shared content](../includes/) for the forms each profile recognizes.

## The scan is slow

Check whether the content directory includes generated pages or old versions of your docs. Narrow the content directory, exclude unneeded trees, or use `--workers 4` to limit concurrent Git processes on a busy runner. Use `--file-level-only` only when you can skip section results.
