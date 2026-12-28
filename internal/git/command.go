package git

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Command returns the Git command that reads the repository at or above dir.
// Every Git process of a scan or a review starts here, because the content
// being read is not trusted: a directory in it can be laid out as a Git
// repository of its own, and Git started inside would adopt that directory's
// configuration, which can name programs to run.
//
// safe.bareRepository=explicit makes Git refuse such a directory. A checkout,
// a linked worktree and a submodule are found through their .git entry, which
// Git never lets a tree contain, and keep working. Git ignores the setting
// before version 2.38. Hooks and fsmonitor are switched off in any repository.
// The hook.<event>.enabled settings are for hooks the configuration defines,
// which core.hooksPath does not cover, and name the events the commands used
// here raise. They need Git 2.98; a review also turns off each hook by name,
// see Review.disableConfiguredHooks.
// These command-line settings take precedence over system, global, repository
// and environment-supplied configuration.
//
// A path is always a file's name, never a pattern, whatever the caller's
// GIT_*_PATHSPECS variables say: "[id].mdx" is one file. A command that needs a
// pattern passes --no-literal-pathspecs. GIT_CONFIG is dropped as well: only
// git config obeys it, and would read or write that file instead of the
// repository's configuration.
//
// --no-optional-locks keeps status from rewriting the index it reads.
func Command(dir string, args ...string) *exec.Cmd {
	disabledHooks := filepath.Join(dir, ".git", "rustydocs-disabled-hooks")
	options := []string{
		"--no-optional-locks",
		"-c", "core.hooksPath=" + disabledHooks,
		"-c", "hook.post-index-change.enabled=false",
		"-c", "hook.reference-transaction.enabled=false",
		"-c", "core.fsmonitor=false",
		"-c", "safe.bareRepository=explicit",
	}
	cmd := exec.Command("git", append(options, args...)...)
	cmd.Dir = dir
	cmd.Env = append(slices.DeleteFunc(cmd.Environ(), func(variable string) bool {
		name, _, _ := strings.Cut(variable, "=")
		return name == "GIT_CONFIG" || strings.HasPrefix(name, "GIT_") && strings.HasSuffix(name, "_PATHSPECS")
	}), "GIT_LITERAL_PATHSPECS=1")
	return cmd
}
