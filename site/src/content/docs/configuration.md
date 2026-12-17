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

Explicit CLI values such as `--threshold-days 180` override the corresponding file settings. Directory exclusions from the command line are appended. Profile defaults supply missing settings.

## Set age thresholds

`threshold_days` controls whether a section is stale. `staleness_levels` assigns the labels shown in reports. Both use days. The example above shows the defaults.

Rustydocs lowers the warning age if it exceeds the reporting threshold. It raises caution to at least warning and critical to at least caution. Use ascending values to keep the effective settings predictable.

## Exclude files and directories

- `exclude_dirs` matches a directory name at any depth. For example, `["archive"]` skips both `archive/` and `guides/archive/`.
- `exclude_patterns` checks a file's name and its path relative to the content directory. Use `["archive/**"]` to skip only the top-level archive tree. This setting is available in JSON only.
- `no_default_excludes` defaults to `false`. Set it to `true` to turn off the built-in exclusions while keeping your explicit lists.

By default, Rustydocs skips dot-directories, `build`, `dist`, `node_modules`, `vendor`, nested standalone repositories, and Git-ignored untracked files. It follows submodules. The selected content root itself is always eligible.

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
