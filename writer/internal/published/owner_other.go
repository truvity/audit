//go:build !unix

package published

import "io/fs"

// ownerOf has no owner to read on a system without uids: the writer runs on Linux, and this file lets the command build elsewhere.
func ownerOf(fs.FileInfo) (uint32, bool) { return 0, false }
