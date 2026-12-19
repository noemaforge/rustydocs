package parser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noemaforge/rustydocs/internal/config"
)

// Import recognition runs on every page of an import-map profile, several
// times per page: section parsing, review's page lead and the import map each
// ask for the page's declarations. These benchmarks pin its cost on a long
// page dense with fences and inline code (the span lookups that once
// rescanned every span per byte), on pathological import-looking lines (an
// import ending in an export once copied the rest of the page), on deeply
// nested containers and other adversarial Markdown and code, and on the
// per-page work a scan and a review do.
//
// Reproduce: go test ./internal/parser -run '^$' -bench BenchmarkImportScanning -benchmem

// denseImportPage is a long MDX page: two real imports, then 2000 sections,
// each with inline code, a component and a fenced import example.
func denseImportPage() string {
	return "---\ntitle: x\n---\n\nimport A from '/snippets/a.mdx'\nimport { B, C as D } from '/snippets/b.mdx' // note\n\n" +
		strings.Repeat("## Section\n\nSome prose with `code` and <A /> and import words.\n\n```js\nimport x from 'y'\n```\n\n", 2000)
}

func BenchmarkImportScanning(b *testing.B) {
	dense := denseImportPage()
	for _, bc := range []struct {
		name string
		src  string
	}{
		{"dense page", dense},
		{"unterminated block comments", strings.Repeat("import A from './a.mdx' /*\n", 16000)},
		{"unterminated clause comments", strings.Repeat("import /*\n", 16000)},
		{"open named imports", strings.Repeat("import { A,\n", 16000)},
		{"prose", strings.Repeat("import the module from the package, then\n", 16000)},
		{"imports ending in an export", strings.Repeat("import A from './a.mdx'; export const x = 1\n", 16000)},
		{"comment lines holding backticks", strings.Repeat("{/* the ` key */}\nimport A from './a.mdx' // `\n", 8000)},
		{"JSX and paragraphs", strings.Repeat("<Card title=\"x\">\n\ntext\nimport the module\n\n</Card>\n", 4000)},
	} {
		b.Run("declarations/"+bc.name, func(b *testing.B) {
			b.SetBytes(int64(len(bc.src)))
			for i := 0; i < b.N; i++ {
				importDeclarations(bc.src)
			}
		})
	}
	// Adversarial Markdown and code: each once cost time quadratic in its
	// size, or could (flowScalingCases).
	for _, bc := range flowScalingCases {
		src := bc.page(80000)
		b.Run("declarations/"+bc.name, func(b *testing.B) {
			b.SetBytes(int64(len(src)))
			for i := 0; i < b.N; i++ {
				importDeclarations(src)
			}
		})
	}

	dir := b.TempDir()
	page := filepath.Join(dir, "page.mdx")
	if err := os.WriteFile(page, []byte(dense), 0o600); err != nil {
		b.Fatal(err)
	}
	newRP := func(b *testing.B) *ReusablePatterns {
		rp, err := NewReusablePatternsFor(ReusableConfig{
			Patterns:   mintlifyPatternStrings,
			Extensions: []string{".mdx", ".md"},
			Root:       dir,
			Resolver:   config.ResolverPath,
			ImportMap:  true,
		})
		if err != nil {
			b.Fatal(err)
		}
		return rp
	}
	// What the analyzer does per page in a scan: chunk it, then resolve its
	// components through the page's import map.
	b.Run("page/scan", func(b *testing.B) {
		b.SetBytes(int64(len(dense)))
		for i := 0; i < b.N; i++ {
			rp := newRP(b)
			ParseChunks(dense, nil, false, rp)
			rp.importsFor(page)
		}
	})
	// What review adds per page and side: review sections and the page lead.
	b.Run("page/review", func(b *testing.B) {
		b.SetBytes(int64(len(dense)))
		for i := 0; i < b.N; i++ {
			rp := newRP(b)
			ParseReviewSections(dense, nil, rp)
			PageLead(dense, true)
			rp.importsFor(page)
		}
	})
}
