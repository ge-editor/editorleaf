package editbuffer

import (
	"errors"
	"io/fs"
	"os"
	"time"

	"github.com/ge-editor/editorleaf/charset"
)

// What the file looked like on disk when the buffer was last read from it or
// written to it. Comparing it with the file as it is now tells that another
// program changed the file.

// settleTime is how old the modification time of a changed file has to be
// before the change is reported. A program that is still writing the file
// would otherwise be reported (and read) half way through.
const settleTime = time.Second

type diskState struct {
	known   bool // the file existed when it was read or written
	modTime time.Time
	size    int64

	// ignored is the state of the file that the user decided not to reload.
	// It is not reported again until the file changes once more.
	ignored        bool
	ignoredModTime time.Time
	ignoredSize    int64

	// The file (known) is not on disk any more (RefreshDeleted): missing
	// is when that was first seen, deleted is set once it has been missing
	// for settleTime, deletedTold once the user was told.
	missing     time.Time
	deleted     bool
	deletedTold bool
}

func statRegular(path string) (modTime time.Time, size int64, ok bool) {
	if path == "" {
		return time.Time{}, 0, false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return time.Time{}, 0, false
	}
	return info.ModTime(), info.Size(), true
}

// recordDisk remembers the state of the file on disk now. A file that does
// not exist (a new buffer) is not known: nothing can have changed under it.
func (eb *EditBuffer) recordDisk() {
	mt, size, ok := statRegular(eb.path)
	eb.setDisk(mt, size, ok)
}

func (eb *EditBuffer) setDisk(mt time.Time, size int64, ok bool) {
	eb.disk = diskState{known: ok, modTime: mt, size: size}
}

// ChangedOnDisk reports whether the file was changed by someone else since
// the buffer was read from it or written to it.
//
// It is false for a buffer without a file, for a file that was deleted, for a
// file that was changed less than a second ago (it may still be written), for
// a change the user chose not to reload (IgnoreDiskChange) until the file
// changes again, and for a buffer whose file is not watched (SetDiskWatch).
// It only reads the state of the file; it is cheap enough to call every few
// seconds.
func (eb *EditBuffer) ChangedOnDisk() bool {
	if !eb.disk.known || eb.diskUnwatched {
		return false
	}
	mt, size, ok := statRegular(eb.path)
	if !ok {
		return false
	}
	if mt.Equal(eb.disk.modTime) && size == eb.disk.size {
		return false
	}
	if eb.disk.ignored && mt.Equal(eb.disk.ignoredModTime) && size == eb.disk.ignoredSize {
		return false
	}
	if age := time.Since(mt); age >= 0 && age < settleTime {
		return false // wait until the writer is done
	}
	return true
}

// SetDiskWatch sets whether the changes of the file on disk are watched for
// this buffer. Not watched, ChangedOnDisk is always false and a deletion is
// not told (DeletionUntold), so nothing is asked; DeletedOnDisk still shows
// it in the mode line, and DiskDiffers (the question before a save) is not
// affected. It lasts until the buffer is closed: saving and reloading keep
// it.
func (eb *EditBuffer) SetDiskWatch(watch bool) { eb.diskUnwatched = !watch }

// DiskWatched reports whether the changes of the file on disk are watched
// for this buffer (see SetDiskWatch). It is true unless they were turned off.
func (eb *EditBuffer) DiskWatched() bool { return !eb.diskUnwatched }

// IgnoreDiskChange makes ChangedOnDisk false for the file as it is now, until
// the file is changed again. The content of the buffer is not touched.
func (eb *EditBuffer) IgnoreDiskChange() {
	mt, size, ok := statRegular(eb.path)
	if !ok {
		return
	}
	eb.disk.ignored = true
	eb.disk.ignoredModTime = mt
	eb.disk.ignoredSize = size
}

// Reload replaces the content of the buffer with the file on disk and
// forgets the undo history, which does not fit the new content. The buffer
// is not modified afterwards. The listeners are notified with ChangeReset, so
// the syntax tree, the diagnostics and the language server follow.
//
// The buffer is left as it was when the file cannot be read.
func (eb *EditBuffer) Reload() error {
	// Stat before reading: a change during the read is then reported by
	// ChangedOnDisk instead of being lost.
	mt, size, ok := statRegular(eb.path)

	raw, err := os.ReadFile(eb.path)
	if err != nil {
		return err
	}
	return eb.replaceWith(charset.Open(raw), mt, size, ok)
}

// DiskDiffers reports whether the file on disk is not the one the buffer was
// read from or written to (another program wrote it). Unlike ChangedOnDisk it
// has no settle time and no "ignored" state: it is the question before a
// save, which would overwrite that change. A deleted file does not differ.
func (eb *EditBuffer) DiskDiffers() bool {
	if !eb.disk.known {
		return false
	}
	mt, size, ok := statRegular(eb.path)
	if !ok {
		return false
	}
	return !mt.Equal(eb.disk.modTime) || size != eb.disk.size
}

// RefreshDeleted looks whether the file the buffer was read from or written
// to is still on disk, and reports whether DeletedOnDisk changed. The file is
// taken as deleted once it has been missing for settleTime: a program that
// replaces a file by removing it and writing it again is not reported. A
// file that cannot be looked at for another reason (permissions, a directory
// that cannot be read) is not taken as deleted. It only reads the state of
// the file; it is cheap enough to call every few seconds.
func (eb *EditBuffer) RefreshDeleted() bool {
	return eb.refreshDeleted(time.Now())
}

func (eb *EditBuffer) refreshDeleted(now time.Time) bool {
	path := eb.DeletionProbePath()
	return eb.applyGone(path != "" && FileGone(path), now)
}

// DeletionProbePath is the path RefreshDeleted would look at, "" when there
// is none (no file was read or written). With FileGone and ApplyDeletionProbe
// the look can be made without the UI locked: the stat of a file on a slow
// file system (sshfs, NFS) must not hold the keys.
func (eb *EditBuffer) DeletionProbePath() string {
	if eb.disk.known {
		return eb.path
	}
	return ""
}

// FileGone reports whether path is not on disk. It touches no buffer: it may
// be called on any goroutine.
func FileGone(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// ApplyDeletionProbe is RefreshDeleted with the stat made already: gone is
// FileGone of path, which DeletionProbePath gave. A result for another path
// (the buffer was saved under another name since) is not used.
func (eb *EditBuffer) ApplyDeletionProbe(path string, gone bool) bool {
	if path != eb.DeletionProbePath() {
		return false
	}
	return eb.applyGone(path != "" && gone, time.Now())
}

func (eb *EditBuffer) applyGone(gone bool, now time.Time) bool {
	if !gone {
		eb.disk.missing = time.Time{}
		if !eb.disk.deleted {
			return false
		}
		eb.disk.deleted, eb.disk.deletedTold = false, false
		return true
	}
	if eb.disk.deleted {
		return false
	}
	if eb.disk.missing.IsZero() {
		eb.disk.missing = now
	}
	if now.Sub(eb.disk.missing) < settleTime {
		return false
	}
	eb.disk.deleted = true
	return true
}

// DeletedOnDisk reports whether the file the buffer was read from or written
// to was deleted (as RefreshDeleted last saw it). Saving the buffer or
// reloading it writes or reads the file anew and ends it.
func (eb *EditBuffer) DeletedOnDisk() bool { return eb.disk.deleted }

// DeletionUntold reports whether the file was deleted and the user was not
// told yet (MarkDeletionTold). A file that comes back and is deleted again is
// told again. It is false for a buffer whose file is not watched
// (SetDiskWatch).
func (eb *EditBuffer) DeletionUntold() bool {
	return eb.disk.deleted && !eb.disk.deletedTold && !eb.diskUnwatched
}

// MarkDeletionTold records that the user was told about the deletion.
func (eb *EditBuffer) MarkDeletionTold() { eb.disk.deletedTold = true }

// StateMark is the two-character state of the buffer as the mode line shows
// it, also used at the head of the rows of the buffer lists (C-x C-b, Alt+p):
//
//	DD  the file was deleted on disk (DeletedOnDisk)
//	%*  the file is read-only (IsFileReadonly), modified
//	%%  the file is read-only
//	R*  locked by the user (IsLocked, ESC x read-only), modified
//	R-  locked by the user
//	~*  modified, the file on disk is not watched (SetDiskWatch)
//	~-  the file on disk is not watched
//	**  modified
//	--  none of these
//
// The first ones win: a read-only buffer shows %% or %* also when its file is
// not watched (it is not saved, so nothing can be overwritten), and a buffer
// whose file is read-only shows %% also when it is locked.
func (eb *EditBuffer) StateMark() string {
	switch {
	case eb.DeletedOnDisk():
		return StateMarkDeleted
	case eb.IsFileReadonly() && eb.IsDirtyFlag():
		return "%*"
	case eb.IsFileReadonly():
		return "%%"
	case eb.IsLocked() && eb.IsDirtyFlag():
		return "R*"
	case eb.IsLocked():
		return "R-"
	case eb.diskUnwatched && eb.IsDirtyFlag():
		return "~*"
	case eb.diskUnwatched:
		return "~-"
	case eb.IsDirtyFlag():
		return "**"
	}
	return "--"
}

// StateMarkDeleted is the StateMark of a buffer whose file was deleted on
// disk; the mode line draws it in its own color.
const StateMarkDeleted = "DD"

// StateMarkNone is the blank of the width of a StateMark, for a row of a list
// that is not of an open buffer.
const StateMarkNone = "  "
