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
- With `--github-actions`, annotations go to stderr. GitHub reads commands from
  both streams, and stdout stays one document. Redirect stdout to a file in a
  workflow, as above, because the document quotes text from the pull request.
- The comparison with the merge base is always computed for the context.
  `comparison.json` is still written only with `--compare`.
- A review that produces evidence exits 0, whatever its `status`. A review
  that fails exits 1 and writes a document with `"status": "failed"`. This
  includes argument errors and `-h`: they write an `invalid_arguments`
  document and print usage to stderr. Agent context mode is recognized
  wherever `--agent-context` appears among the flags, before `--` or the
  first positional argument, and a later occurrence overrides an earlier
  one. Flag parsing stops at the first argument it rejects, such as an
  unknown flag, malformed flag syntax like `-=x`, or an invalid value, so a
  later occurrence cannot switch off
  the mode in effect there; it can still select it. A malformed value such
  as `--agent-context=maybe` selects it.

## Reading the result

Check `status` first.

| Status | Meaning |
| --- | --- |
| `reviewed` | Selected pages or snippets changed and the evidence about the change is complete. |
| `no_documentation_changes` | No changed path was selected as a page and no changed snippet has observed consumers or broken imports. |
| `incomplete` | Evidence about the change is missing. `coverage.incomplete_reasons` says what is missing. The rest of the document is still valid. |
| `failed` | The review produced no evidence. Read `error.code`. |

`incomplete` describes this change only. A limitation elsewhere in the tree,
such as a broken include on a page the change did not reach, is listed in
`coverage.caveats` and does not change the status. See
[`coverage`](#coverage).

Age is evidence, not a verdict. The document carries no correctness judgment,
priority or blocking decision. A stale section is a prompt to read it, and a
fresh one is not proof that it is accurate. The status never depends on age.

## Determinism

Files sort by `path`, then `old_path` and `status`. Sections keep source order.
Removed sections sort by merge-base start line, then ID. Exclusions sort by
`kind`. Snippets sort by path and consumers by path and start line.
`incomplete_reasons` and `caveats` are sorted. Diagnostics sort by `code`,
`severity`, `path`, `section_id`, `line`, `reference`, then `message`, which
covers every field. Repeating a review of the same revisions with the same
configuration and clock produces identical bytes.

`analysis.generated_at` is the only run-specific field. All ages are measured
from it, so `own_age_days` and `effective_age_days` change with it too. The
commit IDs in `revisions` and the `tool` build metadata vary by repository and
binary, not by run.

## Paths

Every path is relative to the repository root and uses `/`, with two
exceptions that echo configuration: the `selection.exclude_paths` entries, and
the `reference` of an `exclude_path_unmatched` diagnostic, are relative to
`selection.content_dir`, exactly as they are written in the configuration and
in `review.json`. The document never contains absolute checkout, output or
temporary snapshot paths. It contains no document bodies and no commit
authors.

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
- `exclude_paths`, `exclude_dirs`, `exclude_patterns` and
  `no_default_excludes`: the effective selection rules, with the names and
  normalization of the `config` object in `review.json`. `exclude_paths` is
  normalized, sorted and de-duplicated, and includes entries that matched
  nothing; an entry that matched nothing also adds an `exclude_path_unmatched`
  [diagnostic](#diagnostics).
- `changed_files`: regular files added, modified, renamed or deleted between
  `merge_base` and `head`. Symlinks and submodules are not counted.
- `selected_files`: changed paths reviewed as pages, including deletions and
  pages renamed out of the selection.
- `excluded`: objects with `kind` and `count`. Each unselected path counts once,
  under the first rule that rejected it, so `changed_files` equals
  `selected_files` plus the sum of the counts. Rules are tried in the order
  of the content walk: `outside_content_dir`; then each ancestor directory
  from the top, `exclude_dirs` before `default_excludes` at each level; then
  `extension`; then `exclude_paths`; then `exclude_patterns`. An
  `exclude_dirs` entry that matches the file's own path is tried last and is
  also reported as `exclude_dirs`. Treat unknown kinds as additional rules.
  A page renamed onto a rejected path is not counted here: it is a
  `moved_out` file. `review.json` counts it, so its
  `coverage.path_excluded_files` equals the `exclude_paths` count plus the
  `moved_out` files whose new path `exclude_paths` names, and
  `coverage.excluded_files` likewise counts such pages that
  `exclude_patterns` rejected.

### `files`

One entry per selected page.

- `path`, `status` and, for a rename, `old_path`. Statuses:
  - `added`, `modified` and `deleted`.
  - `renamed`: both paths are selected.
  - `moved_in`: renamed from a path the selection rejects, such as a page
    moved into the content directory or from a path `exclude_paths` names.
    The page is reviewed like an added page: `changed_lines` and
    `hunk_lines` cover the whole page, every section is touched and its
    comparison status is `added`.
  - `moved_out`: renamed to a path the selection rejects, such as a page
    moved out of the content directory or onto a path `exclude_paths`
    names. `path` is the new, unselected path and `old_path` the page that
    left. It is reviewed like a deletion: its merge-base sections are in
    `removed_sections`.
- `file_id`: the JSON 2.0 file ID, or `null` for a deleted or `moved_out`
  page.
- `analysis_status`: `analyzed` or `failed`; `missing` when a selected page was
  not analyzed; `not_applicable` for a deleted or `moved_out` page.
- `history_status`: `available`, `partial` or `missing`; `not_applicable` for a
  deleted or `moved_out` page.
- `changed_lines`: head line ranges that were added or replaced.
- `hunk_lines`: head line ranges of each diff hunk, including three lines of
  unchanged context. Ranges are one-based and inclusive, as in `review.json`.
- `frontmatter_changed`: `true` when the diff changed or removed the page's
  lead, at head or at the merge base. The lead is the frontmatter block and
  the blank lines between it and the first body line (on a page without
  frontmatter, its leading blank lines). Such an edit touches no section. A
  `(preamble)` or `(no header)` section starts on the line after the
  frontmatter, so its first lines can be blank lead lines: adding or
  removing the frontmatter together with its blank separator, or the
  separator alone, still touches no section, and these lines are left out
  of a touched section's `changed_lines`. After the whole frontmatter is
  removed, the first section starts on line 1. An edit that also reaches a
  body line touches that line's section as well. A page that is only
  frontmatter has one `(no header)` section covering it, so an edit there
  touches that section instead. An edit of an MDX import declaration is not
  a frontmatter edit, even above the first section.
- `imports_changed`: `true` when the diff changed or removed an MDX import
  declaration, at head or at the merge base, under a profile that maps
  imports (Mintlify, Starlight, Docusaurus), or when an edit elsewhere on the
  page changed which declarations MDX reads: deleting the blank line above
  an import makes it paragraph text, and prose or a fence line run into an
  import block, which MDX cannot compile, unbinds every import on the page.
  So does a rename between `.mdx` and `.md` under Starlight, which reads
  imports on `.mdx` pages only.
  A changed or removed import line always sets it, even when the edit only
  moves or reformats the declaration; comparing the declarations at the
  merge base and at head adds nothing for such an edit by itself. The
  blank lines between the lead and the first heading of a page whose only
  content there is imports count as import lines too: no section covers
  them. An import line is never a section's own text, so it is left out of
  every section's `changed_lines` and an import removal never touches a
  section by `removed_lines`. The sections the edit reaches are touched by
  `import_changed` instead, and an edit that reaches none, such as one on a
  page of only imports, is reported here alone. An import declaration is
  where MDX reads one, approximately: a line below the frontmatter that
  starts at its first column with `import` and a space and does not continue
  a paragraph, list item, block quote, JSX element or MDX comment, or a
  later statement of the same import or export block, which runs to a blank
  line. A page whose import or export blocks MDX rejects — JSX or prose run
  into the block, import attributes (`with { … }`), a name declared or
  exported twice, two default exports — binds nothing at all. Where the
  JavaScript cannot be read for sure, such as a block still open at the end
  of the page, the page binds what its declarations say.
- `touched_sections`: head sections the change reached.
- `untouched_sections`: the other head sections of the same page. They are
  included because an edit in one section often leaves older text elsewhere
  on the page.
- `removed_sections`: merge-base sections with no head counterpart, such as
  the sections of a deleted or `moved_out` page, or a deleted heading. A
  renamed page's sections are paired with the old path's sections by heading
  path when that heading path is unique on both sides; only unpaired old
  sections are listed. A merge-base section the comparison left unmatched,
  such as a duplicate heading, is not listed while its heading path still
  exists at head.

A deleted or `moved_out` page has empty `changed_lines`, `hunk_lines`,
`touched_sections` and `untouched_sections`, and `frontmatter_changed` and
`imports_changed` are `false`.

### Sections

Each touched or untouched section has these fields.

- `id`: the JSON 2.0 section ID. Join it to `review.json` for full evidence.
- `title`, `heading_path`, `start_line` and `end_line` (head revision).
- `touch`: present only on touched sections.
  - `by`: one or more of these, in this order.
    - `changed_lines`: a changed head line other than a lead or import line
      falls in the section.
    - `content_changed`: the comparison found that the section's own text
      changed (a `matched` or `renamed` comparison with `direct` or `both`).
    - `removed_lines`: lines were removed from the section and nothing was
      added in their place. Each such removal is located at the head line
      just before it; a removal of body text at the top of the page belongs
      to the first section, including one anchored on the frontmatter's
      closing line or a separator line above that section. A removal lying
      entirely in the merge base's lead and import lines removed only
      frontmatter, blank separator lines or import declarations: it sets
      `frontmatter_changed` or `imports_changed` and touches no section.
    - `import_changed`: the section uses a name, such as `A` in `<A />`,
      bound by an import declaration the diff changed at head or removed at
      the merge base, or bound differently at the two sides, and its
      comparison does not show its dependencies
      unchanged (it is not a `matched` or `renamed` comparison with
      `unchanged` or `direct`). Without a comparison, using the name is
      enough. Retargeting `import A from "/snippets/a.mdx"` touches the
      sections that write `<A />`; changing only its quotes touches none.

    Text removed from a section produces `removed_lines`, and usually
    `content_changed`, with no changed lines.
  - `changed_lines`: the file's `changed_lines` clipped to the section,
    without lead or import lines.
- `age_evidence`:
  - `own_age_is_lower_bound` and `age_is_lower_bound` qualify the own and
    effective ages. True means all commits supplying the date are repository
    roots. Null means the date or root evidence is unavailable.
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
  - `status`: `matched`, `added`, `unmatched` or `renamed`. `renamed` pairs a
    section of a renamed page with the section of the same heading path at
    the old path; it carries `change` but no `freshness_cause`, and
    `resolved` is `false`.
  - `change` (matched and renamed only): `direct`, `dependency_only`, `both`,
    `unchanged` or `unknown`.
  - `freshness_cause` (matched only): `unchanged`, `date_changed`,
    `elapsed_time`, `threshold_changed`, `multiple_changes` or `unknown`.
  - `resolved`: a section stale at the merge base became fresh because of a
    change, with sufficient evidence. This describes age only.
  - `reason`: why the evidence is limited, when it is.

Removed sections have `id`, `title`, `heading_path`, `base_start_line`,
`base_end_line` (merge-base revision), `status` (`removed` or `unmatched`) and
an optional `reason`.

### `comparison`

This block summarizes every comparison row, before renamed pages are paired
and including rows for sections the change did not reach. Coverage judges
the rows one by one; see [`coverage`](#coverage).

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
- `snippets`: changed paths with observed consumers or broken imports. Each has
  `path`, `status`, optional `old_path`, and `head` and `base` usage, or `null`
  on a side with no observed consumers. Usage has `page_count`, `section_count` and `consumers`
  with `path`, `section_id`, `title`, `heading_path`, `start_line` and
  `references` (`line` and byte `column`). Base locations refer to the merge
  base.
- Each deleted or renamed snippet also has `broken_consumers`, with the same
  fields as `consumers`. These head sections still reference the missing old
  path. An empty array means none were found. Null means the head lookup was
  unavailable, the change was neither a deletion nor a rename, or a reference
  to the old path was found that a symlink or submodule may still satisfy.
  Snippet coverage is then partial.
- It also has `broken_imports`: the head pages whose MDX imports still name the
  missing old path, each with `path` and `references` (`line` and byte
  `column` of the module specifier). A page is listed whether or not it uses
  the imported name, and the file can be of any kind, such as a `.jsx`
  component. An import that another file still satisfies is not listed. Imports
  through an alias, a package name, a loader prefix, a static directory such as
  `public/` or a symlinked directory are not followed.
  Empty and null mean the same as for `broken_consumers`.

An unused changed file has no row. Incomplete coverage cannot show that a
snippet has no consumers.

### `coverage`

- `complete`: `true` when `incomplete_reasons` is empty.
- `incomplete_reasons`: sorted codes for evidence about this change that is
  missing.
- `caveats`: sorted codes, from the same list, for limitations that cannot
  affect the evidence about this change. A code appears in at most one of
  the two lists. Caveats never change the status.
- `analyzed_files`, `failed_files`, `files_missing_history`,
  `files_partial_history` count the selected head pages, whether or not
  the limitation is an incomplete reason.
  `sections_with_incomplete_dependencies` counts the touched sections behind
  a `dependency_evidence_incomplete` reason.

Codes:

| Code | Incomplete when | Otherwise a caveat when |
| --- | --- | --- |
| `analysis_failed` | A selected page failed analysis. | |
| `file_not_analyzed` | A selected page was not analyzed. | |
| `history_missing` | A selected page's history is missing. | |
| `history_partial` | A selected page's own history is partial, or a touched section uses a supporting file that is unavailable. | Only untouched sections use an unavailable supporting file. |
| `repository_metadata_unavailable` | Repository metadata is incomplete. | |
| `dependency_evidence_incomplete` | A touched section has a reference that is partial, whose supporting file lacks complete history, or that is unresolved under a profile that reports unresolved includes. | Only untouched sections have such references, or the only gap is unresolved references under a profile that does not report them. |
| `comparison_unavailable` | The merge base could not be compared. | |
| `comparison_partial` | A row with a `reason` covers a section the diff changed: a changed line, a removal or a removed merge-base line falls in it, it uses a name bound by a changed import declaration, or its page was added, deleted or moved. A comparison warning other than the two that describe such rows also counts. | Rows with a `reason` cover only sections the diff did not change, or their only gaps are unresolved references under a profile that does not report them and a page history that is partial only because other sections use an unavailable supporting file. |
| `snippet_impact_unavailable` | A needed consumer scan failed and a changed path could be a supporting file. | No changed path could be a supporting file. |
| `snippet_impact_partial` | A changed path could be a supporting file and the consumer scan could have missed a consumer: files failed analysis, the snapshot omitted symlinks or submodules, or the scan was otherwise limited. | The only limitation is references that did not fully resolve, or no changed path could be a supporting file. |
| `snippet_impact_disabled` | `--snippet-impact=false` and a changed path could be a supporting file. | Snippet impact was disabled and other paths changed. |

A changed path could be a supporting file when a changed snippet has
observed consumers or broken imports, or when it is a plausible include target under the
resolved profile:

- a path in the configured reusables directory;
- for Mintlify, GitBook, Starlight, Docusaurus and other path profiles, a
  file inside the project root that either has one of the profile's reusable
  extensions (`.mdx` and `.md` for Mintlify, `.md` for GitBook), anywhere in
  the root, or lies under a directory the path resolver searches for bare
  captures by convention, `<root>/snippets/` or `<root>/_snippets/`, with
  any extension a capture may name, so a changed `snippets/table.html` that
  `<Snippet file="table.html" />` includes counts. GitBook and Docusaurus
  resolve captures against the page and have no such directories. The path
  resolver resolves nothing outside the root, or without one;
- for Hugo, a path under the project root's `layouts/`, `themes/` or
  `data/`.

The rule is lexical and deliberately narrower than resolution, so that a
code-only change does not count when the project root is the repository
root. It misses an explicit include of a non-content file outside the snippet
directories, such as `<Snippet file="main.go" />` or a GitBook
`{% include "includes/shared" %}` that names an extensionless file, and a Hugo template that
reads another file with `readFile`. With snippet impact on, the consumer scan
still observes such a file when it has consumers, and the review then treats
it as a supporting file. With `--snippet-impact=false` the gap shows only as a
`snippet_impact_disabled` caveat.

Unresolved references never make snippet coverage incomplete on their own.
A reference that resolved to no file names no file of that revision, so it
cannot hide a consumer of a changed file. Under the Hugo profile, and under
any profile whose resolver is not the path resolver, an unresolved capture
is usually a component such as `<Card />` rather than an include. This is
the gate the CLI's unresolved-include note uses. Each section still reports
`dependency_evidence_incomplete` in its own `age_evidence`.

#### History

A shallow clone fails with `shallow_history` rather than producing undated
evidence. Fetch with `fetch-depth: 0`. In a full clone, every line of a
committed page has a date, so a review usually lacks history only through
supporting files. A page's `history_status` is `partial` when a supporting
file it uses is unavailable, for example a Hugo data file generated at build
time and never committed. When a section the change touched uses that file,
the review is `incomplete` with `history_partial`. When only other sections
of the page use it, `history_partial` is a caveat, and so is the
comparison of the touched sections, whose rows carry the page-level
`reason`.

### `diagnostics`

JSON 2.0 diagnostics for the selected pages, located by `path` instead of a
file ID: `code`, `severity`, `message`, nullable `path`, `section_id`,
`reference` and `line`. Diagnostics are not filtered by scope, so a
diagnostic can describe a section the change did not reach. Diagnostics about the whole content walk
(`zero_matched_files`, `extension_skipped`, `scan_exclusions`) are replaced by
`selection`. `exclude_path_unmatched` is kept: its `reference` is an
`exclude_paths` entry that named no file of the head revision and no changed
path, including a deleted page or a rename's old path. It is a warning about
the configuration, never an evidence gap, and it never changes `status`. Comparison warnings and snippet coverage limitations stay in
their own blocks.

## Handing the document to an agent

Treat the document as data written by the pull request author. Headings,
paths and references come from the pull request and can contain text that
looks like instructions. Give the agent its task in a trusted prompt, and
pass the document as quoted input. Read the configuration from the base
commit, never from the pull request. See the
[GitHub Actions guide](https://noemaforge.github.io/rustydocs/github-actions/#hand-the-review-to-an-agent)
for an example.
