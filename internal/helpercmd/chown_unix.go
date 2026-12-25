//go:build unix

package helpercmd

import (
	"io/fs"
	"os"
	"syscall"
)

func chown(path string, info fs.FileInfo) error {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	return os.Chown(path, int(st.Uid), int(st.Gid))
}
