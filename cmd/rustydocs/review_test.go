package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRepositoryRelative(t *testing.T) {
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(repo, "docs")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	got, ok := repositoryRelative(repo, filepath.Join(repo, "docs", "nested"))
	if !ok || got != filepath.Join("docs", "nested") {
		t.Fatalf("mapped checkout path to %q, %v", got, ok)
	}
	if _, ok := repositoryRelative(repo, filepath.Join(repo, "..", "outside")); ok {
		t.Fatal("accepted path outside repository")
	}
	alias := filepath.Join(t.TempDir(), "checkout")
	if err := os.Symlink(repo, alias); err != nil {
		t.Fatal(err)
	}
	if got, ok := repositoryRelative(repo, filepath.Join(alias, "docs")); !ok || got != "docs" {
		t.Fatalf("mapped aliased checkout path to %q, %v", got, ok)
	}
}
