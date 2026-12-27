---
title: Read the reports
description: Interpret section ages, unknown history, severity levels, and changes from shared snippets.
---
A scan writes three views of the same results to the output directory, which defaults to `./reports`.

| File | Best for |
| --- | --- |
| `stale-docs.html` | Opening a self-contained report in your browser |
| `stale-docs.md` | Sharing a review list in a pull request |
| `stale-docs.json` | Filtering every analyzed section in scripts and CI |

## Check coverage first

Check for failed files, missing history, a shallow checkout, or an unexpected file count. A zero stale count can also mean that no files matched. Sections without usable dates are **unknown**. A partial history means some evidence was unavailable, even if a date appears.

## How a section gets its age

Rustydocs groups lines under Markdown headings beginning with `#`. A new heading starts a new section, including a nested heading. Heading examples in fenced code blocks stay inside the surrounding section. Prose before the first heading gets its own preamble.

In section mode, a page with no headings has one body section. Closed YAML or TOML frontmatter stays out of the body unless the page only contains frontmatter. Use `--paragraph-level` to split content at blank lines for a closer look.

Rustydocs uses Git blame to find the newest committed change to the section's lines. When the section uses [shared content](../includes/), a newer supporting file can advance its effective date. The scan compares both dates with the same cutoff and shows their ages separately.

| Example section | Own change | Shared content | Effective age |
| --- | --- | --- | --- |
| Install | 1 day ago | None | 1 day |
| Configure access | 300 days ago | 1 day ago | 1 day |
| Rotate keys | 142 days ago | None | 142 days |

At a 90-day threshold, **Configure access** has stale own content and a fresh effective date. In HTML and Markdown, find it under **Sections made fresh by snippets** with the supporting file and date. **Rotate keys** is stale by both dates.

A snippet's date is that of the last commit that changed its text. Moving or renaming a snippet without editing it leaves the date as it was.

Check **Unknown or partial history** for sections with missing own history or incomplete supporting evidence. They may still show an effective date from the Git evidence the scan found.

## When an age is a lower bound

**At least 200 days** means the newest change Git can show for that text dates back to the start of the repository's history. For example, a migration may have brought in instructions that were already years old. The section still counts as stale at a 90-day threshold.

Read the own and effective ages separately. If the **Configure access** section above came from the first commit, its own age would read **at least 300 days**. The snippet updated yesterday still gives it an effective age of one day.

A shallow clone can hide older commits. Fetch the full history before relying on these labels. The [JSON reference](../json/#trace-a-shared-change) describes the flags for each age.

## Prioritize the review

By default, warning starts at 90 days, caution at 180, and critical at 365. Each tier starts at its configured age. The separate stale flag compares the precise timestamp with the reporting cutoff. Use `is_stale` to select the review list, then `severity` to prioritize it.

For example, with `--threshold-days 180`, a 120-day-old section can have warning severity while staying outside the review list.

See the [JSON reference](../json/) for queries or [configuration](../configuration/) to change the thresholds.

## Find pages that rely on shared content

The reusable component table counts the pages and sections that reference each
supporting file. The same section can reference a file several times without
increasing either count. Use the [JSON lookup](../json/#find-consumers-of-a-snippet)
to get the individual reference locations.
