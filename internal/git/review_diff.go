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
			if err := r.WholeFileRanges(f); err != nil {
				return err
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

// WholeFileRanges marks every head line of f as changed, as for an added
// file. A caller uses it for a page that enters the review selection, whose
// whole text is new to the reviewed scope even when Git saw a rename.
func (r *Review) WholeFileRanges(f *ReviewFile) error {
	f.ChangedLines, f.HunkLines, f.RemovedLines, f.RemovalAnchors, f.RemovalRuns = nil, nil, nil, nil, nil
	if f.Status == "deleted" {
		return nil
	}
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
	return nil
}

// BaseContent returns the merge-base content of f, or nil for an added file,
// which has none. It reads one blob, so a caller that needs only one side of
// a change pays for one read.
func (r *Review) BaseContent(f *ReviewFile) ([]byte, error) {
	if f.Status == "added" {
		return nil, nil
	}
	return r.git(nil, "cat-file", "blob", f.oldBlob)
}

// HeadContent returns the head content of f, or nil for a deleted file.
func (r *Review) HeadContent(f *ReviewFile) ([]byte, error) {
	if f.Status == "deleted" {
		return nil, nil
	}
	return r.git(nil, "cat-file", "blob", f.newBlob)
}

// appendLine extends the last range when line follows it, else starts one.
func appendLine(ranges []LineRange, line int) []LineRange {
	if n := len(ranges); n > 0 && ranges[n-1].End == line-1 {
		ranges[n-1].End = line
		return ranges
	}
	return append(ranges, LineRange{line, line})
}

// hunkRange parses one side of a hunk header, "+start,count" or "-start".
func hunkRange(field []byte) (start, count int, err error) {
	first, n, explicit := strings.Cut(string(field[1:]), ",")
	if !explicit {
		n = "1"
	}
	start, err = strconv.Atoi(first)
	count, countErr := strconv.Atoi(n)
	if err != nil || countErr != nil || count < 0 || start < 0 || (count > 0 && start < 1) {
		return 0, 0, fmt.Errorf("invalid hunk range %q", field)
	}
	return start, count, nil
}

// Only '+' and context lines consume a head line. In particular, a deletion
// surrounded by context has a hunk, but no changed head lines.
func (f *ReviewFile) readHunks(patch []byte) error {
	line, baseLine := 0, 0
	// anchor is the head position of the current run of removed lines, or
	// -1 outside a run. A run ends at context, the next hunk or the patch end;
	// a '+' line turns it into a replacement, which is not a removal anchor.
	anchor, runStart := -1, 0
	endRun := func() {
		if anchor >= 0 {
			f.RemovalAnchors = append(f.RemovalAnchors, anchor)
			f.RemovalRuns = append(f.RemovalRuns, LineRange{runStart, baseLine - 1})
		}
		anchor = -1
	}
	for row := range bytes.SplitSeq(patch, []byte{'\n'}) {
		if bytes.HasPrefix(row, []byte("@@ ")) {
			endRun()
			fields := bytes.Fields(row)
			if len(fields) < 4 || fields[1][0] != '-' || fields[2][0] != '+' {
				return fmt.Errorf("invalid hunk header %q", row)
			}
			start, n, err := hunkRange(fields[2])
			if err != nil {
				return err
			}
			baseStart, _, err := hunkRange(fields[1])
			if err != nil {
				return err
			}
			line, baseLine = start, baseStart
			if n > 0 {
				f.HunkLines = append(f.HunkLines, LineRange{line, line + n - 1})
			} else {
				// An empty head range names the line before it, so the
				// next head line is one past that.
				line++
			}
			continue
		}
		if line == 0 || len(row) == 0 {
			continue
		}
		switch row[0] {
		case '+':
			anchor = -1
			f.ChangedLines = appendLine(f.ChangedLines, line)
			line++
		case '-':
			if anchor < 0 {
				anchor, runStart = line-1, baseLine
			}
			f.RemovedLines = appendLine(f.RemovedLines, baseLine)
			baseLine++
		case ' ':
			endRun()
			line++
			baseLine++
		}
	}
	endRun()
	return nil
}
