package editorleaf

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/editorleaf/mark"
	"github.com/ge-editor/gecore/lang"
	"github.com/ge-editor/gecore/marks"
)

type renameTestMode struct {
	lang.Mode
	ext string
}

func (m renameTestMode) Name() string { return "rename-test" + m.ext }
func (m renameTestMode) HasMatchingExtension(p string) bool {
	return m.ext != "" && filepath.Ext(p) == m.ext
}
func (renameTestMode) IsFormattingBeforeSave() bool { return false }

func TestRenameFile(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if len(lang.Modes.GetModes()) == 0 {
		lang.Modes.Register(renameTestMode{})
	}
	lang.Modes.Register(renameTestMode{ext: ".renamed"})

	dir := t.TempDir()
	a := filepath.Join(dir, "sub", "a.txt")
	unsaved := filepath.Join(dir, "sub", "unsaved.txt")
	if err := os.MkdirAll(filepath.Dir(a), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	old := BufferSets
	BufferSets = &buffer.BufferSets{}
	t.Cleanup(func() { BufferSets = old })
	eb, _, _, err := BufferSets.GetFileAndMeta(a)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := BufferSets.GetFileAndMeta(unsaved); err != nil {
		t.Fatal(err)
	}
	mk := marks.Marks.Add(mark.NewMark(a, editbuffer.RowsPos{}, "one"))
	t.Cleanup(func() { marks.Marks.Remove(mk) })
	paths := 0
	eb.AddPathListener(func() { paths++ })

	// The name of a buffer that is not saved yet is taken.
	if _, err := RenameFile(a, unsaved); err == nil {
		t.Fatal("renamed to the path of another buffer")
	}
	if eb.GetPath() != a {
		t.Fatal("a refused rename changed the buffer")
	}

	// Another program changes the file before the rename: still noticed.
	if err := os.WriteFile(a, []byte("one two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(a, past, past); err != nil {
		t.Fatal(err)
	}

	b := filepath.Join(dir, "sub", "b.renamed")
	if n, err := RenameFile(a, b); err != nil || n != 1 {
		t.Fatalf("n = %d, err = %v", n, err)
	}
	if eb.GetPath() != b || eb.GetBase() != "b.renamed" || paths != 1 {
		t.Fatalf("path %s, base %s, %d notices", eb.GetPath(), eb.GetBase(), paths)
	}
	if got := (*eb.GetLangMode()).Name(); got != "rename-test.renamed" {
		t.Errorf("mode %s", got)
	}
	if !eb.ChangedOnDisk() || !eb.DiskDiffers() {
		t.Error("the change on disk was forgotten")
	}
	if lastMarkOfFile(b) == nil {
		t.Error("the mark did not follow")
	}

	// The directory: both buffers follow, and a save writes the new file only.
	if n, err := RenameFile(filepath.Join(dir, "sub"), filepath.Join(dir, "lib")); err != nil || n != 2 {
		t.Fatalf("n = %d, err = %v", n, err)
	}
	if _, err := eb.Save(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "lib", "b.renamed")); string(got) != "one\n" {
		t.Errorf("saved %q", got)
	}
	if _, err := os.Lstat(filepath.Join(dir, "sub")); !os.IsNotExist(err) {
		t.Error("the old directory came back")
	}
}
