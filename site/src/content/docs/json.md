---
title: JSON reference
description: Query schema 2.0, review scan coverage, and understand section identities, dates and reusable dependencies.
---
`stale-docs.json` contains every analyzed section, including fresh and unknown sections. The top-level `version` is the schema version, independent of the CLI release.

[View a complete sample report](https://github.com/noemaforge/rustydocs/blob/main/docs/examples/scan-v2.json) or read the [schema and migration guide](https://github.com/noemaforge/rustydocs/blob/main/docs/json-v2.md).

## Check the scan

```bash
jq '{version, generated_at, coverage, summary, diagnostics}' reports/stale-docs.json
```

Check `coverage.analyzed_files`, `coverage.failed_files` and `summary.files_missing_history`. Review the `repositories` array for shallow history, and `config` for the effective profile, extensions and thresholds.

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
  | select(.dependencies | length > 0)
  | {title, own_last_change, effective_last_change,
     freshness_sources, dependencies}' reports/stale-docs.json
```

`own_last_change` describes the section's lines. `effective_last_change` includes supporting Git dates. Use `freshness_sources` to identify the contributors to the newest timestamp and `dependencies` to check resolution status. Match reusable IDs against the top-level `reusables` inventory.

## Compare scans

Keep the repository layout and scan settings consistent. Use `id` to match sections and compare `content_fingerprint` and `dependency_fingerprint` separately. A heading rename or a change to how content is split can change a section's identity. Inspect unmatched sections before treating them as new material.

The [schema contract](https://github.com/noemaforge/rustydocs/blob/main/docs/json-v2.md#portability-identity-and-fingerprints) defines how identifiers and fingerprints are constructed.
