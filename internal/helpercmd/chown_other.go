//go:build !unix

package helpercmd

import "io/fs"

// chown is only needed inside Linux helper containers.
func chown(string, fs.FileInfo) error { return nil }
