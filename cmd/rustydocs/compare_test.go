package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/noemaforge/rustydocs/internal/report"
	"github.com/noemaforge/rustydocs/internal/testutil"
)

func TestCompareOutputPreservesInputs(t *testing.T) {
	dir := t.TempDir()
	before := filepath.Join(dir, "before.json")
	after := filepath.Join(dir, "after.json")
	data := []byte("{\"version\":\"2.0\"}\n")
	for _, path := range []string{before, after} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"compare", "--before", before, "--after", after}
	for _, tt := range []struct {
		name, output, target string
		link                 func(string, string) error
	}{
		{name: "before", output: before},
		{name: "after", output: after},
		{name: "symlink", output: filepath.Join(dir, "symlink.json"), target: before, link: os.Symlink},
		{name: "hard link", output: filepath.Join(dir, "hardlink.json"), target: after, link: os.Link},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.link != nil {
				if err := tt.link(tt.target, tt.output); err != nil {
					t.Skipf("cannot create %s: %v", tt.name, err)
				}
			}
			if err := runArgs(append(args, "--output", tt.output), &bytes.Buffer{}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "refers to an input snapshot") {
				t.Fatalf("compare output should reject an input snapshot: %v", err)
			}
			for _, path := range []string{before, after, tt.output} {
				if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data) {
					t.Fatalf("snapshot at %s changed: %s, %v", path, got, err)
				}
			}
		})
	}

	output := filepath.Join(dir, "comparison.json")
	for range 2 {
		if err := runArgs(append(args, "--output", output), &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
	}
	var stdout bytes.Buffer
	if err := runArgs(args, &stdout, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(output)
	if err != nil || !bytes.Equal(raw, stdout.Bytes()) || !json.Valid(raw) {
		t.Fatalf("comparison output differs from stdout: %s, %v", raw, err)
	}
}

func TestCompareSnapshotsWithNewlyIgnoredFile(t *testing.T) {
	repo := testutil.NewRepo(t)
	t.Chdir(repo.Dir)
	repo.Commit(time.Now().AddDate(-1, 0, 0), "initial", map[string]string{
		"docs/ignored.md": "# Instructions\nStale content\n",
		"docs/other.md":   "# Other instructions\n",
	})
	scan := func() string {
		t.Helper()
		output := t.TempDir()
		args := []string{"--content-dir", "docs", "--output-dir", output}
		if err := runArgs(args, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(output, "stale-docs.json")
	}
	before := scan()
	if out, err := exec.Command("git", "rm", "--cached", "docs/ignored.md").CombinedOutput(); err != nil {
		t.Fatalf("untrack document: %v %s", err, out)
	}
	repo.Write(".gitignore", "/docs/ignored.md\n")
	after := scan()
	var stdout bytes.Buffer
	if err := runArgs([]string{"compare", "--before", before, "--after", after}, &stdout, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	var comparison report.Comparison
	if err := json.Unmarshal(stdout.Bytes(), &comparison); err != nil {
		t.Fatal(err)
	}
	for _, row := range comparison.Sections {
		if row.Before != nil && row.Before.Path == "docs/ignored.md" {
			if row.Status != "unmatched" || row.Resolved || !strings.Contains(row.Reason, "Git ignore rules") || len(comparison.Warnings) == 0 {
				t.Fatalf("ignored file lacks coverage warning: %+v", row)
			}
			return
		}
	}
	t.Fatal("missing evidence for the ignored document")
}
