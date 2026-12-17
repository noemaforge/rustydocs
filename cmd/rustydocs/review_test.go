package main

import (
	"path/filepath"
	"testing"
)

func TestSnapshotPath(t *testing.T) {
	repo := t.TempDir()
	root := t.TempDir()
	cwd := filepath.Join(repo, "sub")
	got, err := snapshotPath(cwd, repo, root, "../docs")
	if err != nil || got != filepath.Join(root, "docs") {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := snapshotPath(cwd, repo, root, "../../outside"); err == nil {
		t.Fatal("accepted path outside repo")
	}
}
