# JSON scan contract 2.0

The `version` field is the schema version, independent of the CLI release. A
report is a complete single-run snapshot, not a previous-run comparison or a
review database. No document bodies, remote URLs, credentials or absolute
checkout paths are exported. Keep the working tree stable during an ordinary
scan because Rustydocs reads Git metadata and content without pinning HEAD.

## Pull request reviews

`rustydocs review` writes `review.json` with the same schema version and an
additional `review` object. Its `base`, `head` and `merge_base` are resolved
commit IDs. Selection compares `merge_base` to `head`. Only regular files are
materialized in the temporary head tree. Symlinks and submodules are omitted.

Match `review.files[].path` to `files[].path` by repository-relative path.
The status is `added`, `modified`, `renamed` or `deleted`. Renames include
`old_path`. A deletion keeps its original path and has no head ranges or
top-level file record. An empty selection has two empty file arrays.

For a head file, treat omitted range lists as empty. Each range has one-based,
inclusive `start` and `end` fields. Classify a line in this order.

1. A line in `changed_lines` was added or replaced.
2. A remaining line in `hunk_lines` is unchanged context. Hunks use three
   lines of surrounding context where available.
3. All other lines predate the edit and lie outside its hunks.

A pure rename has no changed lines. Removing text can leave a hunk containing
only unchanged head lines. The top-level `files[].sections` still covers the
full selected page in both cases.

## Reusable usage and PR snippet impact

Full scans include a `reusable_usage` index for machine consumers and a
readable count of consumers in the Markdown and HTML reports. Each index entry
uses the existing `reusable_id`, `repository_id` and repository-relative
`path`. It records distinct `page_count` and `section_count`. Each consumer
has its file ID and path, section ID, title, heading path and the reference
locations. Line and byte column coordinates follow the same conventions as
`dependencies`. Repeated references keep their locations without increasing
the distinct counts. Coverage describes the configured scan scope and any
limits on the available evidence.

In a PR review, `snippet_impact` appears separately from the section scan.
It uses a scan of the configured pinned content tree for dependency references.
It can list pages that are absent from the changed-file review. The `head`
and `base` entries identify the revisions and coverage for the lookup.
Each changed supporting path in `snippets` includes any available consumers
on the head or merge-base side. A rename can include both paths. A deletion
uses the old path and merge-base locations.

For a deletion or rename, `broken_consumers` lists head sections with
unresolved references to the old path, including missing inputs that a
surviving Hugo shortcode still reads. It has the same shape as `consumers`.
Locations identify rendered uses, including uses on new or untouched pages.
The lookup follows resolver precedence when several possible targets disappeared.
An empty array means the scan found none. A null value means the head lookup
was unavailable, the change was neither a deletion nor a rename, or a reference
to the old path was found that a symlink or submodule may still satisfy: one at
that path, above it, or with the same name and another extension. In that last
case head coverage is `partial`.

`broken_imports` lists the head pages whose MDX imports still name the missing
path. Each entry has `file_id`, `repository_id`, `path` and `references`, which
locate the module specifiers. It covers profiles that read MDX imports. A page
is listed whether or not it uses the imported name, and the missing file can be
of any kind, such as a `.jsx` component. An import that another file still
satisfies is not listed. Under the Starlight profile, `./Card.jsx` can name
`Card.tsx`, as in Vite. Imports through an alias, a package name, a loader
prefix, a static directory such as `public/` or a symlinked directory are not
followed, and re-exports (`export … from`) are not listed.
Empty and null mean the same as for `broken_consumers`.

The index includes changed paths with observed consumers or broken imports,
including possibly broken ones that are null, so an unused changed file produces
no impact row.
An unavailable or incomplete index cannot establish that no consumers exist.
`omitted_tree_entries` counts symlinks and submodules in scope that the pinned
review snapshot could not include.

`rustydocs review` writes a readable `snippet-impact.md` alongside the review
JSON when it runs the dependency scan. It uses the effective review profile,
extensions and exclusions. It skips this additional scan for an empty Git
diff, for configurations without reusable patterns, or with
`--snippet-impact=false`. If a skipped run reuses an output directory, Rustydocs
replaces its previous generated impact summary with a note for the current run.

## Section comparison

Pass `--compare` to `rustydocs review` to write `comparison.json` alongside
`review.json`. Both revisions use the effective review settings and the same
analysis time. The before revision is the Git merge base. For weekly reports,
pass two saved JSON 2.0 snapshots from the same project to `rustydocs compare`.

```bash
rustydocs compare --before last-week.json --after this-week.json --output comparison.json
```

The separate comparison format has version `1.0`. Each row contains the
section evidence available on each side, including its path, line range and
dates. Comparisons preserve omitted freshness attribution fields when an older
snapshot lacks them. `status` identifies matched, added, removed and unmatched
sections.
Matching uses the section ID. A renamed heading or path can change that ID,
and duplicate headings can make a match ambiguous.

For matched sections, compare `change` with `freshness_cause` to see whether
a content edit, a dependency change, a different threshold or the passage
of time affected the result. Read `warnings` and the row's `reason` when coverage
or configuration limits what can be inferred. A row is `resolved` only when
the same stale section is now fresh and a change accounts for the transition
with sufficient evidence. Use the separate scan snapshots for the complete
coverage diagnostics and repository inventory.

## Fields

- `version`: `"2.0"`.
- `generated_at`: the UTC RFC3339 analysis instant. Classification and all ages
  use this same instant. `tool` contains nullable `version` and `build_revision`.
  CLI display defaults `dev` and `none` mean unavailable here and become null;
  known module/release versions and revisions (including `-dirty`) are retained.
  This does not change the human-readable `--version` output.
- `repositories`: objects with `id`, `path` (root relative to the scan anchor),
  `revision`, `dirty`, `shallow`, and `status` (`available` or `partial`). Unknown
  revision/dirty/shallow values are null. Non-repository paths use null
  `repository_id` and a `repository_unavailable` diagnostic.
- `config`: effective profile, auto-detection, extensions, threshold/tier settings,
  exclusions, default-exclusion switch, file/paragraph mode, project/content
  locations, reusable directory/patterns/extensions, resolver and import-map flag.
  Locations have nullable `repository_id` and `path`; an unset directory is null.
  `git_last_modified` records the accelerator setting (default true),
  not whether it succeeded; unsupported or unusable results fall back to Git log.
  `exclude_paths` is the effective exact-path exclusion list: each entry is a
  forward-slash path relative to the content directory, with surrounding
  whitespace trimmed and `./` and `..` segments resolved, sorted and
  de-duplicated. A backslash in the configured
  entry is read as a separator on every platform. In `review.json` it is the
  list from the review run's own configuration and `--exclude-paths`, never a
  list from another run. The field is additive within 2.0; earlier snapshots
  omit it, and a comparison treats an omitted list as an empty one.
- `coverage`: `analyzed_files`, `failed_files`, `excluded_files`,
  `path_excluded_files`, `git_ignored_files`, `extension_skipped_files`,
  `default_pruned_directories`, `excluded_directories`, plus `skipped_extensions`
  and `pruned_directory_names`. `path_excluded_files` is additive within 2.0;
  earlier snapshots omit it.
- `summary`: total/stale files and sections, percentages, fresh/unknown sections,
  files missing history and reusable count. Files are grouping containers; they
  have no dates or age scores.
- `files`: every scanned file, with `id`, repository-relative `path`,
  content-relative `content_path`, nullable `repository_id`, `analysis_status`
  (`analyzed` or `failed`), `history_status` (`available`, `partial` or `missing`),
  section counts and `sections`.
- Each section has `id`, `title`, `heading_path`, `start_line`, `end_line`,
  `own_last_change`, nullable integer `own_age_days`, nullable boolean
  `own_is_stale`, `effective_last_change`, nullable integer `age_days`,
  `is_stale`, `severity`, `content_fingerprint`, `dependency_fingerprint`,
  `freshness_sources`, `made_fresh_by_reusables`, `dependencies` and
  `dependency_evidence_incomplete`.
- `own_age_is_lower_bound` and `age_is_lower_bound` are true when every
  commit supplying the own or effective date, respectively, is a root of
  its owning repository. A later non-root snippet change can clear the
  effective flag alone. Unknown dates or unverifiable roots (including
  shallow history) yield null unless a known non-root proves false.
  Markdown and HTML show lower bounds as “at least N days”.
- Both ages use `generated_at` and count whole elapsed days. A known date is
  stale when it falls strictly before `generated_at` minus the configured
  threshold. A date exactly at the cutoff is fresh. The two own fields are
  null when no committed section line supplies a date. The existing
  `age_days`, `is_stale` and `severity` describe the effective date, including
  its maximum over resolved supporting dates. A supporting file is dated by its
  last commit, passing over commits that only moved or renamed it.
- `made_fresh_by_reusables` is true when a section with stale own content has
  a fresh effective date supplied by one or more reusables and the available
  evidence supports that attribution. The owning file and all supporting files
  must have known, non-shallow repository history and no captured evidence of
  uncommitted changes. Each supporting path must be a regular file at the
  captured revision. Join each reusable in `freshness_sources` to `reusables`
  by `reusable_id` to find its path and `last_change.date`. The array retains
  all sources tied at the effective date, including ties with own content.
- `dependency_evidence_incomplete` is true when a captured dependency reference is
  partial or unresolved, a supporting file has missing or partial Git history or
  captured uncommitted changes, a supporting repository is shallow or lacks
  metadata, or the captured revision cannot verify a supporting path.
  Git status and revision membership are captured for supporting files even
  when the content walk excludes them. Intentionally skipped components and
  aliases without supporting evidence are outside this check. See
  `dependencies`, `reusables` and `diagnostics` for the available evidence.
  The new fields are additive within 2.0. Earlier snapshots may omit them.
- Change evidence contains nullable `date`, sorted unique `authors` and `commits`.
  Own evidence is the latest committed blame line(s); effective evidence includes
  all tied sources, with each source identified as `own` or `reusable` and a
  nullable `reusable_id`. Snippet authors are never attributed to the prose.
- Dependencies retain `reference`, one-based `line` and byte `column`, `status`
  (`resolved`, `partial`, `skipped`, `unresolved`), and sorted `reusable_ids`.
  `partial` retains permitted evidence when other supporting references were
  rejected or unavailable. The consuming file's `history_status` becomes
  `partial` unless its own history is already `missing`. A resolved
  existing file with missing history remains in the inventory and is referenced,
  even if the legacy resolver labels the reference `unresolved`. Imports attach
  to rendered symbol uses; unused declarations do not create sections. Supporting
  files already traced by the resolver (Hugo templates/data) are included. This
  does not add recursive Markdown includes or dynamic MDX execution.
- `reusables`: deduplicated file inventory with `id`, nullable `repository_id`,
  `path`, `last_change`, nullable `age_days`, `severity`, `content_fingerprint`,
  `resolution_status` and `history_status`. Inventory identity is by repository
  and path, not by the symbol used on a page.
- `diagnostics`: sorted objects with `code`, `severity`, `message`, nullable
  `repository_id`, `file_id`, `section_id`, `reference` and `line`. Codes include
  `history_missing`, `blame_failed`, `uncommitted_content`, `file_read_failed`,
  `reusable_unresolved`, `reusable_history_missing`, `reusable_history_incomplete`,
  `reusable_uncommitted_content`, `reusable_revision_unverified`,
  `reusable_support_rejected`, `reusable_support_missing`, `shallow_history`,
  `repository_unavailable`, `repository_metadata_unavailable`, `zero_matched_files`,
  `extension_skipped`, `scan_exclusions`, `exclude_path_unmatched` and
  `config_warning`. `exclude_path_unmatched` carries the normalised entry in
  `reference`.

All collections are arrays, including empty collections. Null dates and ages
mean unavailable, never zero-day freshness. Missing dependency evidence can
coexist with a known own date: diagnostics qualify coverage; they do not change
the existing max-date arithmetic. Shallow blame remains dated but is explicitly
qualified by a warning. Uncommitted blame lines are excluded from own change
history, and produce a partial-history warning; fingerprints describe the
working-tree content, including uncommitted edits.

Supporting paths are authorized before template reads, Git queries, tracing and
fingerprinting, after resolving symlinks on both target and scope. Hugo templates,
themes, `readFile`, partials and `.Site.Data` stay within the selected project
root. The explicitly configured legacy reusable directory permits legacy lookups
only; it never expands Hugo's template-derived scope. In-root symlinks and
explicitly selected symlinked roots are supported; discovered external theme
symlinks are rejected. Git membership and available history grant no permission.
Rejected targets never enter the reusable inventory or contribute dates/hashes.
Diagnostics retain the consuming file, section, reference and line, plus portable
supporting-reference spelling; absolute supporting references are redacted.

## Arithmetic

Effective date is `max(own latest committed line, resolved reusable dates)`.
`is_stale` is true exactly when the date is strictly before
`generated_at - threshold_days * 24h`; equality is fresh. Age truncates the signed
elapsed duration to whole 24-hour days. Severity uses the configured warning,
caution and critical tiers (inclusive boundaries); a date can have severity
`warning` while `is_stale` is false at the exact reporting boundary. Missing dates
have severity `unknown` and `is_stale: false`, meaning unassessed, not fresh.
File-only mode intentionally analyzes no sections; it exports the file's history
status and the mode flag. Consumers must not interpret that mode as a complete
section inventory.

## Portability, identity and fingerprints

The scan anchor is the content directory's enclosing Git root, or the project
root when there is no enclosing repository, or the content directory. Repository
IDs hash the root's slash-separated path relative to that anchor. The main root
therefore has path `.`. Nested and external repositories use their relative
locations. Copying the same relative repository/content/dependency layout to
another runner preserves IDs; moving external roots relative to the scan does
not. Paths outside a repository are content-relative and explicitly unassociated.
Remotes are omitted. Scope historical comparisons to your own project identity.

IDs use full SHA-256 digests prefixed `repo:`, `file:`, `section:` or `reusable:`.
The file/reusable basis is `[repository_id, path]` encoded as compact JSON.
The section basis is `[file_id, logical_key]`; the logical key is compact JSON
heading hierarchy plus chunk kind and a one-based duplicate occurrence. Line
numbers do not enter identity. Paragraph identities use their heading context and
occurrence, not their displayed `(L...)` suffix. Renames, changed heading context,
reordered duplicates or inserted paragraphs may change identity. No rename
tracking is provided.

`content_fingerprint` is `sha256:` plus the hexadecimal SHA-256 of UTF-8 content:
CRLF becomes LF; leading/trailing blank lines and terminal newlines are removed;
all internal whitespace is retained. Section fingerprints include owned source
(including literal include syntax), without imported declaration boilerplate or
dependency bodies. Reusable fingerprints cover the whole supporting file.
`dependency_fingerprint` separately hashes compact JSON sorted unique pairs of
`[reusable_id, content_fingerprint]`. It does not mix dependency changes into the
own-content hash. Unresolved/skipped relationships remain in `dependencies` for
consumers that need to compare resolution state as well.

Files/reusables/repositories sort by ID; sections stay in source order;
references sort by location; source IDs, authors and commits sort lexically;
diagnostics sort lexically by their compact serialized JSON, with fields ordered
`code`, `severity`, `message`, `repository_id`, `file_id`, `section_id`, `reference`,
`line`. Serialized `line` values compare lexically, not numerically. Repeated
export of an unchanged in-memory analysis is byte-for-byte deterministic.

## Coverage definitions

`analyzed_files + failed_files` equals `summary.total_files`. Excluded files count
visited allowed-extension files rejected by configured file patterns. Path-excluded
files count visited allowed-extension files whose exact content-relative path
`exclude_paths` names; such a file is not also counted as excluded, and the rule
applies even with `no_default_excludes`. In `review.json`, `excluded_files`
and `path_excluded_files` count the changed files the selection removed
instead of visited files: each
entry of the pull request's change list is judged once, by its head path (a
deletion by its deleted path, a rename by its new path), in the order the walk
uses, and counted in its rule's own counter — `path_excluded_files` for
`exclude_paths`, `excluded_files` for file patterns. Deletions count. A changed
file under a pruned directory enters no file counter, as in a scan; the
directory counters and `extension_skipped_files` keep describing the walk
over the head revision, and `git_ignored_files` is 0 because a review analyzes
tracked paths only. An `exclude_paths` entry that names no visited file of any
extension adds one `exclude_path_unmatched` warning; it never fails the run. In
`review.json` an entry is also matched when it names any changed path,
including a deleted page or a rename's old path, or a symlink the pinned head
snapshot leaves out (a scan visits a symlink as a file), so a page counted as
path-excluded is never also reported unmatched. The
[agent context](agent-context.md) `selection.excluded` counts come from the
same decisions, with one difference: a page renamed from a selected path onto
an excluded one is counted here, by its new path, but listed there as a
`moved_out` file rather than as an exclusion.
Git-ignored files count allowed-extension files surviving directory and file
exclusions.
Extension-skipped files count visited known documentation extensions outside the
active allowlist, surviving user file exclusions. Files below pruned directories
are never visited and do not enter any file counter. Directory counters count
pruning decisions, not the number of descendants. Other non-document assets are
not counted. Scan traversal/configuration failures that prevent a result remain
CLI errors; read/history failures that permit a result are structured diagnostics.
Partial supporting evidence does not change file coverage counters: a successfully
analyzed file remains analyzed, and rejected supporting files are not scanned
files. Fresh/stale counts retain the permitted max-date calculation; inspect
dependency status, file history status and diagnostics to assess completeness.

## Migration from 1.0

Read `files[].sections` as a complete inventory; filter `is_stale` for the old
stale-only view. Replace `last_updated`, `days_stale`, `author` and `level` with
explicit change evidence, nullable `age_days` and `severity`. Use
`own_last_change` for prose attribution and `freshness_sources` to explain snippet
freshness. File `last_updated`/`days_stale` and summary `oldest_file`/`oldest_days`
are removed. Reusables use stable IDs and paths instead of capture names. Replace
absolute `config.content_dir` with its location object. Always check history,
diagnostics and coverage before calling a run clean. Historical comparisons,
review decisions, scheduling, persistence and dashboards belong to consumers.

See [the example artifact](examples/scan-v2.json).
