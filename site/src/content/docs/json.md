---
title: JSON reference
description: Query schema 2.0, review scan coverage, understand section identities, dates and reusable dependencies, and hand a review to an agent.
---
`stale-docs.json` contains every analyzed section, including fresh and unknown sections. The top-level `version` is the schema version, independent of the CLI release.

[View a complete sample report](https://github.com/noemaforge/rustydocs/blob/main/docs/examples/scan-v2.json) or read the [schema and migration guide](https://github.com/noemaforge/rustydocs/blob/main/docs/json-v2.md).

## Check the scan

```bash
jq '{version, generated_at, coverage, summary, diagnostics}' reports/stale-docs.json
```

Check `coverage.analyzed_files`, `coverage.failed_files` and `summary.files_missing_history`. Review the `repositories` array for shallow history, and `config` for the effective profile, extensions and thresholds.

`config.exclude_paths` lists the configured entries after normalization, including any that matched nothing, and `coverage.path_excluded_files` counts the files they excluded. An `exclude_path_unmatched` diagnostic names an entry that matched no file.

## List stale sections

This query prints the path, first line, severity and heading for each stale section.

```bash
jq -r '.files[] as $file | $file.sections[]
  | select(.is_stale)
  | [$file.path, .start_line, .severity, .title] | @tsv' reports/stale-docs.json
```

`start_line` and `end_line` are one-based. The file groups its sections and has no single age. Unknown ages are `null`. Filtering them out of a review list does not mean they are fresh.

## Trace a shared change

```bash
jq '.files[].sections[]
  | select(.made_fresh_by_reusables or .dependency_evidence_incomplete)
  | {title, own_age_days, own_age_is_lower_bound, own_is_stale,
     age_days, age_is_lower_bound, is_stale,
     made_fresh_by_reusables, dependency_evidence_incomplete,
     freshness_sources, dependencies}' reports/stale-docs.json
```

`own_age_days` and `own_is_stale` describe the newest committed change to the section's own lines. Both are `null` when that date is unknown. `age_days` and `is_stale` use the effective date, which includes supporting Git dates.

Starting in v0.10.0, `own_age_is_lower_bound` qualifies `own_age_days` and `age_is_lower_bound` qualifies `age_days`. Each flag is `true` if all commits tied for that date are root commits in their respective repositories. A known non-root commit makes the flag `false`. If the date or history is insufficient to decide, the flag is `null`. The flags also appear in each reviewed section's `age_evidence` in agent context.

`made_fresh_by_reusables` identifies stale own content whose effective date falls within the cutoff thanks to reusable content. Match reusable IDs in `freshness_sources` against the top-level `reusables` inventory for each tied path and date. If `dependency_evidence_incomplete` is true, check `dependencies` and `diagnostics` for unresolved references, missing Git history, or uncommitted changes to supporting files. Comparisons preserve omitted fields from earlier 2.0 snapshots.

## Compare scans

Since v0.9.0, compare saved reports from the same project.

```bash
rustydocs compare --before last-week.json --after this-week.json --output comparison.json
```

Use `sections[].change` to see whether a section's own content or a dependency changed.
Read the before and after records to see how its line range and freshness differ.
A heading rename can change a section's ID, and duplicate headings can leave a
match ambiguous. Read the [comparison format](https://github.com/noemaforge/rustydocs/blob/main/docs/json-v2.md#section-comparison) for details.

## Locate a pull request edit

Since v0.9.0, [review mode](../github-actions/#review-only-changed-pages)
writes `review.json`. List the paths and ranges with this query.

```bash
jq '.review.files[] | {path, status, old_path,
    changed_lines: (.changed_lines // []),
    hunk_lines: (.hunk_lines // [])}' reports/review.json
```

Suppose a section spans lines 10–40, the hunk spans 20–26 and the edit is on
line 23. Only line 23 changed. Line 21 is unchanged context, and line 12 is
outside the hunk. Both are still part of the section. All ranges are
one-based and inclusive.

Match each path to `files[].path` to read the full page's sections. A rename
records `old_path`. A deletion lists only the original path and status in
`review.files` because the page no longer exists at the head revision.

## Find consumers of a snippet

Full scans have a `reusable_usage` index. Use the shared file's ID or path to
find its per-section consumers and their reference lines.

```bash
jq '.reusable_usage.reusables[]
    | {path, page_count, section_count}' reports/stale-docs.json
```

In a PR report, find changed supporting files and their consumers in
`snippet_impact.snippets`. The `head` and `base` evidence attach locations
to their respective revisions. Inspect the coverage for each side before
interpreting an empty list as evidence that a file has no consumers.

For a deletion or rename, list the sections that still reference the missing path at the PR head. This query also works on the JSON printed by `review --agent-context`.

```bash
jq '.snippet_impact.snippets[]?
  | select(.status == "deleted" or .status == "renamed")
  | {removed_path: (.old_path // .path), broken_consumers, broken_imports}' reports/review.json
```

Each entry in `broken_consumers` gives the page path, section, heading path, start line and reference locations at the head revision. An empty array means the lookup ran and found none. A null value means the lookup was unavailable. `broken_imports` lists the pages that still import the missing path, with the line and column of each import. It includes pages that no longer use the imported name, and imports of component files such as `.jsx`. It does not follow imports through an alias or a package name. Check head coverage for exclusions and failed files before concluding every page was fixed.

## Hand a review to an agent

Since v0.9.0, `--agent-context` prints a compact review document
for a reviewer agent or script. It is a separate, versioned format, so a
consumer reads stdout without parsing the full report.

```bash
rustydocs review --base origin/main --head HEAD \
  --config /trusted/rustydocs.json --agent-context > context.json
jq '{status, reasons: .coverage.incomplete_reasons,
     touched: [.files[] | {path, sections: [.touched_sections[].heading_path]}]}' context.json
```

Check `status` before reading anything else. `reviewed` means the evidence
about the change is complete, `no_documentation_changes` means no page or
used snippet changed, `incomplete` lists missing evidence in
`coverage.incomplete_reasons`, and `failed` carries an `error.code`.
Limitations that cannot affect this change, such as a broken include on a
page the change did not reach, are listed in `coverage.caveats` and leave the
status unchanged. Each page separates the sections the change
touched from older sections elsewhere on the page. Ages are evidence for the
reviewer and never set the status. `selection` shows the effective selection
rules, including `exclude_paths`, and counts the changed paths each rule
excluded. An `exclude_paths` entry that matched nothing is listed as an
`exclude_path_unmatched` diagnostic.

`review.json` is still written to the output directory. Read the
[agent context reference](https://github.com/noemaforge/rustydocs/blob/main/docs/agent-context.md)
for every field.
