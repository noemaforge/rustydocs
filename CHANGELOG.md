# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.12.0] - 2027-01-02

### Added

- `--fail-on warning|caution|critical` and `--max-stale-sections N` make a scan
  exit with status 3 when its stale sections break the policy. Both are off by
  default, and the reports are written first. A scan whose evidence cannot
  support an answer exits with status 1 instead: nothing was analyzed, a page
  failed, the clone is shallow, a page's own history is missing or partial, a
  section is dated by a snippet that was removed from Git, or
  `.git-blame-ignore-revs` cannot be used. `review` has no such policy, because
  section age alone never fails a review.
- `--github-actions` annotates lines in GitHub Actions and adds a job summary,
  for scans and for `review`. A scan warns about the oldest stale sections. A
  review warns about an edited section that was stale before the change, since
  the edit makes the whole section look fresh, and reports an error for a page
  that still includes or imports a deleted or renamed file. Other stale sections
  on the changed pages appear in the job summary.
- `rustydocs review` accepts `--threshold-days` and `--exclude-dirs`.

### Fixed

- A scan with the output directory inside the content directory no longer
  analyzes the reports of the previous run.
- A scan follows a `--content-dir` that is a symlink. It used to find no files.
  The profile is detected from the directories above the link first, then from
  those above its target. `review` still needs the path of the real directory.

## [0.11.0] - 2026-12-28

### Added

- For deleted and renamed files, `broken_imports` in `review.json` and
  `--agent-context` lists the pages that still import the old path at the PR
  head, with the import locations. It includes pages that no longer use the
  imported name and imports of component files such as `.jsx`, which
  `broken_consumers` leaves out. `snippet-impact.md` shows them as **Broken
  imports at head**.

- A scan warns when `git blame` fails on pages that have history, with the
  number of pages and Git's reason. The Markdown and HTML reports show the
  number. The sections of those pages have no date of their own, so the stale
  count could be too low without a word about it. The exit code is unchanged.

### Changed

- Scans and reviews pass over the commits listed in the repository's
  `.git-blame-ignore-revs` with every Git version. Only Git 2.98 and later read
  the file by default, so the same page could have two ages on two machines. If
  your repository has the file and you use an older Git, some sections become
  older. An empty `blame.ignoreRevsFile` setting turns the file off. A file Git
  cannot parse counts as empty, with a warning. Git older than 2.98 still fails
  on a missing or malformed file that `blame.ignoreRevsFile` names. A scan then
  warns, and a review can stop with an error.
- A commit that only moves or renames a snippet no longer counts as an update
  to it. The snippet keeps the date it had before the move, so moving snippets
  does not make the sections that use them look fresh. A move made by a merge
  commit, or in the same commit as an edit to the snippet, still counts.
- A scan looks up the repository root once per repository instead of once per
  directory, which removes one Git process for each content directory.

### Fixed

- `rustydocs review` reads `.git-blame-ignore-revs` from the merge base, for the
  head and for `--compare`. A PR that adds or edits the file no longer changes
  the age of sections it did not touch, and a malformed file no longer fails the
  review. If the merge base's own file is malformed or a symlink, the review
  warns and does without it.
- A snippet whose name holds pattern characters, such as `[id].mdx`, is dated by
  its own commits only. The `GIT_GLOB_PATHSPECS` and `GIT_ICASE_PATHSPECS`
  variables no longer affect a scan or a review.
- A `textconv` program in the user's Git configuration no longer runs on scanned
  pages. It could leave sections without a date.
- An MDX import that starts with `./` or `../` resolves from the importing page
  only, as it does in the site build. Rustydocs also searched `snippets/` and
  the project root, so an import left behind when a snippet moved there was
  reported as working.
- An import without an extension that names a component, such as `./Setup` for
  `Setup.jsx`, is no longer reported as unresolved. The component wins over a
  `Setup.mdx` beside it, as it does in the site build. The same goes for one
  that leaves the project root, where only a component can be. Escapes in an
  import path are decoded, and a `?query` or `#fragment` after a file name is
  ignored. A `#` can still be part of the name.
- Under the Starlight profile, imports count on `.mdx` pages only. On `.md` and
  `.mdoc` pages Astro shows them as text, so an import line there belongs to
  its section and a component tag names no file.
- `broken_consumers` is null when a symlink or submodule may still supply the old
  path to the sections naming it: one at that path, above it, or with the same
  name and another extension. Head coverage is then `partial`. The review used
  to list the consumers as broken.
- A page that is a symlink resolves its `./` and `../` imports from its real
  directory, as the site build does.
- `imports_changed` in `--agent-context` is true when a rename between `.mdx`
  and `.md` turns a Starlight page's imports on or off.

### Security

- Every Git command runs with `safe.bareRepository=explicit`, and with hooks
  and `core.fsmonitor` disabled, so Git does not adopt configuration found in
  the content being scanned or reviewed. The bare repository setting needs
  Git 2.38 or later.
- A review disables the hooks defined in the Git configuration, which Git
  supports since 2.54. One could run inside the snapshot of the PR, where its
  command could name a file from the PR. A scan disables them with Git 2.98 or
  later. With an older Git, one can run if a partial clone fetches a file.
- A review passes over the same commits as a scan of the checkout, including
  those in other lists that `blame.ignoreRevsFile` names. It reads a list inside
  the checkout from the merge base, so a PR cannot use one to change the age of
  sections it did not touch.
- Release binaries and the container are built with Go 1.27.5, which has the
  security fixes made since 1.27.1.

## [0.10.0] - 2026-12-23

### Added

- Markdown and HTML reports show “at least N days” when every commit
  supplying a section's latest change is a root of its repository. JSON
  scans, PR reviews and agent context distinguish the section's own age
  from its effective age with `own_age_is_lower_bound` and
  `age_is_lower_bound`. Staleness thresholds are unchanged (#117).
- For deleted and renamed snippets, `broken_consumers` in `review.json` and
  `--agent-context` lists the sections that still reference the old path at
  the PR head. `snippet-impact.md` shows those pages and reference locations
  separately from the merge-base consumers (#118).

### Changed

- Pull requests and pushes to `main` run builds, tests and lint on Ubuntu.
  Release tags run the Linux, Windows and macOS matrix and validate the
  archives, Homebrew formula and container images before publication.

## [0.9.1] - 2026-12-19

### Fixed

- MDX imports are recognized where MDX reads them: at the start of a line
  that does not continue a paragraph, list item, block quote, JSX element or
  MDX comment. Imports after a side-effect import with no `;`, after other
  statements on the same line, or after a comment or backtick are now bound,
  so a missing target counts as unresolved instead of being skipped (#68).
- A page whose import or export blocks MDX cannot compile, such as prose or
  JSX run into an import block, a name bound twice or two default exports,
  binds no import, so no snippet's date makes it look fresher. Only clear
  errors count: where an export's JavaScript cannot be read for sure, the
  page binds what its imports declare, and exports using keywords as names
  (`x.default`, `export const from`) bind normally. Some JSX and expression
  errors elsewhere on a page are still not detected.
- A fence line inside frontmatter no longer hides the headings below it. On
  MDX profiles, headings and fences inside MDX comments, export blocks and
  JSX or expressions spanning lines no longer start sections or hide the
  references after them; one running past a blank line is still read as
  Markdown, unless it is an MDX comment, but a fence line inside it no longer
  hides the headings after it. This holds too where rustydocs cannot be sure
  where the tag or expression ends, such as `{a}/2` in an attribute: the
  import on the line after it is bound, and its own lines no longer start
  import blocks or make the page look uncompilable.
- An import line inside a JSX tag or expression that runs past a blank line,
  such as example code in ``<Code code={`…`} />``, is no longer bound: MDX
  reads it as text. Where rustydocs cannot be sure where the tag or
  expression ends, such a line binds what 0.9.0 bound from it and nothing
  more, as 0.9.0 read it: a blank line before it no longer decides, and
  nothing inside a fenced block, an MDX comment or inline code binds.
- A UTF-8 byte order mark no longer hides first-line frontmatter, imports or
  headings, or shifts the first line's reference columns.
- `review --agent-context` reports edits that change which imports MDX
  reads even when no import line changed: `imports_changed` is set and the
  sections using an affected name are touched by `import_changed`.
- Reading a page's imports takes time linear in the page. Deeply nested
  lists, long pages with many fences and long export blocks took seconds.

## [0.9.0] - 2026-12-19

### Added

- Exclude individual files by exact path with `exclude_paths` and
  `--exclude-paths`, in full scans and in `review`. `["index.mdx"]` drops the
  root page and keeps `guides/index.mdx`. Paths are relative to the content
  directory, compared exactly and case-sensitively on every OS (a backslash is a
  separator, and surrounding whitespace is trimmed), and absolute, escaping or
  directory-naming entries are rejected. JSON 2.0 reports gain
  `config.exclude_paths`, `coverage.path_excluded_files` and an
  `exclude_path_unmatched` diagnostic; an unmatched entry is a stderr note in a
  scan and in `review`, not a failure. In `review.json`, `excluded_files` and
  `path_excluded_files` count the changed files each rule removed, deletions
  included. `rustydocs compare` treats a snapshot without `exclude_paths` as
  having an empty list, so older snapshots still compare cleanly (#103).
- `rustydocs review --agent-context` prints one compact, versioned
  `rustydocs.agent-context` 1.0 JSON document to stdout for reviewer agents,
  with report notices on stderr. It covers revisions, file selection and
  exclusion counts, changed lines and hunks, touched and untouched sections,
  own and effective age evidence, a merge-base comparison summary, snippet
  impact, coverage and diagnostics. `incomplete` means evidence about the
  change is missing; limitations elsewhere in the tree are listed as
  `coverage.caveats`. Sections that lost text are touched by
  `removed_lines`, renamed pages keep their sections paired, pages renamed
  across the selection boundary are `moved_in` or `moved_out`, and
  frontmatter edits set `frontmatter_changed`. A failed review, including an
  argument error, still prints a document with a stable error code.
  `review.json` is still written. `selection` echoes the effective
  selection, including `exclude_paths`, and counts the changed paths each rule
  excluded, `exclude_paths` among them; an unmatched `exclude_paths` entry is
  an `exclude_path_unmatched` diagnostic and a stderr note. A page history
  that is partial only because an untouched section uses an unavailable
  supporting file is a caveat. Under a path profile, a changed file is a
  possible snippet when it is a plausible include target inside the project
  root: a file with a reusable extension anywhere in the root, or any file an
  include could name under `snippets/` or `_snippets/` at the root (not for
  GitBook or Docusaurus, which resolve against the page), as well as a file in
  the configured reusables directory. A code-only change is therefore not a
  possible snippet even when the project root is the repository root. An
  explicit include of a non-content file elsewhere, such as
  `<Snippet file="main.go" />`, is not anticipated: the consumer scan still
  observes it, and with `--snippet-impact=false` the gap is a
  `snippet_impact_disabled` caveat. Editing only a page's frontmatter or the blank lines
  after it, including adding or removing the whole block, sets
  `frontmatter_changed` and touches no section; removing body text right
  after the frontmatter still touches the first section. Editing an MDX
  import declaration sets `imports_changed` instead, and touches by
  `import_changed` the sections that use a name the edit bound, unless the
  comparison shows their dependencies unchanged (#104).
- Index snippet consumers in full scans and report changed snippet impact in PR reviews (#102).
- Report a section’s own committed age and staleness alongside its effective
  age. Show when supporting snippets supply freshness and flag incomplete
  evidence in JSON, HTML, and Markdown (#101).
- Compare section evidence across PR revisions or saved JSON 2.0 snapshots (#100).
- Opt-in `review` mode scans full changed documentation files at a pinned Git
  head and exports merge-base diff ranges alongside JSON 2.0 sections (#99).

## [0.8.0] - 2026-12-17

### Added

- Install on macOS or Linux with `brew install noemaforge/tap/rustydocs` (#32).
- A [GitHub Actions workflow](examples/rustydocs.yml) for pull requests and
  scheduled scans, with report artifacts and an optional critical-section gate.

### Changed

- Rustydocs moved to [NoemaForge](https://github.com/noemaforge/rustydocs).
  Update Go install commands to
  `go install github.com/noemaforge/rustydocs/cmd/rustydocs@latest`.
  Scripts using the previous module path should pin `v0.7.1` until they migrate.
- Use `ghcr.io/noemaforge/rustydocs:v0.8.0` for this container release.
  The old image's `latest` tag will no longer receive updates.

### Fixed

- Comments in YAML and TOML frontmatter no longer create false headings.
- The help for `--no-default-excludes` now identifies `exclude_patterns` as
  a configuration file option (#87).

## [0.7.1] - 2026-10-08

### Fixed

- In section mode, a file with no headings is one `(no header)` chunk covering
  the body after frontmatter. Frontmatter stays only for a frontmatter-only
  stub, and `--paragraph-level` is unchanged. The surviving id is the old
  first paragraph's id; later paragraph ids are dropped; the fingerprint and
  span of the surviving id change (#88).

### Changed

- Versioning `CHANGELOG.md` runs the full CI matrix, so a release tag can point
  at that commit. Other documentation-only commits still skip validation.

## [0.7.0] - 2026-10-08

### Added

- Multi-architecture Alpine container image with Git and certificates (#38).
  GoReleaser publishes Linux amd64/arm64 images to GHCR with exact release tags
  and `latest` for stable releases. Images run as a non-root user; CI validates
  mounted-repository scans, report permissions and full/shallow history behavior
  on both architectures. Snapshot builds create local images without publishing.

- Default-enabled `--git-last-modified` batch accelerator for file-level and reusable
  Git dates (#46), with graceful fallback to cached `git log` lookups.
  Disable with `--git-last-modified=false`; section-level blame is unchanged.

- Docusaurus profile (#13): `.md`/`.mdx` ATX content, detected from
  `docusaurus.config.js` or `.ts` or selected with `--profile docusaurus`.
  Static relative Markdown partial imports rendered as components contribute
  freshness and provenance to their consuming sections, including rendered
  preamble content. Fenced and inline-code examples, MDX comments and
  code/package imports are skipped; missing/historyless partials remain unknown.
  Uses the embedded profile
  registry and shared import map without new dependencies. Aliases including
  `@site`/`@theme` and JavaScript config execution are outside the supported
  subset; see [Docusaurus profile](docs/docusaurus.md).
- JSON schema `2.0` exports all analyzed sections, portable repository/file/section
  identities, normalized content fingerprints, own/effective Git evidence,
  section dependency relationships and tied freshness sources. Repository context,
  nullable unknown dates/ages, effective configuration, structured diagnostics and
  coverage counters support external consumers. See `docs/json-v2.md` for the
  breaking schema migration and complete example artifact (#80).

### Changed

- Require Go 1.27.1 for source builds; CI and release builds use the version in
  `go.mod`. Analyzer worker pools use `sync.WaitGroup.Go` for goroutine tracking.

- Release publication requires successful CI on the exact tagged commit from
  `main`, waits for in-progress CI, and reuses that result without repeating
  tests, lint or container scans.

- Skip expensive CI jobs for documentation-only changes while retaining the
  required check statuses needed to merge pull requests. Embedded assets and
  test fixtures still trigger the build/test matrix, lint and release snapshots.

- Adopt GoReleaser for tagged releases (#31): build Linux, macOS, and Windows
  for amd64 and arm64 with version/commit/date metadata, ship `.tar.gz` archives
  (`.zip` on Windows) and SHA256 `checksums.txt`, and preserve GitHub-generated
  release notes. CI validates snapshot packaging; `make release` now builds the
  same snapshot archives without publishing, replacing the platform recipes.

- HTML is now read-only: review buttons, status tabs, persisted browser state and
  page-age/date displays are removed. HTML and Markdown show snippet provenance
  beside consuming sections, sections made fresh by snippets, unknown/partial
  history details and scan diagnostics. All report ages use the analysis timestamp.


- Refactored built-in profiles into embedded, validated JSON definitions and
  identity-free parser capabilities; separated reusable resolution from Markdown
  chunking. Existing profile behavior and user configuration are unchanged.

### Fixed

- MDX comment scanning ignores `{/*` inside Markdown code spans so examples
  cannot hide later imports. Fenced examples and original source offsets are
  preserved.
- Authorize reusable supporting files within the resolver's physical root before
  template reads, Git history queries and fingerprints. Hugo traversal and
  external symlink targets (including discovered theme checkouts) are rejected;
  explicit legacy directories authorize only legacy lookup. Reports retain
  contextual diagnostics and partial evidence for rejected or missing support.
- Heading detection ignores fenced code, and MDX import declarations no longer
  manufacture preamble sections; frontmatter and rendered preamble content retain
  their existing behavior. HTML sorting now uses each table's own columns, explicit
  numeric/date/text types and consistent unknown-value ordering (#80).


- Git lookup memoization now keeps the repository context of the caller's
  directory. A file symlink into another repository no longer shares the
  target's cached history (or error); whole-checkout directory aliases still
  share entries. Analysis assumes the checkout stays stable during a run.

- Starlight: `{% partial %}` tags are now captured on `.mdoc` pages only
  (#75). Markdoc tags render in `.mdoc` files, never in `.md` (literal text)
  or `.mdx` (an MDX build error), so an unfenced tag on such a page — stray,
  migrated, or illustrative — used to be captured anyway and could fold the
  target's recent commit date into a section the tag never rendered, or count
  a missing target as an unresolved include. Reusable patterns now carry an
  optional extension constraint the parser applies per analyzed file.
- Starlight: a partial written with an import alias — an `@`-prefixed
  specifier such as `{% partial file="@partials/footer.mdoc" /%}`, or a bare
  extensionless word (the key of `markdoc.config`'s `partials` map) — that
  does not resolve as a path is now classified as deliberately out of scope
  instead of a broken include (#74). Astro resolves such attributes through
  Vite module resolution at build time, never as the literal path; a broken
  alias fails the build upstream regardless. Relative partial paths —
  including the `./`-less form upstream's own fixture uses — are unaffected
  and still count as unresolved when missing. The `file={import('…')}`
  spelling the issue hypothesised turned out not to exist upstream and is
  deliberately not captured: it would fold dates for syntax Astro never
  renders.

## [0.6.0] - 2026-10-03

### Added

- A `starlight` profile (#18) for Astro Starlight documentation, auto-detected
  from an `astro.config.{mjs,js,ts,mts}` that registers the `starlight()`
  integration or a `package.json` depending on `@astrojs/starlight`, or
  selected with `--profile starlight`. It analyzes `.md`, `.mdx` and `.mdoc`
  (Markdoc) content and resolves MDX imports (`import X from "./_shared.mdx"`,
  rendered as `<X />`) and Markdoc partials (`{% partial file="./_footer.mdoc" /%}`)
  as paths within the project root, folding the included content's history into
  the referencing section. References shown inside fenced code examples are not
  captured. Imports of `.astro`/`.js`
  components, bare package specifiers (`@astrojs/starlight/components`) and
  unimported components — Starlight's built-ins and Markdoc's import-free tags
  alike — are deliberately skipped, so framework chrome never appears as a
  broken include and a restyled component cannot make every page using it look
  fresh.

### Changed

- The missing-history warning (stderr and the HTML report) lists the real
  causes of missing history — files never committed, trees outside any git
  repository, blame failures — and no longer names a shallow clone, which
  never triggers it: blame there succeeds and dates every line to the tip
  commit.

### Fixed

- A section counted stale while its row disagreed with the count. A section
  with no git history of its own whose only date came from a folded include
  displayed "Unknown" (or, in JSON, `level: "unknown"`); and a section whose
  include was newer than its own text displayed its own older date, reading
  staler than it was counted. All three report formats now derive the row's
  date and severity from the same date the classification used — the
  section's own latest commit folded with its includes — so a blameless
  section stale because of an old include says why, and every row's day count
  matches the count. Sections with no date at all still render "Unknown".
- A headerless file (no `#` headings) with no resolvable git history — an
  untracked file that was never committed, a tree outside any repository, or a
  blame failure — collapsed to a single whole-file section instead of one
  section per paragraph. The same page reported 15 sections with history and 1
  without. Paragraph structure is now kept in both cases; every section of a
  file without history is still reported as *unknown*, never *fresh*.

## [0.5.0] - 2026-10-01

This release makes rustydocs tool-aware: it detects which documentation
generator a tree belongs to and resolves that tool's includes, it scans
documentation instead of the whole repository, and it no longer guesses
silently when it cannot. On the production Mintlify site it was measured
against, a run went from 4,032 files, 48.7 s and 1,078 pages it could say
nothing about, to 552 files, 7.5 s and none — while resolving 79 reusable
components, of which 0.4.0 found not one.

**Behaviour changes to read before upgrading** (details under *Changed*):

- Plain-Markdown repositories no longer get Hugo shortcode / MDX component
  reusable detection by default; pass `--profile hugo` to keep it.
- `.mdx` is no longer in the default extension allowlist. The `markdown`
  profile scans `.md` and `.markdown`; `.mdx` is scanned under `hugo` and
  `mintlify`, or with an explicit `--extensions`.
- An explicitly supplied project root that does not exist is now an error:
  a run that used to exit 0 now exits 1.
- `hugo_root` is deprecated in favour of `project_root` / `--project-root`.
  It still works, now with a deprecation warning.
- `total_sections` rises on every page that has a preamble, so every summary
  percentage shifts. Reports from before and after this release are not
  section-for-section comparable.

### Added

- A `gitbook` profile (#20) for git-synced `.md` documentation, auto-detected
  from `.gitbook.yaml` or `SUMMARY.md` or selected with `--profile gitbook`.
  GitBook content-ref and include paths resolve within the project root;
  referenced Markdown history contributes to the referring section's freshness.

- **MDX import-map resolver** (#68). The `mintlify` profile resolved
  `<Snippet file="…" />`, a syntax that did not occur once on the production
  site it was built for: every reusable reference there is an MDX import.
  rustydocs now reads each page's `import X from "/snippets/x.mdx"` and
  `import { A, B } from "…"` statements — default, named, aliased (`A as B`),
  namespace and combined forms, over one line or several — builds a
  symbol-to-path map for the whole file, and attributes a section's `<X />` to
  that file's freshness. Import paths resolve through the existing
  `ResolverPath` machinery, so a leading `/` is project-root relative, `./` and
  `../` are relative to the importing page, and the containment and symlink
  checks apply unchanged; `<Snippet file="…" />` keeps resolving alongside
  imports on the same page. **Only content imports are followed** — `.md`, `.mdx`,
  and an extensionless path such as `./intro`, which is what a content import
  looks like in an MDX tree and which the resolver's extension fallback tries
  `.mdx`/`.md` (and `index.*`) against. A
  `.jsx`, `.js` or `.css` import, and any bare package specifier
  (`@mintlify/components`), is detected and deliberately skipped — freshness
  folding only ever makes a section look *fresher*, so resolving a React
  component would mark all 650 pages importing `yaml-table.jsx` as recently
  updated the next time someone restyled it. A skipped import is **not**
  reported as an unresolved reusable, and neither is a capitalised tag no
  import introduced (`<Card />`, `<Tabs>`): both are out of scope by design
  rather than broken. A content import that names no file still is, and is
  still counted. The layer is opt-in per profile (`Profile.ImportMap`), built to
  be reused by #13, #18 and #19.
- A **`mintlify` profile** and the **direct-path resolver** behind it (#7).
  Mintlify projects are auto-detected from a `docs.json` (current) or
  `mint.json` (legacy) file at or above `content_dir`; the profile scans `.md`
  and `.mdx`, and detected at this point exactly one kind of include —
  `<Snippet file="aws-config.mdx" />`, in either quote style
  (`file="…"` and `file='…'`), with `<SnippetGroup …>` deliberately excluded.
  Unlike the Hugo patterns, which
  capture a component *name*, this one captures the snippet **path**, which the
  new `ResolverPath` resolves directly, the way Mintlify itself does: a capture
  starting with `/` against the project root; one starting with `./` or `../`
  against the directory of the referencing page first; and a bare filename or
  bare relative path — the form real Mintlify projects overwhelmingly write —
  against the project's snippets directory (`snippets/`, then `_snippets/`),
  then the project root, and only then the referencing page's directory as a
  tolerant last resort. A name present both in `snippets/` and next to the page
  resolves to `snippets/`. `.mdx`/`.md` (and `index.*`) are tried when the
  capture has no extension, and the first candidate that exists wins. A path that leaves the project root is ignored — containment is
  checked after resolving symlinks on both the candidate and the root, so
  neither a `..` traversal nor a symlink inside the tree pointing elsewhere can
  pull a foreign file into a report — and a reference that resolves
  to nothing stays *unknown* rather than becoming fresh. The resolved snippet's
  commit date folds into the section that includes it, exactly as Hugo
  shortcodes do, and the reports name it by its path relative to the project
  root, so two pages' same-named relative snippets stay distinct rows. A bare
  `<Card />` or `{{< shortcode >}}` on a Mintlify page is
  deliberately **not** a reusable. (Imported snippets — `import X from
  '/snippets/x.mdx'` used as `<X />` — were a follow-up at the time and landed
  in #68, above.) Select with `--profile mintlify` / `"profile": "mintlify"`, or
  let auto-detection find it: the nearest marker wins, so a Mintlify docs tree
  nested inside a repo that also has a Hugo `layouts/` selects `mintlify`. The
  `docs.json` / `mint.json` markers are validated by content as well as by
  name — the file must parse as a JSON object carrying a recognisably Mintlify
  key (`navigation`, `theme`, `colors`, `logo`, `favicon`, `tabs`, `anchors`,
  or a `$schema` mentioning Mintlify) — so an unrelated or malformed
  `docs.json` never selects the profile. The check streams the document and
  reads at most 1 MiB of it, so a huge or hostile file cannot be turned into a
  large allocation just by naming it `docs.json`. When a Hugo and a Mintlify marker sit
  in the *same* directory, `hugo` wins the tie: `layouts/` and `hugo.toml` are
  the stronger evidence, and downgrading such a site would silently switch
  shortcode tracing off. Pass `--profile mintlify` to override that.
- A **`--project-root PATH`** flag and its `"project_root"` config key, naming
  the directory reusable references resolve against (the Hugo site root, the
  Mintlify or GitBook docs root). It is the profile-neutral replacement for `hugo_root` —
  see *Changed* for the rename and the deprecation (#7).
- A stderr **note whenever reusable references produced no resolved history**,
  naming the profile, counting them and naming the first three captures (then
  "and N more"): those references are reported *unknown*, and a run that
  produced a report full of *unknown* used to exit 0 with an empty stderr. It
  is gated on the count (`Results.UnresolvedReusables`), so a run whose
  includes all resolve — including through a legacy `reusables_dir` — and a run
  with no reusable references at all stay quiet. It is also scoped to the
  direct-path resolver (`mintlify` and `gitbook`), where the capture *is* a path and
  every failure is a real defect; under `hugo` the profile's generic
  MDX-component pattern captures every capitalised tag (`<Tabs>`, `<Card>`,
  `<Badge>`), so the note's population there was overwhelmingly noise — those
  rows still appear in the report as level `unknown`, which is where a Hugo
  user should look. The wording covers both ways a reference lands here — the
  file is missing, or it exists but has never been committed — because the
  second is just as common and the report meanwhile lists it under its correct
  resolved path. When the cause is a project root that was never found (the
  classic case being `--profile mintlify` on a tree with no `docs.json` /
  `mint.json`) the note adds a sentence naming the markers that were looked for
  and `--project-root` as the remedy. The exit code is unchanged (#7).
- A stderr **note when a supplied project root is not used by the resolved
  profile** — it has no root markers, or resolves no reusable references at
  all. The root is validated and then never read, and the banner deliberately
  omits it in that case, so the run used to say nothing at all. This is the
  likeliest migration error the `project_root` rename creates: a markerless
  Hugo site whose config said `hugo_root` used to get the `hugo` profile (that
  key selected it) and with it shortcode tracing; migrated to `project_root` it
  gets `markdown`, no tracing, and — because the `.md` files still match — a
  run that looks entirely healthy. The note points at `--profile`. The exit
  code is unchanged (#7).
- **A candidate root marker that cannot be read is now reported.** A
  `chmod 000 docs.json` silently downgraded a real Mintlify project to the
  `markdown` profile, because the content predicate could not tell "unreadable"
  from "not a Mintlify config". Detection is unchanged — an unreadable marker
  is skipped — but the reason is collected on `Config.Warnings` and printed to
  stderr after the banner. The warning is scoped to the marker, not to the
  profile: a readable `mint.json` beside an unreadable `docs.json` still
  selects `mintlify`, and the warning simply records the marker that was
  skipped. A `docs.json` that reads fine and simply is not a Mintlify config
  stays silent: that is not an error (#7).
- Documentation-tool **profiles** (`internal/config/profile.go`), the scaffold
  for epic #10. A profile supplies the content extensions, project-root
  markers and reusable-reference patterns (plus a `Resolver` field, wired up in
  #7 below); explicit user settings always win. This issue added two built-ins —
  `markdown` (`.md`/`.markdown`, no include mechanism, reusable detection off —
  the default) and `hugo` (`.md`/`.markdown`/`.mdx`, shortcode + MDX component
  detection) — and #7 and #20 above added `mintlify` and `gitbook`, for four
  built-in profiles. Select with
  `--profile NAME` / `"profile"` in `config.json`, or leave empty to
  auto-detect: a `layouts/` or `themes/` directory, a `hugo.{toml,yaml,json}`
  file, or a `config/_default/` Hugo config (`hugo.*` or `config.*` under it)
  at or above `content_dir` selects `hugo`, a `docs.json` / `mint.json` selects
  `mintlify`, and `.gitbook.yaml` or a GitBook-style `SUMMARY.md` selects
  `gitbook`; with no recognized profile marker it selects `markdown`.
  The nearest marker wins; registry order breaks ties at the same directory.
  The config-file and `themes/` markers keep detection
  working on a fresh clone of a site whose layouts come from a theme, where git
  has not recreated an empty `layouts/` directory. `--list-profiles` prints the
  built-ins and the run banner shows the resolved profile, e.g.
  `Profile: markdown (auto-detected)` (#11).
- `Profile.DetectRoot(contentDir, warn)` finds the nearest ancestor holding any
  of that profile's markers, so every profile (Mintlify `docs.json`/`mint.json`
  included, #7) locates its root the same way; it replaces the Hugo-only root
  finder. Markers carry a kind: a
  name ending in `/` (`layouts/`) must be a directory, any other name must be
  a regular file, so a stray file named `layouts` never selects `hugo`; a
  marker may be a relative path (`config/_default/hugo.toml`), in which case
  the kind rule applies to its last segment.
  Profile auto-detection uses the same walk across all profiles at once, so
  the marker nearest to `content_dir` wins regardless of registry order (#11).
- A run that scans zero files now prints a stderr warning naming the resolved
  profile and the extensions in force, and pointing at `--extensions` /
  `--profile` (`--list-profiles`); when the extensions did match but
  `exclude_dirs` / `exclude_patterns` dropped every file, the warning says so
  instead. The exit code is unchanged (#11). The allowlist is attributed to the
  profile only when it *is* the profile's own list: an `--extensions` override
  reads "the configured extensions", and a list that matches neither (the
  legacy `--reusables-dir` flow widens it with the hugo profile's extensions)
  reads "the active extensions", with the profile named separately (#11).
- A run that scans *some* files but skips others now prints a stderr note. A
  file whose extension is documentation under another built-in profile (today:
  `.mdx`) but not under the active allowlist is counted, and the note names the
  count, the extensions involved, the profile in force and the two ways to
  include them (`--extensions`, `--profile`). Files that are documentation
  under no profile (images, `.txt`, `.json`) and files the exclusions would
  drop anyway are not counted, and the note is suppressed when zero files were
  scanned — the existing zero-files warning already explains that case. The
  exit code is unchanged. This is the mixed `.md`/`.mdx` tree with no Hugo
  marker, previously silent (#11).
- The JSON report's `config` object now records `profile` (the resolved profile
  name), `profile_auto` (`true` when it was auto-detected rather than passed
  with `--profile`) and `content_extensions` (the allowlist actually scanned),
  so a CI consumer can tell a clean run from one that never looked at the files
  it cared about (#11). `ApplyProfile` canonicalises the allowlist in place
  (lowercased, dot-prefixed, de-duplicated), so `--extensions mdx` reports
  `.mdx` rather than the raw input, and the config, the walk, the banner, the
  warnings and the report all agree (#11).
- pkg.go.dev badge and a note in the README that `go install` builds report the
  module version via Go build info, with the commit additionally shown for
  builds made from a local clone without ldflags (#39).

### Changed

- **Default exclusions for the content walk** (#69). The walk used to filter on
  the extension allowlist alone, so a real docs repo mostly scanned things that
  are not documentation. Three rules now prune it, all on by default:
  dot-directories (`.git/`, `.claude/`, `.cursor/`, …) and the usual vendored
  and build trees (`node_modules/`, `vendor/`, `dist/`, `build/`); any nested
  *standalone* repository — a clone or a linked worktree checked out inside the
  tree — whose files git resolves against a *different* project (a **submodule**
  is not one: it belongs to the repository under analysis, so it is walked into
  and analyzed, with its files resolved against the submodule's own repository);
  and files git itself ignores, queried with `git check-ignore --stdin -z`
  (exact, cheap, and it honours nested `.gitignore` files, negations,
  `core.excludesFile` and the index, none of which a hand-rolled matcher gets
  reliably right) — batched, but one batch per owning repository, because
  check-ignore refuses a pathspec that lies inside a submodule of the
  repository it is asked from. A tree that is not a git repository degrades gracefully: the
  name rules still apply, the ignore query is skipped, and its files are
  reported *unknown* as before. A tracked file is never dropped, whatever the
  patterns say. Measured on a production Mintlify site, a run went from 4,032
  files / 48.7 s / 1,078 files with no git history to **552 files / 7.5 s / 0**,
  about a 6.5x speedup.
  All of it is overridable with `--no-default-excludes` /
  `"no_default_excludes": true`, and `--exclude-dirs` / `exclude_patterns` keep
  working unchanged and additively on top — and `exclude_dirs` now prunes the
  whole subtree the way the built-in rules do, rather than walking it and
  filtering per file. When the defaults remove anything,
  a stderr note — in the same shape as the skipped-extensions note — says how
  many directories were pruned, names them, counts the git-ignored files, and
  names the flag that puts them back. The exit code is unchanged.
- **Reusable resolution now memoizes its `git log` lookups for the duration of
  a run** (#65). A snippet or shortcode referenced from many pages used to cost
  one `git log` subprocess *per referencing page*: on a 300-page x 3-snippet
  Mintlify tree that was ~900 redundant subprocesses, and process spawn
  dominated the clock: 11.1 s wall / 27.8 s user / 45.5 s sys, against a 2.1 s
  wall floor for the same files with resolution switched off entirely. A
  `git.FileInfoCache` is now created once in `analyzer.AnalyzeWithProgress`,
  before the worker pool starts, and shared by every worker and every file's
  `parser.ReusablePatterns` — a cache on `ReusablePatterns` itself would only
  ever dedupe within one page, since one is built per file. Concurrent lookups
  of the same path collapse to a single subprocess, negative results (no
  history, and git errors) are cached too, and paths are keyed on their
  absolute symlink-resolved form so the several spellings one file arrives
  under share an entry. The same tree now runs in 2.1 s wall / 5.3 s user /
  8.7 s sys — a 5.3x speedup, and within 4% of that 2.1 s no-resolution floor.
  Reports are unchanged when the checkout stays stable during the run;
  analysis does not pin HEAD or provide a repository snapshot. Nothing is cached across runs or on disk, and
  blame output is not cached.
- **`hugo_root` is renamed `project_root`** (`--project-root`), and the Go
  field `Config.HugoRoot` is now `Config.ProjectRoot`. **Existing config files
  keep working**: `"hugo_root"` is still read as the project root, now with a
  deprecation warning on stderr telling you to rename the key; `"project_root"`
  wins when both are present, and that case gets its own warning saying the
  legacy key was *ignored* and naming the path it pointed at — dropping a stale
  `hugo_root` in silence made it look like it was still in force. The rename is not cosmetic — the old name was
  wired into behaviour. Setting a root used to *force the `hugo` profile*
  during auto-detection, so `--project-root` on a Mintlify repo selected
  `hugo`, whose generic MDX-component pattern captured `<Snippet …>` as the
  component name "Snippet" and resolved nothing. Auto-detection is now driven
  by markers alone and a supplied root never biases it. The one legacy
  behaviour preserved: a config that sets **`hugo_root`** (the deprecated
  spelling), names no profile, and points at a tree with no Hugo marker
  anywhere still gets the `hugo` profile, as it always did. That fallback is
  deliberately *not* extended to `project_root` / `--project-root` (#7).
- **An explicitly supplied project root that does not exist is now a
  configuration error** — a run that used to exit 0 now exits 1.
  `--project-root /does/not/exist` (or `"project_root"` / the deprecated
  `"hugo_root"`) used to be accepted in silence: the banner printed the bogus
  root, nothing resolved, every include was reported *unknown* and the run
  exited 0. The root must now exist and be a directory, and the error names the
  path and the flag or key that supplied it. Check any config whose root is
  stale, or is relative and resolves differently under CI's working directory.
  A symlink to a real directory is fine; a dangling one is not. Auto-detected
  roots are unaffected — detection only ever returns a directory it just
  stat'ed (#7).
- **Plain-Markdown repositories lose Hugo detection, and `.mdx` leaves the
  default allowlist.** A tree with no recognized profile marker above
  `content_dir` resolves to the `markdown` profile, which has no
  include mechanism: it no longer gets Hugo shortcode / MDX component reusable
  detection by default, and it scans `.md` and `.markdown` only. `.mdx` is
  still scanned under `hugo` and under the new `mintlify` profile, and an
  explicit `--extensions` / `content_extensions` always wins.
  Select `--profile hugo` or configure `reusables.patterns` to turn
  detection back on; Hugo sites that match none of these markers must pass
  `--profile hugo` to be treated as Hugo. Pointing at a reusables directory (`reusables.dir`, `reusables_dir`,
  `--reusables-dir`) without patterns still restores the Hugo defaults that
  flow was built for — the pattern list *and* the Hugo content extensions, so
  `.mdx` files keep being analyzed — while explicit `content_extensions` /
  `--extensions` and `reusables.patterns` still win.
  `DefaultConfig`/`LoadConfig` no longer bake in
  extensions or patterns; `Config.ApplyProfile` fills them, and the analyzer
  calls it for configs built directly (#11).
- **`total_sections` rises on every page that has a preamble, and with it every
  summary percentage** (#70). Content above the first header is now analyzed
  rather than discarded (see *Fixed* for the mechanism), so those sections join
  the counts for the first time. On the 552-file Mintlify corpus, sections
  analyzed went 5,721 → 6,065 (+344) and stale sections 2,654 → 2,843 (+189),
  moving the stale-section rate from 46.4% to 46.9%. Those sections were always
  in the tree; they were being dropped. A report generated before this release
  is therefore not section-for-section comparable with one generated after it,
  and a CI check pinned to an absolute section count needs rebaselining.
- An uncompilable `reusables.patterns` entry now fails the run with an error
  naming the pattern instead of silently falling back to the Hugo pattern set
  (#11).
- Reusable **resolution now follows the resolved profile's `Resolver`** rather
  than being inferred from which roots happen to be set. Previously any
  non-empty project root meant "trace Hugo shortcodes"; now a profile whose
  resolver is `none` (today: `markdown`) does not trace shortcodes even when
  `project_root` is set explicitly *and* `reusables.patterns` is configured by
  hand. That combination is only reachable by also setting
  `"profile"`, which no released version understands, so no existing config can
  hit it; and when it is hit the affected references resolve to *unknown*, never
  to *fresh*. Set `"profile": "hugo"` (or `--profile hugo`) to trace shortcodes
  under a hand-written pattern list (#7).

### Fixed

- **The HTML report now shows the reusables it already computed.** `html.go`
  had always built the list of reusable components and the template never
  referenced it, so the format this release is largely about was the one format
  that said nothing about it: Markdown printed its `Reusable Components` table
  and JSON its `reusables` array, while the HTML report dropped all 79 rows of
  the production corpus on the floor. A `Reusable Components` table now renders
  after the summary and legend and outside the per-file tab sections, since
  reusables are global rather than per-tab, listing each component's path, last
  commit date, fresh/stale/unknown status and last author. It reuses the
  existing `sections-table` styling; a row with no resolvable date stays
  *unknown*, matching the section rows and the other two formats. The section
  is omitted entirely when a run resolves no reusables.
- **Content above the first header is analyzed instead of discarded** (#70).
  When a file had any header, chunking started at that header and everything
  above it was dropped, so a page preamble — the prose, note or rendered
  include that sits under the frontmatter and before the first heading —
  contributed no blame dates, and a reusable referenced only there was never
  detected and, if broken, never flagged. On the 552-file Mintlify corpus this
  hid **39 of 335 imported-snippet usages (12%)**, including every usage of
  `McpHowItWorks`, `McpDocsMcpTip`, `TrustCaveats` and
  `PrivatePackageManagerConfigure`; those four now appear, taking the corpus
  from 75 detected reusables to 79. The preamble is emitted as a leading chunk
  titled `(preamble)` (and `(preamble) (L<n>)` per paragraph under
  `--paragraph-level`, matching the existing `(no header)` convention), with
  level 0 and `IsHeader` false. Frontmatter is **not** part of it: a `---`/`+++`
  block at the very top of the file is metadata, so its lines are skipped, and
  a file whose only above-header content is frontmatter or blank lines produces
  no preamble chunk at all. An unterminated opening delimiter is treated as
  ordinary content, so a lone `---` thematic break does not swallow the page.
  Files with no header at all keep going through the existing headerless path
  unchanged, frontmatter included — there the chunks are the page's only
  representation, and dropping the frontmatter of a frontmatter-only stub would
  erase the file from the report. This raises the section counts and every
  summary percentage — see *Changed* for the figures.
- Hugo shortcodes provided by a **theme** now resolve. Only
  `<project root>/layouts/shortcodes` was searched, so on a site whose layouts come
  from a theme (the shape the `themes/` marker detects) a shortcode was detected
  but never traced and its section was reported as *unknown*. Each
  `themes/<theme>/layouts/shortcodes` is now searched too, after the project's
  own `layouts/`, which keeps Hugo's lookup order (a project template of the
  same name still wins). Symlinked theme directories are included — the usual
  local theme-development layout (`themes/mytheme` → a checkout elsewhere)
  resolves, and a broken symlink is skipped silently (#11).
- Profile auto-detection no longer walks out of the repository. The upward
  marker search stopped only at the filesystem root, so a checkout living under
  any directory named `themes/` or `layouts/` was misdetected as a Hugo site
  rooted outside it. The walk now stops at the directory holding `.git` — a
  `.git` directory, or a `.git` file pointing at a linked worktree
  (`.git/worktrees/…`); that level is still searched, so a marker next to
  `.git` matches. A **submodule** checkout is not a bound: its `.git` file
  points into the parent repository's `.git/modules/`, and the walk continues
  up into that parent, so a Hugo site whose `content/` is a submodule is still
  detected from the `layouts/` and `hugo.toml` one level above it. A `.git`
  file that cannot be read or parsed stops the walk (conservative). With no
  repository above `content_dir` the walk reaches the filesystem root as
  before. The bound applies to both auto-detection and `Profile.DetectRoot`
  (#11).
- `--version` no longer prints `rustydocs dev` for binaries installed with
  `go install github.com/noemaforge/rustydocs/cmd/rustydocs@latest`; it reports
  the module version from `runtime/debug.ReadBuildInfo`. Builds made from a
  local clone without ldflags (`go build ./cmd/rustydocs`) additionally fall
  back to the embedded VCS info for the commit (12-char revision, with a
  `-dirty` suffix for modified trees). The build date is deliberately not
  taken from build info (`vcs.time` is the HEAD commit time, not the build
  time) and is still reported only when set via ldflags. Module-proxy installs
  carry no VCS info, so they show only the version. Release binaries keep the
  ldflags values, which always take precedence (#39).

### Removed

- The `show_reusables` config option (`Config.ShowReusables`). It was declared
  and documented as "show reusables in report (default false)" but gated
  nothing: Markdown has always printed its `Reusable Components` table and its
  per-file `**Reusables:**` lines unconditionally, JSON has always emitted its
  `reusables` array, and its only consumer was a template field the HTML
  template never referenced. **Removing it changes no behaviour, and no config
  file needs editing** — `encoding/json` ignores unknown keys, so a config
  still carrying `"show_reusables"` keeps working exactly as before. It was
  deliberately not turned into a real gate: switching it on would have to
  default to off to mean anything, which would either remove output people
  already depend on or hide the feature this release is about.
- `config.DetectHugoRoot` and its short-lived replacement
  `config.DetectRoot(contentDir, markers)` — superseded by
  `Profile.DetectRoot(contentDir, warn)`, which walks the same way but applies
  the profile's marker content predicates. The marker-list form was a trap: it
  matched on name and kind only, so a caller writing
  `config.DetectRoot(dir, mintlifyProfile.RootMarkers)` would silently let any
  file named `docs.json` select the Mintlify root. Callers wanting a root for
  a profile use `profile.DetectRoot(dir, nil)` (#11, #7).

## [0.4.0] - 2026-06-24

### Added

- Comprehensive test coverage across every package — analyzer, parser, config,
  report, and the CLI — raising total statement coverage from ~29% to ~83%
  (each package now ≥80%), with the staleness/date math fully exercised (#53).
- `internal/testutil` test helper: builds a temporary git repository and commits
  files with controlled author/committer dates, so blame/log timestamps and
  staleness results are deterministic in tests.
- Committed test fixtures under `internal/testutil/testdata/` — a sample Hugo
  site (Markdown/MDX docs, a shortcode with a traced `readFile` data dependency,
  and reusables) that the parser and analyzer tests load via the `testutil`
  helpers (`ReadFixture`, `CommitTree`).
- `.golangci.yml` (golangci-lint v2) with an **errcheck** policy plus `govet`,
  `ineffassign`, `staticcheck`, and `unused`. errcheck excludes best-effort
  console writes (`fmt.Print*`/`fmt.Fprint*`); the `QF1001`/`QF1012` quickfix
  opinions are disabled. Run with `golangci-lint run ./...`.
- Reports surface a `files_missing_history` count (JSON summary, Markdown, and a
  highlighted note in HTML), and the CLI prints a stderr warning when files
  cannot be assessed.

### Fixed

- Stale sections are no longer classified `fresh`. `threshold_days` and
  `staleness_levels` were applied independently, so e.g. `--threshold-days 30`
  with the default `warning: 90` reported a 45-day-old section as stale **and**
  labeled it `fresh`. `Config.Normalize` now clamps the warning tier to the
  threshold (tiers stay monotonic) (#54).
- Files with no git history (uncommitted, shallow clone, or not a git
  repository) are reported as **unknown** rather than silently passing as fresh;
  a stderr warning and a summary count make a misconfigured checkout visible
  (#55).
- An unknown section date now renders consistently across formats — `Unknown` /
  `—` with an `unknown` level — instead of `0` days in Markdown but a fabricated
  `999` days mislabeled `critical` in HTML (#56).
- The progress-reporter goroutine in `AnalyzeWithProgress` is now joined before
  the function returns, so its output can no longer race a caller writing to the
  same stream (caught by `go test -race`).
- `git.GetFileLastModified` resolves symlinks before computing the path relative
  to the git root, so a tracked file reached through a symlinked working tree
  (e.g. macOS `/var` → `/private/var`, or a symlinked checkout) is no longer
  reported as having no history.

### Changed

- The CLI entry point is split into a reentrant `runArgs(argv, stdout, stderr)`
  with its own `FlagSet`, so the full pipeline is testable; behavior is
  unchanged.

## [0.3.0] - 2026-06-22

### Added

- Configurable documentation-extension allowlist: analysis is restricted to
  `content_extensions` (default `.md`, `.markdown`, `.mdx`), also settable with
  the `--extensions` flag. Previously every non-binary file was analyzed,
  producing false positives on source, config, and dotfiles (#1).
- CI now builds and tests on Linux, Windows, and macOS (#2).
- Community-health and contributor docs: a tracked `CLAUDE.md`, this
  `CHANGELOG.md`, `CODE_OF_CONDUCT.md`, `SECURITY.md`, issue/PR templates, and
  Dependabot configuration.
- Test coverage across all packages — analyzer, parser, git, config, report (#4).

### Fixed

- Reports use forward-slash paths, so HTML sidebar navigation works and
  JSON/Markdown paths are portable on Windows (#22).
- CRLF line endings no longer leave a trailing carriage return in section
  titles (#5).
- `git blame` commit hashes are parsed from real `--line-porcelain` output; the
  field was previously always empty (#21).
- A documentation line longer than 64KB no longer aborts blame for the whole
  file (#23).
- Directory/pattern exclusion matches on path-segment boundaries, so excluding
  `docs` no longer also excludes `mydocs/` (#3).
- Markdown report table cells escape pipes and newlines, and section titles are
  truncated rune-safely (no broken multi-byte characters) (#24).
- `GetGitRoot` caches and returns its error on repeated calls (#6).

### Changed

- All GitHub Actions are pinned to commit SHAs for supply-chain safety.

### Removed

- Dead code: the unused root `templates/report.html` duplicate, the unused
  `trimKnownExt` helper, and the binary-extension blocklist superseded by the
  allowlist (#6, #1).

## [0.2.0] - 2025

Earlier releases predate this changelog; see the
[git history](https://github.com/noemaforge/rustydocs/commits/main) and
[releases](https://github.com/noemaforge/rustydocs/releases).

[Unreleased]: https://github.com/noemaforge/rustydocs/compare/v0.12.0...HEAD
[0.12.0]: https://github.com/noemaforge/rustydocs/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/noemaforge/rustydocs/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/noemaforge/rustydocs/compare/v0.9.1...v0.10.0
[0.9.1]: https://github.com/noemaforge/rustydocs/compare/v0.9.0...v0.9.1
[0.9.0]: https://github.com/noemaforge/rustydocs/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/noemaforge/rustydocs/compare/v0.7.1...v0.8.0
[0.7.1]: https://github.com/noemaforge/rustydocs/compare/v0.7.0...v0.7.1
[0.7.0]: https://github.com/noemaforge/rustydocs/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/noemaforge/rustydocs/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/noemaforge/rustydocs/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/noemaforge/rustydocs/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/noemaforge/rustydocs/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/noemaforge/rustydocs/releases/tag/v0.2.0
