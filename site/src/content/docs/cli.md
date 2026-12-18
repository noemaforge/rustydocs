---
title: CLI reference
description: Options for choosing inputs, controlling scan precision, and tuning Rustydocs.
---
```bash
rustydocs --content-dir ./docs --threshold-days 90 --output-dir ./reports
```

Use `rustydocs --help` to see the options for your installed version. A scan needs a content directory from the command line or a [JSON configuration file](../configuration/).

## Input and output

| Option | Effect |
| --- | --- |
| `--config PATH` | Load a JSON file before applying command-line settings. |
| `--content-dir PATH` | Scan this directory recursively. |
| `--output-dir PATH` | Write HTML, Markdown and JSON reports. Defaults to `./reports`. |
| `--profile NAME` | Force a [profile](../profiles/) instead of detecting one. |
| `--project-root PATH` | Set the project boundary for supporting content. The directory must exist. |
| `--reusables-dir PATH` | Set the directory for reusable component lookup. |
| `--extensions LIST` | Replace the default extensions with a comma-separated list such as `.md,.mdx`. |
| `--exclude-dirs LIST` | Append comma-separated directory names to configured exclusions. |
| `--exclude-paths LIST` | Append comma-separated file paths, relative to the content directory, to `exclude_paths`. Each path is matched exactly. See [exact file paths](../configuration/#exact-file-paths). |
| `--no-default-excludes` | Include normally skipped trees and ignored files. Explicit exclusions still apply. |

## Analysis

| Option | Effect |
| --- | --- |
| `--threshold-days N` | Flag sections older than this many days. Defaults to 90. |
| `--paragraph-level` | Split sections at paragraph breaks. |
| `--file-level-only` | Skip section analysis. Do not use this mode for a section-count gate. |
| `--workers N` | Set the number of concurrent workers. Defaults to the CPU count. |
| `--git-last-modified=false` | Disable the experimental batch lookup for file and reusable dates. |

The batch lookup is enabled by default and falls back to cached Git log queries when unavailable. Section dates still come from blame.

## Information

| Option | Effect |
| --- | --- |
| `--list-profiles` | Print the built-in profiles and exit. |
| `--version` | Print the version and available build information. |
| `--help` | Print usage and available flags. |

## Review a pull request

In a development build, `rustydocs review` analyzes the pages that changed between two revisions.

```bash
rustydocs review --base origin/main --head HEAD --config /trusted/rustydocs.json
```

| Option | Effect |
| --- | --- |
| `--base REV`, `--head REV` | Review the changes from the merge base of the two revisions to the head. Both are required. |
| `--config PATH` | Load a trusted JSON configuration file. |
| `--content-dir`, `--output-dir`, `--profile`, `--extensions` | Override the configuration, as for a scan. |
| `--exclude-paths PATHS` | Append exact file paths, relative to the content directory, to the configuration's `exclude_paths`. |
| `--compare` | Also write `comparison.json` with section evidence from the merge base and head. |
| `--snippet-impact=false` | Skip the scan for pages that use changed snippets. |
| `--agent-context` | Write one compact [agent context](../json/#hand-a-review-to-an-agent) JSON document to stdout. Report locations and warnings go to stderr. An argument error, or `-h`, also writes a failure document, with usage on stderr. |

The review uses only the configuration you pass it. See [GitHub Actions](../github-actions/#review-only-changed-pages).

## Automate a scan

Finding stale sections alone does not make the CLI fail. Inspect the [JSON output](../json/) for coverage and results. The [GitHub Actions example](../github-actions/) shows how to turn critical findings into a failed check.
