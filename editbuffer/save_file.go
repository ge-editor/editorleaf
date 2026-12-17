package editbuffer

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// writeFileSafely writes data to path without ever leaving the file empty or
// half written: the data goes to a temporary file in the same directory,
// which is synced and then renamed over the file. A crash, a full disk or a
// failed write leaves the old file as it was.
//
// The rename makes a new file, so it is used only where the result is the
// same file as before for its users:
//   - a symbolic link is followed: the file it points to is replaced, and
//     the link stays a link;
//   - the permissions of the old file are given to the new one, and its
//     owner and group when they differ from ours (when that fails, for
//     example a file of another user that we may write, the file is written
//     in place as before);
//   - a file with more than one hard link is written in place, as before:
//     a new file would separate it from its other names.
//
// A file that does not exist yet is written with os.WriteFile (0644 less the
// umask), as before: there is nothing to lose.
func writeFileSafely(path string, data []byte) error {
	target := path
	if p, err := filepath.EvalSymlinks(path); err == nil {
		target = p
	}
	fi, err := os.Stat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return os.WriteFile(target, data, 0o644)
	}
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		// a device, a named pipe ...: there is no file to replace.
		return os.WriteFile(target, data, fi.Mode().Perm())
	}
	if fileLinkCount(fi) > 1 {
		return os.WriteFile(target, data, fi.Mode().Perm())
	}

	err = replaceFile(target, data, fi)
	if errors.Is(err, errWriteInPlace) {
		return os.WriteFile(target, data, fi.Mode().Perm())
	}
	return err
}

// errWriteInPlace tells writeFileSafely that the file cannot be replaced
// (no temporary file can be made next to it, or it cannot be given the old
// owner) and is to be written in place.
var errWriteInPlace = errors.New("editbuffer: write in place")

// replaceFile writes data to a temporary file next to target, with the
// permissions (and owner) of fi, and renames it over target.
func replaceFile(target string, data []byte, fi fs.FileInfo) (err error) {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(target)+".ge-*.tmp")
	if err != nil {
		return errWriteInPlace // e.g. a directory we may not write
	}
	name := tmp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(name)
		}
	}()

	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Chmod(name, fi.Mode().Perm()); err != nil {
		return err
	}
	if !sameOwner(name, fi) {
		if chownLike(name, fi) != nil {
			return errWriteInPlace
		}
	}
	if err = os.Rename(name, target); err != nil {
		return err
	}
	syncDir(dir)
	return nil
}

// syncDir makes the rename durable where the system allows it (best
// effort: a failure does not undo the save).
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
