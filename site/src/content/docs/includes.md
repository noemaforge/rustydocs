---
title: Track shared content
description: See how Markdown imports, Hugo shortcodes, GitBook references and Mintlify snippets affect section age.
---
When an included file changes, the rendered page can change without a commit to the page itself. Rustydocs keeps the date of the section's own lines and compares it with the dates of the supporting files it resolves.

## Markdown imports

Starlight, Docusaurus, and Mintlify can follow static Markdown imports in MDX. For example, a page might render a shared note in one section.

```mdx
import Note from './_note.mdx'

## Install

<Note />

## Upgrade

Run the upgrade command.
```

A commit to `_note.mdx` can refresh **Install**. **Upgrade** keeps its own date. The import declaration alone contributes no freshness. Package and code imports, such as React components and `.astro` files, are skipped.

Docusaurus also supports project-root-relative Markdown paths. Aliases such as `@site` and `@theme` are skipped. See the [Docusaurus examples](https://github.com/noemaforge/rustydocs/blob/main/docs/docusaurus.md) for supported forms.

## Starlight and Markdoc

In `.mdoc` files, Rustydocs can follow a Markdoc partial.

```text
{% partial file="./_footer.mdoc" /%}
```

An import-free tag in a regular Markdown page does not establish this dependency.

## Mintlify

```mdx
<Snippet file="authentication.mdx" />
```

Check `snippets/`, `_snippets/` and the project root if a snippet fails to resolve. A path must match the on-disk case. Use `--project-root` if the Mintlify config is absent from the checkout.

## GitBook

Rustydocs recognizes GitBook include and content reference directives in Markdown. Use paths relative to the page and keep the target within the project.

```text
{% include "./shared/prerequisites.md" %}
{% content-ref url="./configuration.md" %}
```

## Hugo

For `{{< alert >}}`, Rustydocs checks `layouts/shortcodes/alert.html` before looking in theme layouts. It traces supported references such as `readFile`, `partial`, and `.Site.Data` to include supporting changes.

A symlink that leads outside the selected project root can cause support to be rejected. Review partial and unresolved dependencies in the [JSON report](../json/) before relying on a date.

## Plain Markdown

The Markdown profile has no default include syntax. Use [custom patterns](../configuration/#custom-reusable-content) if your project has a convention for shared files.
