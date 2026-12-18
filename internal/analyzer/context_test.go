package analyzer

import (
	"maps"
	"testing"
)

func TestChangedPaths(t *testing.T) {
	status := " M dir/edited sample.mdx\x00R  renamed.mdx\x00original.mdx\x00C  copy.mdx\x00source.mdx\x00 M trailing space .mdx \x00"
	want := map[string]bool{
		"dir/edited sample.mdx": true,
		"renamed.mdx":           true,
		"original.mdx":          true,
		"copy.mdx":              true,
		"trailing space .mdx ":  true,
	}
	if got := changedPaths(status); !maps.Equal(got, want) {
		t.Fatalf("changed paths = %v, want %v", got, want)
	}
}

func TestRegularTreePaths(t *testing.T) {
	tree := "100644 blob 012abc\tplain.mdx\x00" +
		"100755 blob 012abc\tpath with space/script.mdx\x00" +
		"100644 blob 012abc\tpath with tab\tname.mdx\x00" +
		"120000 blob 012abc\tsymlink.mdx\x00" +
		"040000 tree 012abc\tdirectory.mdx\x00" +
		"160000 commit 012abc\tgitlink.mdx\x00"
	want := map[string]bool{
		"plain.mdx":                  true,
		"path with space/script.mdx": true,
		"path with tab\tname.mdx":    true,
	}
	if got := regularTreePaths(tree); !maps.Equal(got, want) {
		t.Fatalf("regular files = %v, want %v", got, want)
	}
	if got := regularTreePaths(tree[:len(tree)-1]); got != nil {
		t.Fatalf("incomplete listing provided membership evidence: %v", got)
	}
}
