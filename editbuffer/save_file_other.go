//go:build !unix

package editbuffer

import "io/fs"

// Without Unix owners and link counts (Windows), every file is replaced.

func fileLinkCount(fs.FileInfo) uint64    { return 1 }
func sameOwner(string, fs.FileInfo) bool  { return true }
func chownLike(string, fs.FileInfo) error { return nil }
