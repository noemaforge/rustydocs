package git

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// Read raw records, not quoted patch headers. Paths may contain tabs,
// newlines and pathspec magic. A rename has two NUL-delimited names.
func (r *Review) diffFiles() ([]ReviewFile, error) {
	out, err := r.git(nil, "diff", "--raw", "-z", "--no-abbrev", "--find-renames",
		"--no-ext-diff", "--no-textconv", "--ignore-submodules=all", r.MergeBase, r.Head, "--")
	if err != nil {
		return nil, err
	}
	files := []ReviewFile{}
	for len(out) > 0 {
		var header, path []byte
		header, out, _ = bytes.Cut(out, []byte{0})
		path, out, _ = bytes.Cut(out, []byte{0})
		fields := strings.Fields(string(header))
		if len(fields) != 5 || len(path) == 0 {
			return nil, fmt.Errorf("invalid Git raw diff record %q", header)
		}
		f := ReviewFile{Path: string(path), oldBlob: fields[2], newBlob: fields[3]}
		if fields[4][0] == 'R' {
			f.OldPath = f.Path
			path, out, _ = bytes.Cut(out, []byte{0})
			f.Path = string(path)
		}
		// A change of object type can remove or introduce a regular file.
		wasFile := strings.HasPrefix(fields[0], ":100")
		isFile := strings.HasPrefix(fields[1], "100")
		switch {
		case !wasFile && !isFile:
			continue
		case !isFile:
			f.Status = "deleted"
		case !wasFile:
			f.Status = "added"
		case f.OldPath != "":
			f.Status = "renamed"
		default:
			f.Status = "modified"
		}
		files = append(files, f)
	}
	return files, nil
}

// PopulateRanges generates patches only for selected pages. Comparing blobs
// avoids treating a rename as a whole-file addition or interpreting pathspecs.
func (r *Review) PopulateRanges() error {
	for i := range r.Files {
		f := &r.Files[i]
		if f.Status == "deleted" || f.oldBlob == f.newBlob {
			continue
		}
		if f.Status == "added" {
			data, err := r.git(nil, "cat-file", "blob", f.newBlob)
			if err != nil {
				return err
			}
			n := bytes.Count(data, []byte{'\n'})
			if len(data) > 0 && data[len(data)-1] != '\n' {
				n++
			}
			if n > 0 {
				f.ChangedLines = []LineRange{{1, n}}
				f.HunkLines = []LineRange{{1, n}}
			}
			continue
		}
		patch, err := r.git(nil, "-c", "diff.suppressBlankEmpty=false", "diff", "--no-color", "--no-ext-diff", "--no-textconv",
			"--text", "--unified=3", "--inter-hunk-context=0", f.oldBlob, f.newBlob, "--")
		if err != nil {
			return err
		}
		if err := f.readHunks(patch); err != nil {
			return fmt.Errorf("parse patch for %q: %w", f.Path, err)
		}
	}
	return nil
}

// Only '+' and context lines consume a head line. In particular, a deletion
// surrounded by context has a hunk, but no changed head lines.
func (f *ReviewFile) readHunks(patch []byte) error {
	line := 0
	for row := range bytes.SplitSeq(patch, []byte{'\n'}) {
		if bytes.HasPrefix(row, []byte("@@ ")) {
			fields := bytes.Fields(row)
			if len(fields) < 4 || fields[2][0] != '+' {
				return fmt.Errorf("invalid hunk header %q", row)
			}
			first, count, explicit := strings.Cut(string(fields[2][1:]), ",")
			if !explicit {
				count = "1"
			}
			start, err := strconv.Atoi(first)
			n, countErr := strconv.Atoi(count)
			if err != nil || countErr != nil || n < 0 || (n > 0 && start < 1) {
				return fmt.Errorf("invalid hunk range %q", fields[2])
			}
			line = start
			if n > 0 {
				f.HunkLines = append(f.HunkLines, LineRange{line, line + n - 1})
			}
			continue
		}
		if line == 0 || len(row) == 0 {
			continue
		}
		switch row[0] {
		case '+':
			if n := len(f.ChangedLines); n > 0 && f.ChangedLines[n-1].End == line-1 {
				f.ChangedLines[n-1].End = line
			} else {
				f.ChangedLines = append(f.ChangedLines, LineRange{line, line})
			}
			line++
		case ' ':
			line++
		}
	}
	return nil
}
