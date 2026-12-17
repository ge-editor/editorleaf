package editbuffer

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeAt(t *testing.T, path, content string, mod time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func TestChangedOnDiskIgnoreAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.txt")
	base := time.Now().Add(-time.Hour)
	writeAt(t, path, "one\n", base)

	eb := NewEditBuffer(nil)
	eb.UndoAction = NewUndoStack()
	eb.SetPath(path)
	if err := eb.Load(); err != nil {
		t.Fatal(err)
	}
	if eb.ChangedOnDisk() {
		t.Fatal("a file that was just read is not changed")
	}

	writeAt(t, path, "two\nthree\n", base.Add(time.Minute))
	if !eb.ChangedOnDisk() {
		t.Fatal("the change by another program was not noticed")
	}

	// "No": not asked again for this change ...
	eb.IgnoreDiskChange()
	if eb.ChangedOnDisk() {
		t.Fatal("an ignored change is reported again")
	}
	// ... but asked again when the file changes once more.
	writeAt(t, path, "four\n", base.Add(2*time.Minute))
	if !eb.ChangedOnDisk() {
		t.Fatal("a newer change was not noticed after an ignored one")
	}

	if err := eb.Reload(); err != nil {
		t.Fatal(err)
	}
	if eb.ChangedOnDisk() {
		t.Fatal("the file was reloaded, so it is not changed")
	}
	// "four" and the empty row after the final newline, like Load.
	if got := eb.Rows().Length(); got != 2 {
		t.Fatalf("rows = %d, want 2", got)
	}
	if eb.IsDirtyFlag() {
		t.Fatal("a reloaded buffer is not modified")
	}
}

func TestChangedOnDiskWaitsUntilTheWriterIsDone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.txt")
	writeAt(t, path, "one\n", time.Now().Add(-time.Hour))

	eb := NewEditBuffer(nil)
	eb.SetPath(path)
	if err := eb.Load(); err != nil {
		t.Fatal(err)
	}

	// Changed just now: it may still be written.
	writeAt(t, path, "two\n", time.Now())
	if eb.ChangedOnDisk() {
		t.Fatal("a file that is being written is reported")
	}
}

func TestDiskDiffersHasNoSettleTimeAndSetPathResets(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	writeAt(t, path, "one\n", time.Now().Add(-time.Hour))

	eb := NewEditBuffer(nil)
	eb.SetPath(path)
	if err := eb.Load(); err != nil {
		t.Fatal(err)
	}
	if eb.DiskDiffers() {
		t.Fatal("just read")
	}
	writeAt(t, path, "two\n", time.Now()) // changed just now
	if !eb.DiskDiffers() {
		t.Fatal("an overwrite has to be noticed at once")
	}

	// Save as: the state of the old path is not compared with the new one.
	other := filepath.Join(dir, "b.txt")
	writeAt(t, other, "x\n", time.Now().Add(-time.Hour))
	eb.SetPath(other)
	if eb.DiskDiffers() {
		t.Fatal("the new path was compared with the state of the old one")
	}
}

func TestRefreshDeleted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.txt")
	base := time.Now().Add(-time.Hour)
	writeAt(t, path, "one\n", base)

	eb := NewEditBuffer(nil)
	eb.UndoAction = NewUndoStack()
	eb.SetPath(path)
	if err := eb.Load(); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if eb.refreshDeleted(now) || eb.DeletedOnDisk() {
		t.Fatal("a file that is there is not deleted")
	}

	os.Remove(path)
	// Missing for less than settleTime: it may be written again.
	if eb.refreshDeleted(now) || eb.DeletedOnDisk() {
		t.Fatal("deleted at once")
	}
	if !eb.refreshDeleted(now.Add(settleTime)) || !eb.DeletedOnDisk() || !eb.DeletionUntold() {
		t.Fatal("the deletion was not noticed")
	}
	if eb.ChangedOnDisk() || eb.DiskDiffers() {
		t.Fatal("a deleted file is not a changed one")
	}
	if eb.refreshDeleted(now.Add(2 * settleTime)) {
		t.Fatal("reported twice")
	}
	eb.MarkDeletionTold()
	if eb.DeletionUntold() {
		t.Fatal("told")
	}

	// Back (git checkout ...): the mark goes, a changed file is asked about.
	writeAt(t, path, "two\n", base.Add(time.Minute))
	if !eb.refreshDeleted(now.Add(3*settleTime)) || eb.DeletedOnDisk() {
		t.Fatal("the file came back")
	}
	if !eb.ChangedOnDisk() {
		t.Fatal("the file that came back differs")
	}

	// Deleted again: told again.
	os.Remove(path)
	eb.refreshDeleted(now.Add(4 * settleTime))
	eb.refreshDeleted(now.Add(5 * settleTime))
	if !eb.DeletionUntold() {
		t.Fatal("a second deletion is not told")
	}

	// Saving writes the file anew (Save ends with recordDisk; the test
	// buffer has no language mode for Save itself).
	writeAt(t, path, "three\n", base.Add(2*time.Minute))
	eb.recordDisk()
	if eb.DeletedOnDisk() {
		t.Fatal("saved, but still deleted")
	}
	if eb.refreshDeleted(now.Add(6 * settleTime)) {
		t.Fatal("a saved file is there")
	}
}

func TestRefreshDeletedWithoutFile(t *testing.T) {
	eb := NewEditBuffer(nil)
	eb.UndoAction = NewUndoStack()
	eb.SetPath(filepath.Join(t.TempDir(), "new.txt")) // never written
	eb.refreshDeleted(time.Now())
	if eb.refreshDeleted(time.Now().Add(settleTime)) || eb.DeletedOnDisk() {
		t.Fatal("a file that never existed is not deleted")
	}
}

func TestDiskWatchOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.txt")
	base := time.Now().Add(-time.Hour)
	writeAt(t, path, "one\n", base)

	eb := NewEditBuffer(nil)
	eb.UndoAction = NewUndoStack()
	eb.SetPath(path)
	if err := eb.Load(); err != nil {
		t.Fatal(err)
	}
	if !eb.DiskWatched() || eb.StateMark() != "--" {
		t.Fatalf("watched=%v mark=%q", eb.DiskWatched(), eb.StateMark())
	}

	eb.SetDiskWatch(false)
	if eb.StateMark() != "~-" {
		t.Errorf("mark = %q, want ~-", eb.StateMark())
	}
	writeAt(t, path, "two\n", base.Add(time.Minute))
	if eb.ChangedOnDisk() {
		t.Error("a change is reported for a buffer that is not watched")
	}
	// The question before a save still sees it.
	if !eb.DiskDiffers() {
		t.Error("DiskDiffers must not depend on the watch")
	}
	// Reloading keeps the watch off.
	if err := eb.Reload(); err != nil {
		t.Fatal(err)
	}
	if eb.DiskWatched() {
		t.Error("reload turned the watch on")
	}

	// A deletion is not told, but the mode line shows it.
	now := time.Now()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	eb.refreshDeleted(now)
	eb.refreshDeleted(now.Add(settleTime))
	if !eb.DeletedOnDisk() || eb.DeletionUntold() || eb.StateMark() != StateMarkDeleted {
		t.Errorf("deleted=%v untold=%v mark=%q", eb.DeletedOnDisk(), eb.DeletionUntold(), eb.StateMark())
	}

	eb.SetDiskWatch(true)
	if !eb.DeletionUntold() {
		t.Error("watched again: the deletion is not told")
	}
}

// The stat made without the UI locked (FileGone) is not used for a buffer
// whose path changed in between.
func TestApplyDeletionProbe(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	writeAt(t, path, "one\n", time.Now().Add(-time.Hour))
	eb := NewEditBuffer(nil)
	eb.UndoAction = NewUndoStack()
	eb.SetPath(path)
	if err := eb.Load(); err != nil {
		t.Fatal(err)
	}
	probe := eb.DeletionProbePath()
	if probe != path {
		t.Fatalf("probe path = %q", probe)
	}
	os.Remove(path)
	gone := FileGone(probe)
	if !gone {
		t.Fatal("FileGone: the file is there")
	}
	eb.SetPath(filepath.Join(dir, "b.txt")) // saved under another name meanwhile
	if eb.ApplyDeletionProbe(probe, gone) {
		t.Fatal("a look at the old path was used")
	}
}
