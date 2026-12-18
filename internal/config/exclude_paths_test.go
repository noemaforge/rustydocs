package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// validExcludePaths maps accepted exclude_paths spellings to their normal form.
var validExcludePaths = map[string]string{
	"index.mdx":                "index.mdx",
	"./index.mdx":              "index.mdx",
	`.\index.mdx`:              "index.mdx",
	"archive/intro.mdx":        "archive/intro.mdx",
	`archive\intro.mdx`:        "archive/intro.mdx",
	`guides\nested/x.md`:       "guides/nested/x.md",
	"guides//x.md":             "guides/x.md",
	"a/../b.md":                "b.md",
	"Index.MDX":                "Index.MDX",      // case is kept: matching is case-sensitive
	"*.mdx":                    "*.mdx",          // not a glob
	" spaced name.md\t":        "spaced name.md", // surrounding whitespace is trimmed
	"a b/c d.md":               "a b/c d.md",     // interior spaces are kept
	"..hidden/x.md":            "..hidden/x.md",  // a name starting with "..", not an escape
	"guides/..x.md":            "guides/..x.md",
	"deep/./path/../file.mdoc": "deep/file.mdoc",
	"\u00a0index.mdx\u2003":    "index.mdx", // any Unicode whitespace is trimmed
	"a/../b c.md":              "b c.md",
}

// invalidExcludePaths maps rejected spellings to a word their error carries.
var invalidExcludePaths = map[string]string{
	"":                       "empty",
	"   ":                    "empty",
	"/docs/index.mdx":        "absolute",
	`\docs\index.mdx`:        "absolute",
	`C:\docs\index.mdx`:      "absolute",
	"c:/docs/index.mdx":      "absolute",
	"C:index.mdx":            "absolute", // drive-relative on Windows
	`\\server\share\x.md`:    "absolute",
	"//server/share/x.md":    "absolute",
	"..":                     "escapes",
	"../index.mdx":           "escapes",
	`..\index.mdx`:           "escapes",
	"guides/../../index.mdx": "escapes",
	".":                      "content directory itself",
	"guides/..":              "content directory itself",
	"guides/":                "names a directory",
	`guides\`:                "names a directory",
	"guides/.":               "names a directory",
	`guides\.`:               "names a directory",
	"guides/x/..":            "names a directory",
	"./":                     "content directory itself",
	"a:notes.md":             "absolute", // drive-relative on Windows; rejected on every OS
	// Cleaning must not expose a form the raw checks reject.
	"./C:x.md":     "absolute",
	"a/../C:x.md":  "absolute",
	`.\c:x.md`:     "absolute",
	"./ x.md":      "whitespace",
	"a/../\tx.md":  "whitespace",
	"./\u00a0x.md": "whitespace",
}

// TestNormalizeExcludePath pins the #103 normalisation rules, which must be the
// same on every OS: a backslash is always a separator, the path is cleaned
// lexically, and anything that cannot name a file under the content directory
// is rejected with a reason.
func TestNormalizeExcludePath(t *testing.T) {
	for raw, want := range validExcludePaths {
		got, err := NormalizeExcludePath(raw)
		if err != nil || got != want {
			t.Errorf("NormalizeExcludePath(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for raw, reason := range invalidExcludePaths {
		got, err := NormalizeExcludePath(raw)
		if err == nil {
			t.Errorf("NormalizeExcludePath(%q) = %q, want an error", raw, got)
			continue
		}
		if !strings.Contains(err.Error(), reason) {
			t.Errorf("NormalizeExcludePath(%q) error %q, want it to mention %q", raw, err, reason)
		}
	}
}

// TestNormalizeExcludePath_Idempotent: every accepted entry normalises to a
// fixed point, NormalizeExcludePath(NormalizeExcludePath(x)) ==
// NormalizeExcludePath(x), so a normalised list (as the JSON config echoes it)
// can be fed back in unchanged. Cleaning must not expose a form the raw checks
// would reject, so each table entry is also tried behind prefixes that clean
// away.
func TestNormalizeExcludePath_Idempotent(t *testing.T) {
	inputs := []string{"C:x.md", "./C:x.md", "a/../C:x.md", "\u00a0index.mdx\u2003", "guides/./", "a//b.md"}
	for raw := range validExcludePaths {
		inputs = append(inputs, raw)
	}
	for raw := range invalidExcludePaths {
		inputs = append(inputs, raw)
	}
	for _, raw := range slices.Clone(inputs) {
		for _, prefix := range []string{"./", `.\`, "a/../", `a\..\`, "a/./../"} {
			inputs = append(inputs, prefix+raw)
		}
	}
	accepted := 0
	for _, raw := range inputs {
		once, err := NormalizeExcludePath(raw)
		if err != nil {
			continue
		}
		accepted++
		twice, err := NormalizeExcludePath(once)
		if err != nil || twice != once {
			t.Errorf("NormalizeExcludePath(%q) = %q, but NormalizeExcludePath(%q) = %q, %v", raw, once, once, twice, err)
		}
	}
	if accepted < len(validExcludePaths) {
		t.Errorf("only %d of %d inputs were accepted", accepted, len(inputs))
	}
}

func TestNormalizeExcludePaths(t *testing.T) {
	got, err := NormalizeExcludePaths([]string{"guides/index.mdx", "./index.mdx", "index.mdx", `.\index.mdx`, `guides\index.mdx`})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"guides/index.mdx", "index.mdx"}; !reflect.DeepEqual(got, want) {
		t.Errorf("NormalizeExcludePaths() = %q, want %q (sorted, duplicates collapsed)", got, want)
	}

	got, err = NormalizeExcludePaths(nil)
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("NormalizeExcludePaths(nil) = %#v, %v; want a non-nil empty list", got, err)
	}

	_, err = NormalizeExcludePaths([]string{"index.mdx", "../escape.md"})
	if err == nil || !strings.Contains(err.Error(), `exclude_paths[1]: "../escape.md" escapes`) {
		t.Errorf("error = %v, want it to name the key, index and entry", err)
	}
}

func TestParseExcludePathsFlag(t *testing.T) {
	got, err := ParseExcludePathsFlag(` index.mdx , ,archive\intro.mdx,`)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"index.mdx", "archive/intro.mdx"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ParseExcludePathsFlag() = %q, want %q", got, want)
	}
	if got, err := ParseExcludePathsFlag(" , "); err != nil || got != nil {
		t.Errorf("ParseExcludePathsFlag(blank) = %q, %v; want nothing", got, err)
	}
	for _, bad := range []string{"index.mdx,/abs.md", "../x.md", "guides/"} {
		_, err := ParseExcludePathsFlag(bad)
		if err == nil || !strings.HasPrefix(err.Error(), "--exclude-paths: ") {
			t.Errorf("ParseExcludePathsFlag(%q) error = %v, want one naming the flag", bad, err)
		}
	}
}

func TestLoadConfig_ExcludePaths(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		p := filepath.Join(dir, "c.json")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cfg, err := LoadConfig(write(`{"content_dir": ".", "exclude_paths": ["index.mdx", "archive/intro.mdx"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"index.mdx", "archive/intro.mdx"}; !reflect.DeepEqual(cfg.ExcludePaths, want) {
		t.Errorf("ExcludePaths = %q, want %q (kept as written)", cfg.ExcludePaths, want)
	}
	for _, bad := range []string{`""`, `"/etc/x.md"`, `"../x.md"`, `"C:\\x.md"`} {
		_, err := LoadConfig(write(`{"content_dir": ".", "exclude_paths": [` + bad + `]}`))
		if err == nil || !strings.Contains(err.Error(), "exclude_paths[0]") {
			t.Errorf("LoadConfig(exclude_paths [%s]) error = %v, want one naming the key", bad, err)
		}
	}
}

func TestConfigSelection(t *testing.T) {
	cfg := DefaultConfig()
	sel, err := cfg.Selection()
	if err != nil {
		t.Fatal(err)
	}
	if sel.ContentExtensions == nil || sel.ExcludePaths == nil || sel.ExcludeDirs == nil || sel.ExcludePatterns == nil {
		t.Errorf("Selection() = %#v, want non-nil lists", sel)
	}

	cfg.ContentExtensions = []string{".mdx"}
	cfg.ExcludePaths = []string{"./b.mdx", "a.mdx", "b.mdx"}
	cfg.ExcludeDirs = []string{"archive"}
	cfg.ExcludePatterns = []string{"*.gen.md"}
	cfg.NoDefaultExcludes = true
	sel, err = cfg.Selection()
	if err != nil {
		t.Fatal(err)
	}
	want := Selection{
		ContentExtensions: []string{".mdx"},
		ExcludePaths:      []string{"a.mdx", "b.mdx"},
		ExcludeDirs:       []string{"archive"},
		ExcludePatterns:   []string{"*.gen.md"},
		NoDefaultExcludes: true,
	}
	if !reflect.DeepEqual(sel, want) {
		t.Errorf("Selection() = %#v, want %#v", sel, want)
	}
	sel.ExcludeDirs[0] = "mutated"
	if cfg.ExcludeDirs[0] != "archive" {
		t.Error("Selection() must not alias the configuration's slices")
	}

	cfg.ExcludePaths = []string{"/abs.md"}
	if _, err := cfg.Selection(); err == nil {
		t.Error("Selection() with an absolute exclude_paths entry should fail")
	}
}
