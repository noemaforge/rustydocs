---
title: Configuration file
description: Define a repeatable documentation scan in JSON and customize age thresholds, file selection, and reusable content.
---
Save a file named `rustydocs.json` at the repository root. Paths in this example assume you run the command from that directory.

```json
{
  "content_dir": "./docs",
  "output_dir": "./reports",
  "threshold_days": 90,
  "exclude_dirs": ["archive"],
  "exclude_patterns": ["*.generated.md", "translations/**"],
  "exclude_paths": ["index.mdx"],
  "staleness_levels": {
    "warning": 90,
    "caution": 180,
    "critical": 365
  }
}
```

```bash
rustydocs --config rustydocs.json
```

## Choose inputs

| Key | What to set |
| --- | --- |
| `content_dir` | Required directory to scan, unless you pass `--content-dir`. |
| `output_dir` | Directory for reports. Defaults to `./reports`. |
| `profile` | A [profile name](../profiles/) or an empty string for automatic detection. |
| `content_extensions` | Array such as `[".md", ".mdx"]` to replace the profile defaults. |
| `project_root` | Existing directory used for resolving includes. This replaces the deprecated `hugo_root` key. |

Explicit CLI values such as `--threshold-days 180` override the corresponding file settings. Directory and path exclusions from the command line are appended. Profile defaults supply missing settings.

## Set age thresholds

`threshold_days` controls whether a section is stale. `staleness_levels` assigns the labels shown in reports. Both use days. The example above shows the defaults.

Rustydocs lowers the warning age if it exceeds the reporting threshold. It raises caution to at least warning and critical to at least caution. Use ascending values to keep the effective settings predictable.

## Exclude files and directories

- `exclude_dirs` matches a directory name at any depth. For example, `["archive"]` skips both `archive/` and `guides/archive/`.
- `exclude_patterns` checks a file's name and its path relative to the content directory. Use `["archive/**"]` to skip only the top-level archive tree. This setting is available in JSON only.
- `exclude_paths` lists individual files by their exact path relative to the content directory. `["index.mdx"]` skips the root `index.mdx` and keeps `guides/index.mdx` and `api/index.mdx`. Use `--exclude-paths` to append entries from the command line.
- `no_default_excludes` defaults to `false`. Set it to `true` to turn off the built-in exclusions while keeping your explicit lists, including `exclude_paths`.

By default, Rustydocs skips dot-directories, `build`, `dist`, `node_modules`, `vendor`, nested standalone repositories, and Git-ignored untracked files. It follows submodules. The selected content root itself is always eligible.

### Exact file paths

Rustydocs compares each `exclude_paths` entry with a file's path relative to the content directory, not the repository root. If `content_dir` is `site/docs`, write `guides/setup.md` rather than `site/docs/guides/setup.md`.

- Matching is exact and case-sensitive. Rustydocs does not fall back to the file name or expand wildcards, so `*.mdx` names a file called `*.mdx`.
- Rustydocs trims surrounding whitespace from each entry, in the configuration file and on the command line, so a file whose name starts or ends with whitespace cannot be listed. Spaces inside a path are kept.
- A backslash is a path separator on every operating system, so `archive\intro.mdx` and `archive/intro.mdx` are the same entry. As a result, a file whose name contains a backslash cannot be listed. In JSON, write a backslash as `\\`.
- Rustydocs removes `./` and resolves `..` segments within the path, then ignores duplicate entries. Reports show the cleaned, sorted list.
- An empty entry in the configuration file, an absolute path such as `/docs/index.mdx` or `C:\docs\index.mdx`, a path that leaves the content directory such as `../index.mdx`, and a path that names a directory, such as `guides/`, `guides/.` or `guides/x/..`, are configuration errors. Blank items in a comma-separated `--exclude-paths` value are ignored, as they are for `--exclude-dirs`. Use `exclude_dirs` for a directory.
- A path that starts with a letter and a colon, such as `C:index.mdx`, is a Windows drive-relative path and is rejected on every operating system, including when it only appears after cleaning, as in `./C:index.mdx`. As a result, a root-level file named like `a:notes.md` cannot be listed on Linux or macOS either.
- An entry that matches no file prints a note on stderr and adds an `exclude_path_unmatched` diagnostic to the JSON report, in a scan and in `rustydocs review`. The run still succeeds. A review counts an entry as matched when it names a file in the head revision, including a symlinked page, or any path the pull request changed, including a deleted page or a renamed page's old path. A file below a directory that another exclusion skips is never visited, so it also appears as unmatched.

On the command line, separate entries with commas. Put a path that contains a comma in the configuration file.

## Adjust analysis

| Key | Default | Use |
| --- | --- | --- |
| `paragraph_level` | `false` | Review individual paragraphs within sections. |
| `file_level_only` | `false` | Skip section analysis for a file inventory. |
| `workers` | `0` | Use the CPU count, or set a positive limit. |
| `git_last_modified` | `true` | Try batch Git date lookups when supported. |

## Custom reusable content

Start with the [built-in rules](../includes/). For a project using a custom marker such as `[[include:warning]]`, add a `reusables` object to the configuration.

```json
{
  "content_dir": "docs",
  "reusables": {
    "dir": "shared",
    "extensions": [".md"],
    "patterns": ["\\[\\[include:([a-z-]+)\\]\\]"]
  }
}
```

The regular expression captures the reusable name. The doubled backslashes escape literal brackets in JSON. Check the resolved dependencies in a small scan before using a custom pattern across the whole repository.
