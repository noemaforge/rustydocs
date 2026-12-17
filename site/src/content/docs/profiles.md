---
title: Choose a profile
description: Select Markdown, GitBook, Hugo, Mintlify, Starlight, or Docusaurus and control which files Rustydocs scans.
---
A profile supplies the default file extensions, project markers, and rules for finding [shared content](../includes/). Start with automatic detection. Run `rustydocs --list-profiles` to check what your installed binary supports.

## Supported projects

| Profile | Default extensions | Common detection markers |
| --- | --- | --- |
| `markdown` | `.md`, `.markdown` | Fallback when no marker matches |
| `gitbook` | `.md` | `.gitbook.yaml` or `SUMMARY.md` |
| `hugo` | `.md`, `.markdown`, `.mdx` | `layouts/`, `themes/`, `hugo.toml`, `hugo.yaml`, `hugo.json`, or a Hugo config under `config/_default/` |
| `mintlify` | `.md`, `.mdx` | `docs.json` or `mint.json` containing Mintlify settings |
| `starlight` | `.md`, `.mdx`, `.mdoc` | Astro config that registers Starlight, or a package manifest that depends on it |
| `docusaurus` | `.md`, `.mdx` | `docusaurus.config.js` or `docusaurus.config.ts` |

Rustydocs walks upward from the content directory to the nearest matching marker. The search stops at the enclosing Git repository, walking through submodule boundaries. In a single directory, detection checks GitBook, Hugo, Mintlify, Starlight, then Docusaurus. A marker read failure produces a warning.

## Scan a Starlight project

For a repository with an Astro site under `site/`, run this from the repository root.

```bash
rustydocs --content-dir site/src/content/docs
```

The content directory selects what to scan. The project root bounds where Rustydocs can resolve supporting files. For this site the two paths are different.

## Override automatic detection

When a checkout omits the usual marker files, supply both the profile and the directory that contains your project.

```bash
rustydocs --content-dir docs --profile mintlify --project-root .
```

Setting `--project-root` alone leaves profile selection automatic. Set `--extensions` to replace the profile's file list. For example, scan only MDX pages while retaining Starlight's import rules.

```bash
rustydocs --profile starlight --content-dir src/content/docs --extensions .mdx
```

If the file count is lower than expected, check [exclusions](../configuration/#exclude-files-and-directories) and [scan diagnostics](../troubleshooting/).
