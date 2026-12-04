package buffer

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore/lang"
	"github.com/ge-editor/gecore/state"
)

// textMode is the mode of the files of the tests (NewFile needs one).
type textMode struct{ lang.Mode }

func (textMode) Name() string                     { return "text" }
func (textMode) HasMatchingExtension(string) bool { return false }

func TestMain(m *testing.M) {
	if len(lang.Modes.GetModes()) == 0 {
		lang.Modes.Register(textMode{})
	}
	os.Exit(m.Run())
}

// viewStateEnv makes ViewStateDir a temporary directory and returns a file
// with text in another one.
func viewStateEnv(t *testing.T, text string) (path, views string) {
	t.Helper()
	views = t.TempDir()
	old := ViewStateDir
	ViewStateDir = func() (string, error) { return views, nil }
	t.Cleanup(func() { ViewStateDir = old })
	path = filepath.Join(t.TempDir(), "notes.org")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path, views
}

func loadedSet(t *testing.T, path string) *bufferSet {
	t.Helper()
	bs := newBufferSet(path)
	if err := bs.Load(); err != nil {
		t.Fatal(err)
	}
	return bs
}

func restored(t *testing.T, path string) *Meta {
	t.Helper()
	bs := loadedSet(t, path)
	bs.restoreState()
	if len(bs.GetMetas()) == 0 {
		return nil
	}
	return bs.PopMeta()
}

func TestViewStateRoundTrip(t *testing.T) {
	path, views := viewStateEnv(t, "a\nb\n* h\nc\n:END:\nd\n")
	bs := loadedSet(t, path)
	m := newMeta()
	m.RowsPos = editbuffer.RowsPos{RowIndex: 3, ColIndex: 1}
	m.Folds = []FoldMark{{Row: 4, Kind: "drawer"}, {Row: 2, Kind: "subtree"}}
	m.FoldsStarted = true
	m.FoldsVersion = bs.Version()
	if err := SaveState(bs.EditBuffer, m); err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(views); len(files) != 1 {
		t.Fatalf("files: %v", files)
	}

	got := restored(t, path)
	if got == nil || got.RowsPos != m.RowsPos {
		t.Fatalf("cursor: %+v", got)
	}
	want := []FoldMark{{Row: 2, Kind: "subtree"}, {Row: 4, Kind: "drawer"}}
	if !reflect.DeepEqual(got.RestoredFolds, want) || got.FoldsStarted || len(got.Folds) != 0 {
		t.Fatalf("folds: %+v", got)
	}

	// Changed by another program: the rows are followed by their text.
	os.WriteFile(path, []byte("x\ny\na\nb\n* h\nc\nd\n"), 0o644)
	got = restored(t, path)
	if got.RowsPos != (editbuffer.RowsPos{RowIndex: 5, ColIndex: 1}) {
		t.Fatalf("moved cursor: %+v", got.RowsPos)
	}
	if !reflect.DeepEqual(got.RestoredFolds, []FoldMark{{Row: 4, Kind: "subtree"}}) {
		t.Fatalf("moved folds (the drawer is gone): %+v", got.RestoredFolds)
	}

	// The first state removes the saved one.
	bs = loadedSet(t, path)
	if err := SaveState(bs.EditBuffer, newMeta()); err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(views); len(files) != 0 {
		t.Fatalf("not removed: %v", files)
	}
	if restored(t, path) != nil {
		t.Fatal("restored without a state")
	}
}

func TestViewStateFoldsOfAParkedView(t *testing.T) {
	path, _ := viewStateEnv(t, "* a\nx\n* b\ny\n")
	bs := loadedSet(t, path)

	// Restored but never shown: the restored folds are kept.
	m := newMeta()
	m.RestoredFolds = []FoldMark{{Row: 2, Kind: "subtree"}}
	SaveState(bs.EditBuffer, m)
	if got := restored(t, path); !reflect.DeepEqual(got.RestoredFolds, m.RestoredFolds) {
		t.Fatalf("parked: %+v", got)
	}

	// Folds of another version of the text are not saved.
	m = newMeta()
	m.RowsPos.RowIndex = 1
	m.FoldsStarted = true
	m.Folds = []FoldMark{{Row: 0, Kind: "subtree"}}
	m.FoldsVersion = bs.Version() + 1
	SaveState(bs.EditBuffer, m)
	if got := restored(t, path); len(got.RestoredFolds) != 0 || got.RowsPos.RowIndex != 1 {
		t.Fatalf("stale: %+v", got)
	}
}

func TestViewStateSameRows(t *testing.T) {
	// Two rows of the same text: each fold keeps its own.
	path, _ := viewStateEnv(t, "* h\nx\n* h\ny\n")
	bs := loadedSet(t, path)
	m := newMeta()
	m.FoldsStarted = true
	m.Folds = []FoldMark{{Row: 0, Kind: "subtree"}, {Row: 2, Kind: "subtree"}, {Row: 2, Kind: "body"}}
	m.FoldsVersion = bs.Version()
	SaveState(bs.EditBuffer, m)

	os.WriteFile(path, []byte("new\n* h\nx\n* h\ny\n"), 0o644)
	got := restored(t, path)
	want := []FoldMark{{Row: 1, Kind: "subtree"}, {Row: 3, Kind: "subtree"}, {Row: 3, Kind: "body"}}
	if !reflect.DeepEqual(got.RestoredFolds, want) {
		t.Fatalf("got %+v", got.RestoredFolds)
	}
}

func TestViewStateLegacy(t *testing.T) {
	path, _ := viewStateEnv(t, "a\nb\nc\n")
	abs := absPath(path)
	state.AppState().Save(legacyKey(abs), legacyState{RowsPos: editbuffer.RowsPos{RowIndex: 2, ColIndex: 1}})
	got := restored(t, path)
	if got == nil || got.RowsPos != (editbuffer.RowsPos{RowIndex: 2, ColIndex: 1}) {
		t.Fatalf("legacy: %+v", got)
	}

	bs := loadedSet(t, path)
	SaveState(bs.EditBuffer, got)
	var old legacyState
	if state.AppState().Load(legacyKey(abs), &old) {
		t.Fatal("the state.json entry is kept")
	}
	if got := restored(t, path); got.RowsPos.RowIndex != 2 {
		t.Fatalf("after: %+v", got)
	}
}

func TestPruneViewStates(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	write := func(name string, age time.Duration) {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte("{}"), 0o644)
		os.Chtimes(p, now.Add(-age), now.Add(-age))
	}
	write("old.json", ViewStateMaxAge+time.Hour)
	write("left.tmp", 2*time.Hour)
	write("busy.tmp", time.Minute)
	for i := 0; i < ViewStateMaxFiles+2; i++ {
		write(strconv.Itoa(i)+".json", time.Duration(i)*time.Minute)
	}
	pruneViewStates(dir, now)

	exists := func(name string) bool {
		_, err := os.Stat(filepath.Join(dir, name))
		return err == nil
	}
	if exists("old.json") || exists("left.tmp") || !exists("busy.tmp") {
		t.Fatal("old files")
	}
	last := strconv.Itoa(ViewStateMaxFiles-1) + ".json"
	if !exists("0.json") || !exists(last) || exists(strconv.Itoa(ViewStateMaxFiles)+".json") {
		t.Fatal("the oldest are not the ones removed")
	}
}
