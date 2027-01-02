package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/noemaforge/rustydocs/internal/config"
	"github.com/noemaforge/rustydocs/internal/report"
)

// exitPolicyFailed is the exit status of a scan that its policy fails. Any
// other failure, including a policy that could not be checked, exits 1.
const exitPolicyFailed = 3

const githubActionsUsage = "Write GitHub Actions annotations to stdout and append a summary to the file " +
	"GITHUB_STEP_SUMMARY names."

// policyFailure is the error of a scan whose stale sections break its policy.
type policyFailure struct{ reasons []string }

func (f *policyFailure) Error() string {
	return "the staleness policy failed: " + strings.Join(f.reasons, "; ")
}

// policyError turns the policy's answer into the run's error.
func policyError(result report.PolicyResult) error {
	if len(result.Incomplete) > 0 {
		return fmt.Errorf("the staleness policy could not be checked: %s", strings.Join(result.Incomplete, "; "))
	}
	if len(result.Violations) > 0 {
		return &policyFailure{reasons: result.Violations}
	}
	return nil
}

// exitStatus is the process exit status for run's error.
func exitStatus(err error) int {
	var failed *policyFailure
	switch {
	case err == nil:
		return 0
	case errors.As(err, &failed):
		return exitPolicyFailed
	}
	return 1
}

// githubActions carries a run's output to GitHub Actions. Workflow commands go
// to commands. Ordinary output goes through guards, because paths and
// references from a pull request could otherwise be read as commands.
type githubActions struct {
	commands io.Writer
	guards   []*commandGuard
}

// guard returns a writer for ordinary output on the same stream as w.
func (g *githubActions) guard(w io.Writer) io.Writer {
	guard := &commandGuard{w: w}
	g.guards = append(g.guards, guard)
	return guard
}

// publish writes the annotations and appends the job summary. root is the
// repository the output is about, and notices takes messages.
func (g *githubActions) publish(out report.GitHubOutput, root string, notices io.Writer) error {
	g.flush()
	if !checkedOut(root) {
		out = out.Unlinked()
	}
	omitted, err := out.WriteAnnotations(g.commands)
	if err != nil {
		return fmt.Errorf("unable to write GitHub annotations: %w", err)
	}
	if omitted > 0 {
		fmt.Fprintf(notices, "GitHub shows %d annotations of each level per step, so %d more are left out. The job summary lists the first 50 of each kind.\n",
			report.GitHubAnnotationLimit, omitted)
	}
	if path := os.Getenv("GITHUB_STEP_SUMMARY"); path != "" {
		if err := appendFile(path, out.Summary); err != nil {
			fmt.Fprintf(notices, "Warning: unable to write the job summary: %v\n", err)
		}
	}
	return nil
}

// checkedOut reports whether root is the repository GitHub's annotations link
// to. It is not when the workspace is a checkout and root is another
// repository inside it, such as a submodule.
func checkedOut(root string) bool {
	workspace := os.Getenv("GITHUB_WORKSPACE")
	if root == "" || workspace == "" || !config.IsRepoRoot(workspace) {
		return true
	}
	rootInfo, rootErr := os.Stat(root)
	workspaceInfo, workspaceErr := os.Stat(workspace)
	return rootErr != nil || workspaceErr != nil || os.SameFile(rootInfo, workspaceInfo)
}

// finish ends the run's output. It annotates a failure, and returns it with a
// message that is safe to print.
func (g *githubActions) finish(err error) error {
	g.flush()
	if err == nil {
		return nil
	}
	fmt.Fprintln(g.commands, report.GitHubAnnotation{Level: report.GitHubError, Message: "rustydocs: " + err.Error()})
	return &guardedError{err}
}

func (g *githubActions) flush() {
	for _, guard := range g.guards {
		guard.flush()
	}
}

func appendFile(path, text string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := io.WriteString(f, text)
	return errors.Join(writeErr, f.Close())
}

// guardedError is an error whose message holds no workflow command.
type guardedError struct{ err error }

func (e *guardedError) Error() string { return neutralizeCommands(e.err.Error()) }
func (e *guardedError) Unwrap() error { return e.err }

// commandGuard passes on whole lines with their workflow commands neutralized.
type commandGuard struct {
	w       io.Writer
	pending []byte
}

func (g *commandGuard) Write(p []byte) (int, error) {
	g.pending = append(g.pending, p...)
	end := bytes.LastIndexByte(g.pending, '\n') + 1
	if end == 0 {
		return len(p), nil
	}
	_, err := io.WriteString(g.w, neutralizeCommands(string(g.pending[:end])))
	g.pending = append(g.pending[:0], g.pending[end:]...)
	return len(p), err
}

// flush ends an unfinished line, so a command can follow on a line of its own.
func (g *commandGuard) flush() {
	if len(g.pending) > 0 {
		_, _ = g.Write([]byte("\n"))
	}
}

// neutralizeCommands keeps the GitHub runner from reading text as a workflow
// command. The runner takes "::name::" at the start of a line, after spaces,
// and the older "##[name]" anywhere in it, and a carriage return ends a line.
// Any byte that is not visible ASCII counts as a space here, since what it
// becomes depends on the encoding the runner reads.
func neutralizeCommands(text string) string {
	text = strings.ReplaceAll(text, "##[", "## [")
	if !strings.Contains(text, "::") {
		return text
	}
	var sb strings.Builder
	for len(text) > 0 {
		end := strings.IndexAny(text, "\r\n") + 1
		if end == 0 {
			end = len(text)
		}
		line := text[:end]
		text = text[end:]
		if rest := strings.TrimLeftFunc(line, func(r rune) bool { return r <= ' ' || r > '~' }); strings.HasPrefix(rest, "::") {
			line = line[:len(line)-len(rest)] + ": " + rest[1:]
		}
		sb.WriteString(line)
	}
	return sb.String()
}
