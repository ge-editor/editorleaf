package buffer

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ge-editor/editorleaf/editbuffer"
)

func TestPathMoveMap(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real, link := filepath.Join(base, "real"), filepath.Join(base, "link")
	if err := os.MkdirAll(filepath.Join(real, "d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}

	file := NewPathMove(filepath.Join(real, "a"), filepath.Join(real, "b"))
	dir := NewPathMove(filepath.Join(real, "d"), filepath.Join(real, "e"))
	for _, c := range []struct {
		mv       *PathMove
		in, want string
	}{
		{file, filepath.Join(real, "a"), filepath.Join(real, "b")},
		{file, filepath.Join(link, "a"), filepath.Join(link, "b")},
		{file, filepath.Join(real, "ab"), ""},
		{file, "", ""},
		{dir, filepath.Join(real, "d", "x"), filepath.Join(real, "e", "x")},
		{dir, filepath.Join(link, "d", "x"), filepath.Join(real, "e", "x")},
		{dir, filepath.Join(real, "dd", "x"), ""},
	} {
		if got, _ := c.mv.Map(c.in); got != c.want {
			t.Errorf("Map(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestMoveStores(t *testing.T) {
	path, _ := viewStateEnv(t, "a\nb\nc\n")
	stores := t.TempDir()
	oldRO, oldClosed := ReadonlyStoreFile, ClosedBuffersFile
	ReadonlyStoreFile = func() (string, error) { return filepath.Join(stores, "ro.json"), nil }
	ClosedBuffersFile = func() (string, error) { return filepath.Join(stores, "closed.json"), nil }
	readonlyCache.loaded = false
	t.Cleanup(func() {
		ReadonlyStoreFile, ClosedBuffersFile = oldRO, oldClosed
		readonlyCache.loaded = false
	})
	none := func(string) (LockWorkspace, bool) { return LockWorkspace{}, false }
	ws := LockWorkspace{ID: "w"}

	m := newMeta()
	m.RowsPos = editbuffer.RowsPos{RowIndex: 2}
	if err := SaveState(loadedSet(t, path).EditBuffer, m); err != nil {
		t.Fatal(err)
	}
	if err := SetLockedInStore(ws, path, true, none); err != nil {
		t.Fatal(err)
	}
	if err := UpdateClosedBuffers([]ClosedBuffers{{LockWorkspace: ws, Files: []string{path, "/x"}}}, none); err != nil {
		t.Fatal(err)
	}

	check := func(p string) {
		t.Helper()
		bs := loadedSet(t, p)
		bs.restoreState()
		if got := bs.PopMeta().RowsPos.RowIndex; got != 2 {
			t.Errorf("cursor row %d, want 2", got)
		}
		if !IsLockedInStore("w", p) {
			t.Error("the lock did not follow")
		}
		if got, _ := LoadClosedBuffers("w"); !slices.Equal(got, []string{p, "/x"}) {
			t.Errorf("closed buffers: %v", got)
		}
	}

	// A file, then its directory.
	to := filepath.Join(filepath.Dir(path), "new.org")
	mv := NewPathMove(path, to)
	if err := os.Rename(path, to); err != nil {
		t.Fatal(err)
	}
	if err := MoveStores(mv, false); err != nil {
		t.Fatal(err)
	}
	check(to)

	dir, dir2 := filepath.Dir(to), filepath.Dir(to)+"-2"
	mv = NewPathMove(dir, dir2)
	if err := os.Rename(dir, dir2); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir2) })
	if err := MoveStores(mv, true); err != nil {
		t.Fatal(err)
	}
	check(filepath.Join(dir2, "new.org"))
}
