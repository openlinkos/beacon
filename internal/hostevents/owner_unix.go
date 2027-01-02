//go:build unix

package hostevents

import (
	"io/fs"
	"syscall"
)

// ownerOf is the user ID that owns a file.
func ownerOf(fi fs.FileInfo) uint32 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Uid
	}
	return 0
}
