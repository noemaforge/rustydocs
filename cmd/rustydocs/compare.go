package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/noemaforge/rustydocs/internal/report"
)

func runCompare(argv []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("rustydocs compare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	before := fs.String("before", "", "Earlier JSON 2.0 snapshot")
	after := fs.String("after", "", "Later JSON 2.0 snapshot")
	output := fs.String("output", "", "Comparison JSON output path (default: stdout)")
	if err := fs.Parse(argv); err != nil {
		return err
	}
	if fs.NArg() != 0 || *before == "" || *after == "" {
		return fmt.Errorf("compare requires --before and --after")
	}
	b, beforeInfo, err := readSnapshot(*before)
	if err != nil {
		return err
	}
	a, afterInfo, err := readSnapshot(*after)
	if err != nil {
		return err
	}
	comparison, err := report.Compare(b, a)
	if err != nil {
		return err
	}
	if *output == "" {
		return encodeComparison(stdout, comparison)
	}
	if out, err := os.Stat(*output); err == nil {
		if os.SameFile(out, beforeInfo) || os.SameFile(out, afterInfo) {
			return fmt.Errorf("comparison output %q refers to an input snapshot", *output)
		}
		if !out.Mode().IsRegular() {
			return fmt.Errorf("comparison output %q is not a regular file", *output)
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	parent, name := filepath.Split(*output)
	if parent == "" {
		parent = "."
	}
	dir, err := os.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	return writeAtomicOutput(dir, name, func(w io.Writer) error {
		return encodeComparison(w, comparison)
	})
}

func readSnapshot(path string) (*report.JSONReport, os.FileInfo, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, nil, err
	}
	var snapshot report.JSONReport
	decoder := json.NewDecoder(file)
	if err := decoder.Decode(&snapshot); err != nil {
		return nil, nil, fmt.Errorf("decode %s: %w", path, err)
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			err = fmt.Errorf("unexpected additional JSON value")
		}
		return nil, nil, fmt.Errorf("decode %s: %w", path, err)
	}
	return &snapshot, info, nil
}

func encodeComparison(w io.Writer, comparison *report.Comparison) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(comparison)
}
