//go:build !unix

package git

import "os"

// sameFileSystem reports true where Git does not compare devices.
func sameFileSystem(_, _ os.FileInfo) bool { return true }
