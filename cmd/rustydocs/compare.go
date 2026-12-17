package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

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
	read := func(path string) (*report.JSONReport, error) {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		var s report.JSONReport
		if err := json.NewDecoder(f).Decode(&s); err != nil {
			return nil, fmt.Errorf("decode %s: %w", path, err)
		}
		return &s, nil
	}
	b, err := read(*before)
	if err != nil {
		return err
	}
	a, err := read(*after)
	if err != nil {
		return err
	}
	c, err := report.Compare(b, a)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if *output != "" {
		return os.WriteFile(*output, data, 0600)
	}
	_, err = stdout.Write(data)
	return err
}
