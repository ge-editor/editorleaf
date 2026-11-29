package editorleaf

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/editorleaf/editbuffer"
)

func TestFirstOpenBuffer(t *testing.T) {
	a, b, c := editbuffer.NewFile("a.txt"), editbuffer.NewFile("b.txt"), editbuffer.NewFile("c.txt")
	open := map[*editbuffer.EditBuffer]bool{a: true, b: true} // c was closed
	isOpen := func(eb *editbuffer.EditBuffer) bool { return open[eb] }

	list := []*editbuffer.EditBuffer{c, b, a} // the most recent first
	if got := firstOpenBuffer(list, nil, isOpen); got != b {
		t.Errorf("got %v, want b (c is closed)", got)
	}
	// The buffer that is being closed is not chosen.
	if got := firstOpenBuffer(list, b, isOpen); got != a {
		t.Errorf("got %v, want a", got)
	}
	if got := firstOpenBuffer([]*editbuffer.EditBuffer{b}, b, isOpen); got != nil {
		t.Errorf("got %v, want nil: nothing is left", got)
	}
	if got := firstOpenBuffer(nil, nil, isOpen); got != nil {
		t.Errorf("empty list: got %v, want nil", got)
	}
}

// chdirTemp moves to an empty directory (a file called "unnamed" must not
// exist) for the test.
func chdirTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(old) })
	return dir
}

func TestIsPristineUnnamed(t *testing.T) {
	dir := chdirTemp(t)

	unnamed := editbuffer.NewFile("")
	if err := unnamed.New(); err != nil {
		t.Fatal(err)
	}
	if !isPristineUnnamed(unnamed) {
		t.Error("a new empty unnamed buffer is not pristine")
	}

	other := editbuffer.NewFile(filepath.Join(dir, "a.txt"))
	if err := other.New(); err != nil {
		t.Fatal(err)
	}
	if isPristineUnnamed(other) {
		t.Error("a buffer of a file is pristine")
	}
	if isPristineUnnamed(nil) {
		t.Error("nil is pristine")
	}

	// A file that is really called "unnamed" is not an empty buffer.
	if err := os.WriteFile(filepath.Join(dir, "unnamed"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	onDisk := editbuffer.NewFile("")
	if err := onDisk.New(); err != nil {
		t.Fatal(err)
	}
	if isPristineUnnamed(onDisk) {
		t.Error("the file unnamed on the disk is pristine")
	}
}

func withBufferSets(t *testing.T, bss *buffer.BufferSets) {
	t.Helper()
	old := BufferSets
	BufferSets = bss
	t.Cleanup(func() { BufferSets = old })
}

func TestNewUnnamedIsAlwaysNew(t *testing.T) {
	chdirTemp(t)
	withBufferSets(t, &buffer.BufferSets{})

	a, err := BufferSets.NewUnnamed()
	if err != nil {
		t.Fatal(err)
	}
	b, err := BufferSets.NewUnnamed()
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Error("two workspaces would share what is typed")
	}
	if len(*BufferSets) != 2 {
		t.Errorf("len = %d, want 2", len(*BufferSets))
	}
}

func TestReleaseUnusedUnnamed(t *testing.T) {
	dir := chdirTemp(t)
	file := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// The start up: the file and, made by "ge --work x" for lack of a file, an
	// "unnamed" that no pane shows.
	bss, err := buffer.NewBufferSets([]string{file})
	if err != nil {
		t.Fatal(err)
	}
	withBufferSets(t, bss)
	if _, err := BufferSets.NewUnnamed(); err != nil {
		t.Fatal(err)
	}
	if len(*BufferSets) != 2 {
		t.Fatalf("len = %d, want 2", len(*BufferSets))
	}

	ReleaseUnusedUnnamed()
	if len(*BufferSets) != 1 || (*BufferSets)[0].GetPath() != file {
		t.Errorf("the unnamed buffer was not closed: %d buffers", len(*BufferSets))
	}

	// The last buffer is kept, even when it is an empty "unnamed".
	only, err := buffer.NewBufferSets(nil) // one unnamed
	if err != nil {
		t.Fatal(err)
	}
	withBufferSets(t, only)
	ReleaseUnusedUnnamed()
	if len(*BufferSets) != 1 {
		t.Errorf("the last buffer was closed: %d buffers", len(*BufferSets))
	}
}
