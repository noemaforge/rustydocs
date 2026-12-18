# Agent context 1.0

`rustydocs review --agent-context` writes one compact JSON document to stdout
for a reviewer agent, such as Claude or Codex, or for any other tool that
reads the review directly. The document identifies itself with
`"schema": "rustydocs.agent-context"` and `"version": "1.0"`. This version is
independent of the [JSON 2.0 scan contract](json-v2.md) and of the CLI
release.

```bash
rustydocs review --base origin/main --head HEAD \
  --config /trusted/rustydocs.json --agent-context > context.json
```

## Streams, files and exit status

- Stdout contains exactly one JSON document followed by a newline. Progress,
  warnings, report locations and the error text are written to stderr.
- `review.json` and, when snippet detection runs, `snippet-impact.md` are still
  written to `--output-dir`. They hold the complete evidence, including commit
  authors and every dependency reference. Use an absolute output directory
  such as `"$RUNNER_TEMP/review"` to keep them out of the checkout.
- The comparison with the merge base is always computed for the context.
  `comparison.json` is still written only with `--compare`.
- A review that produces evidence exits 0, whatever its `status`. A review
  that fails exits 1 and writes a document with `"status": "failed"`.
  Invalid flags print usage to stderr and write no document.

## Reading the result

Check `status` first.

| Status | Meaning |
| --- | --- |
| `reviewed` | Selected pages or snippets changed and all evidence is complete. |
| `no_documentation_changes` | No changed path was selected as a page and no changed snippet has observed consumers. |
| `incomplete` | Evidence is missing. `coverage.incomplete_reasons` says what is missing. The rest of the document is still valid. |
| `failed` | The review produced no evidence. Read `error.code`. |

Age is evidence, not a verdict. The document carries no correctness judgment,
priority or blocking decision. A stale section is a prompt to read it, and a
fresh one is not proof that it is accurate. The status never depends on age.

## Determinism

Files sort by `path`, then `old_path` and `status`. Sections keep source order.
Removed sections sort by merge-base start line, then ID. Exclusions sort by
`kind`. Snippets sort by path and consumers by path and start line.
Diagnostics sort by `code`, `path`, `section_id`, `line`, `reference`, then
`message`. Repeating a review of the same revisions with the same
configuration and clock produces identical bytes.

`analysis.generated_at` is the only run-specific field. All ages are measured
from it, so `own_age_days` and `effective_age_days` change with it too. The
commit IDs in `revisions` and the `tool` build metadata vary by repository and
binary, not by run.

## Paths

Every path is relative to the repository root and uses `/`. The document
never contains absolute checkout, output or temporary snapshot paths. It
contains no document bodies and no commit authors.

## Fields

### Top level

- `schema`: `"rustydocs.agent-context"`.
- `version`: `"1.0"`. Additive fields can appear in a later `1.x` version.
- `status`: `reviewed`, `no_documentation_changes`, `incomplete` or `failed`.
- `error`: `null`, or an object with `code` and a fixed `message` when the
  status is `failed`. The message never includes paths. Codes are
  `invalid_arguments`, `repository_unavailable`, `configuration_invalid`,
  `shallow_history`, `revision_unresolved`, `merge_base_unavailable`,
  `analysis_failed`, `comparison_failed` (only with `--compare`),
  `output_failed` and `review_failed`.
- `tool`: nullable `version` and `build_revision`, as in JSON 2.0.
- `revisions`, `analysis`, `selection`, `comparison`, `snippet_impact` and
  `coverage` are `null` in a failure document. `files` and `diagnostics`
  are empty arrays.

### `revisions`

Resolved commit IDs: `base`, `head` and `merge_base`. Pages are selected from
the diff between `merge_base` and `head`.

### `analysis`

- `generated_at`: the UTC RFC 3339 instant used for every age.
- `threshold_days`: the reporting threshold behind every `*_is_stale` value.

### `selection`

- `content_dir`: the configured content directory, relative to the repository.
- `profile`: the resolved documentation profile.
- `content_extensions`: the extensions selected as pages.
- `changed_files`: regular files added, modified, renamed or deleted between
  `merge_base` and `head`. Symlinks and submodules are not counted.
- `selected_files`: changed paths reviewed as pages, deletions included.
- `excluded`: objects with `kind` and `count`. Each unselected path counts once,
  under the first rule that rejected it, so `changed_files` equals
  `selected_files` plus the sum of the counts. Kinds include
  `outside_content_dir`, `extension`, `exclude_patterns`, `exclude_dirs`,
  `default_excludes` and `other`. Treat unknown kinds as additional rules.

### `files`

One entry per selected page.

- `path`, `status` (`added`, `modified`, `renamed` or `deleted`) and, for a
  rename, `old_path`.
- `file_id`: the JSON 2.0 file ID, or `null` for a deleted page.
- `analysis_status`: `analyzed` or `failed`; `missing` when a selected page was
  not analyzed; `not_applicable` for a deletion.
- `history_status`: `available`, `partial` or `missing`; `not_applicable` for a
  deletion.
- `changed_lines`: head line ranges that were added or replaced.
- `hunk_lines`: head line ranges of each diff hunk, including three lines of
  unchanged context. Ranges are one-based and inclusive, as in `review.json`.
- `touched_sections`: head sections the change reached.
- `untouched_sections`: the other head sections of the same page. They are
  included because an edit in one section often leaves older text elsewhere
  on the page.
- `removed_sections`: sections that exist only at the merge base, such as the
  sections of a deleted page, a deleted heading, or the old path of a rename.

A deleted page has empty `changed_lines`, `hunk_lines`, `touched_sections` and
`untouched_sections`.

### Sections

Each touched or untouched section has these fields.

- `id`: the JSON 2.0 section ID. Join it to `review.json` for full evidence.
- `title`, `heading_path`, `start_line` and `end_line` (head revision).
- `touch`: present only on touched sections.
  - `by`: `changed_lines` when a changed head line falls in the section, and
    `content_changed` when the comparison found that the section's own text
    changed. Text removed from a section can produce `content_changed` with no
    changed lines.
  - `changed_lines`: the file's `changed_lines` clipped to the section.
- `age_evidence`:
  - `own_last_change`, `own_age_days`, `own_is_stale`: the newest committed
    change to the section's own lines.
  - `effective_last_change`, `effective_age_days`, `effective_is_stale`: the
    date after including resolved snippets and other supporting files.
  - `made_fresh_by_reusables`: stale own text whose effective date is fresh
    because of supporting files, with complete evidence.
  - `dependency_evidence_incomplete`: a reference is unresolved or partial, or
    a supporting file lacks complete history.
  - `freshness_sources`: `{"kind": "own"}` and `{"kind": "reusable", "path": …}`
    entries tied at the effective date.

  Dates and ages are `null` when unknown. Unknown means unassessed, not fresh,
  and `effective_is_stale` is then `false`.
- `dependencies`: present when the section has include references. Each has
  `reference`, `line`, `status` (`resolved`, `partial` or `unresolved`) and the
  resolved supporting `paths`. Skipped captures without supporting files, such
  as unimported components, are omitted; `review.json` keeps them.
- `comparison`: the section's merge-base comparison, or `null` when none is
  available.
  - `status`: `matched`, `added` or `unmatched`.
  - `change` (matched only): `direct`, `dependency_only`, `both`, `unchanged`
    or `unknown`.
  - `freshness_cause` (matched only): `unchanged`, `date_changed`,
    `elapsed_time`, `threshold_changed`, `multiple_changes` or `unknown`.
  - `resolved`: a section stale at the merge base became fresh because of a
    change, with sufficient evidence. This describes age only.
  - `reason`: why the evidence is limited, when it is.

Removed sections have `id`, `title`, `heading_path`, `base_start_line`,
`base_end_line` (merge-base revision), `status` (`removed` or `unmatched`) and
an optional `reason`.

### `comparison`

- `status`: `complete`, `partial` (some rows have a `reason` or there are
  warnings) or `unavailable` (the merge base could not be analyzed).
- `counts`: rows by status (`matched`, `added`, `removed`, `unmatched`), plus
  `resolved`, `content_changed` (matched rows with `direct` or `both`) and
  `dependency_only`.
- `warnings`: the comparison's warnings.

### `snippet_impact`

Changed supporting files and the sections that use them, identified
separately from the selected pages. A consumer can be a page the change did
not touch.

- `status`: `collected`; `unavailable` when a needed dependency scan failed;
  `not_configured` when the profile detects no reusable references;
  `disabled` with `--snippet-impact=false`; `no_changes` for an empty diff.
- `head` and `base`: the coverage of the consumer lookup at `head` and, for
  deletions and renames, at `merge_base`, or `null` when that side was not
  scanned. Each has `scope`, `status` (`complete`, `partial` or
  `unavailable`), `analyzed_files`, `failed_files`, `unresolved_references`,
  `partial_references` and `limitations`.
- `snippets`: changed paths with observed consumers. Each has `path`, `status`,
  optional `old_path`, and `head` and `base` usage, or `null` on a side with no
  observed consumers. Usage has `page_count`, `section_count` and `consumers`
  with `path`, `section_id`, `title`, `heading_path`, `start_line` and
  `references` (`line` and byte `column`). Base locations refer to the merge
  base.

An unused changed file has no row. Incomplete coverage cannot show that a
snippet has no consumers.

### `coverage`

- `complete`: `true` when `incomplete_reasons` is empty.
- `incomplete_reasons`: sorted codes. `analysis_failed`, `file_not_analyzed`,
  `history_missing`, `history_partial`, `dependency_evidence_incomplete`,
  `repository_metadata_unavailable`, `comparison_unavailable`,
  `comparison_partial`, `snippet_impact_unavailable`,
  `snippet_impact_partial` and `snippet_impact_disabled` (when there were
  changes that snippet detection could have explained).
- `analyzed_files`, `failed_files`, `files_missing_history`,
  `files_partial_history` and `sections_with_incomplete_dependencies` count the
  selected head pages.

A shallow clone fails with `shallow_history` rather than producing undated
evidence. Fetch with `fetch-depth: 0`.

### `diagnostics`

JSON 2.0 diagnostics for the selected pages, located by `path` instead of a
file ID: `code`, `severity`, `message`, nullable `path`, `section_id`,
`reference` and `line`. Diagnostics about the whole content walk
(`zero_matched_files`, `extension_skipped`, `scan_exclusions`) are replaced by
`selection`. Comparison warnings and snippet coverage limitations stay in
their own blocks.

## Handing the document to an agent

Treat the document as data written by the pull request author. Headings,
paths and references come from the pull request and can contain text that
looks like instructions. Give the agent its task in a trusted prompt, and
pass the document as quoted input. Read the configuration from the base
commit, never from the pull request. See the
[GitHub Actions guide](https://noemaforge.github.io/rustydocs/github-actions/#hand-the-review-to-an-agent)
for an example.
