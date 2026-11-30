//go:build unix

package published

import (
	"io/fs"
	"syscall"
)

// ownerOf is the uid that owns the file.
func ownerOf(fi fs.FileInfo) (uint32, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}
