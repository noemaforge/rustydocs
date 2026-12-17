package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMapInputPathsIncludesLegacyAlias(t *testing.T) {
	cfg := DefaultConfig()
	if err := json.Unmarshal([]byte(`{"content_dir":"docs","hugo_root":"site","output_dir":"reports"}`), cfg); err != nil {
		t.Fatal(err)
	}
	if err := cfg.MapInputPaths(func(s string) (string, error) { return "/snapshot/" + s, nil }); err != nil {
		t.Fatal(err)
	}
	if cfg.ContentDir != "/snapshot/docs" || cfg.legacyHugoRoot != "/snapshot/site" || cfg.OutputDir != "reports" {
		t.Fatalf("unexpected mapping: %+v", cfg)
	}
	if !strings.HasPrefix(cfg.legacyHugoRoot, "/snapshot/") {
		t.Fatal("legacy root escaped mapping")
	}
}
