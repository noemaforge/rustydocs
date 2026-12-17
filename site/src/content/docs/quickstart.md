---
title: Quickstart
description: Run your first Rustydocs scan and find a section to review.
---
Start at the root of a Git repository with committed Markdown files. The examples use a folder named `docs`. Substitute your own content directory if it lives elsewhere.

## Install Rustydocs

On macOS or Linux with Homebrew, run the following commands.

```bash
brew install noemaforge/tap/rustydocs
rustydocs --version
```

For Windows, Go, release binaries, or Docker, see [Installation](../installation/).

## Check your Git history

```bash
git rev-parse --is-shallow-repository
```

If Git prints `true`, run `git fetch --unshallow` before scanning. A shallow clone can make older sections look recently edited.

## Scan your documentation

```bash
rustydocs --content-dir ./docs --output-dir ./reports
```

By default, Rustydocs flags sections whose most recent change is more than **90 days** old. It detects the [documentation profile](../profiles/) from files near the content directory. Check the selected profile and file count in the terminal before interpreting the results.

## Pick a section to review

Open `reports/stale-docs.html` in a browser. Check the diagnostics first. Then choose a stale section, follow the file path and line numbers, and compare the instructions with the current product.

For example, yesterday's edit to **Install the CLI** can leave **Rotate keys** untouched for months. Rustydocs flags the older section even though the file changed yesterday. A section can still be accurate at that age.

## Adjust the review interval

For a slower release cycle, try a six-month review window.

```bash
rustydocs --content-dir ./docs --threshold-days 180 --output-dir ./reports-180
```

Using a different output directory keeps both scans available for comparison. Next, [interpret the reports](../reports/) or [run the scan in GitHub Actions](../github-actions/).
