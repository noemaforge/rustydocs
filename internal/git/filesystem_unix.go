//go:build unix

package git

import (
	"os"
	"syscall"
)

// sameFileSystem reports whether two files are on one device. Git's search
// for a repository does not cross to another one.
func sameFileSystem(a, b os.FileInfo) bool {
	first, ok := a.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	second, ok := b.Sys().(*syscall.Stat_t)
	return ok && first.Dev == second.Dev
}
