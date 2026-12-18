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
