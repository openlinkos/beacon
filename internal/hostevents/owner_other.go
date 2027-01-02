//go:build !unix

package hostevents

import "io/fs"

func ownerOf(fs.FileInfo) uint32 { return 0 }
