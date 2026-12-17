package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/noemaforge/rustydocs/internal/git"
)

func TestReviewJSONOptionalMetadata(t *testing.T) {
	res, cfg := sampleResults()
	out := filepath.Join(t.TempDir(), "report.json")
	review := &git.Review{Base: "base", Head: "head", MergeBase: "merge", Root: "secret", Files: []git.ReviewFile{{Path: "docs/a.md", Status: "modified", ChangedLines: []git.LineRange{{Start: 3, End: 3}}, HunkLines: []git.LineRange{{Start: 1, End: 5}}}}}
	if err := GenerateReviewJSON(res, cfg, out, review); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	var decoded git.Review
	if err := json.Unmarshal(got["review"], &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Head != "head" || len(decoded.Files) != 1 || decoded.Files[0].ChangedLines[0].Start != 3 || decoded.Root != "" {
		t.Fatalf("review: %+v", decoded)
	}
	if err := GenerateJSON(res, cfg, out); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(out)
	got = nil
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["review"]; ok {
		t.Fatal("ordinary JSON contains review")
	}
}
