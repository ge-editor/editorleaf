//go:build unix

package editbuffer

import (
	"io/fs"
	"os"
	"syscall"
)

// fileLinkCount is the number of hard links of fi (1 when it is not known).
func fileLinkCount(fi fs.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 1
}

// sameOwner reports whether the file name has the owner and group of fi.
func sameOwner(name string, fi fs.FileInfo) bool {
	want, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return true
	}
	cur, err := os.Stat(name)
	if err != nil {
		return false
	}
	got, ok := cur.Sys().(*syscall.Stat_t)
	if !ok {
		return true
	}
	return got.Uid == want.Uid && got.Gid == want.Gid
}

// chownLike gives the file name the owner and group of fi.
func chownLike(name string, fi fs.FileInfo) error {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	return os.Chown(name, int(st.Uid), int(st.Gid))
}
