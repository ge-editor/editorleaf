// editorleaf/buffer/view_state.go
//
// The view state of a file (the cursor position, the folded ranges and the
// display states of its images) kept between sessions, one small JSON file
// per file in ViewStateDir:
//
//	{"version":1,"path":"/home/u/notes.org",
//	 "cursor":{"row":120,"col":4,"line":"9c2e…"},
//	 "folds":[{"kind":"subtree","row":12,"line":"5a1f…"}],
//	 "embeds":[{"path":"/home/u/img/a.png","scale":1.5,"scroll_x":8}]}
//
// A file of its own per file, written atomically (a temporary file renamed),
// so that a state is read only when its file is opened, several ge processes
// do not take each other's states away, and a write cut short loses nothing
// else. The files not written for ViewStateMaxAge, and the oldest above
// ViewStateMaxFiles, are removed (once per process, at the first save).
//
// The rows are kept with a hash of their text ("line"), so that the state
// follows the rows when the file was changed by another program: a row whose
// text is not the same any more is looked for at the nearest row of the same
// text (for a fold, nearest to where the fold before it moved). A fold that
// is not found is dropped; a cursor that is not found stays at its row
// (clamped).
//
// It lives in package buffer (not editorleaf) because BufferSets creates
// buffers and must restore the state when a buffer is first created.
// Earlier versions kept the cursor positions in state.json ("editor:"+path):
// they are still read when a file has no view state, and are removed when one
// is written.

package buffer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash/fnv"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore/state"
)

// ViewStateDir returns the directory of the view states. Tests may replace
// it.
var ViewStateDir = func() (string, error) {
	dir, err := state.StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "views"), nil
}

const (
	viewStateVersion = 1

	// ViewStateMaxAge and ViewStateMaxFiles bound the view states that are
	// kept (pruneViewStates).
	ViewStateMaxAge   = 90 * 24 * time.Hour
	ViewStateMaxFiles = 1000
)

type viewState struct {
	Version int        `json:"version"`
	Path    string     `json:"path"`
	Cursor  viewCursor `json:"cursor"`
	Folds   []viewFold `json:"folds,omitempty"`
	// Embeds are the display states of the images (embed_state.go), by the
	// file of the image: an image added, removed or moved in the text does
	// not take the state of another one.
	Embeds []viewEmbed `json:"embeds,omitempty"`
}

type viewEmbed struct {
	Path    string  `json:"path"`
	Scale   float64 `json:"scale,omitempty"`
	ScrollX int     `json:"scroll_x,omitempty"`
}

type viewCursor struct {
	Row  int    `json:"row"`
	Col  int    `json:"col"`
	Line string `json:"line,omitempty"`
}

type viewFold struct {
	Kind string `json:"kind"`
	Row  int    `json:"row"`
	Line string `json:"line"`
}

// legacyState is the value earlier versions saved in state.json.
type legacyState struct {
	RowsPos editbuffer.RowsPos
}

func absPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}

func legacyKey(abs string) string { return "editor:" + abs }

// viewStateFile is the file of the view state of abs (an absolute path).
func viewStateFile(abs string) (string, error) {
	dir, err := ViewStateDir()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(abs))
	return filepath.Join(dir, hex.EncodeToString(sum[:16])+".json"), nil
}

// lineHash is the hash of the text of a row kept in a view state.
func lineHash(b []byte) string {
	h := fnv.New64a()
	h.Write(b)
	return strconv.FormatUint(h.Sum64(), 16)
}

func rowBytes(eb *editbuffer.EditBuffer, i int) []byte {
	return eb.Rows().Row(i).Bytes()
}

// SaveState stores the view state of m (its cursor position and folds) for
// the file of eb. A view in the first state of a file (the cursor at the
// start, nothing folded) removes the saved one.
//
// The folds are kept only while they are right for the text of eb (see
// Meta.FoldsVersion); the folds restored for a view that was never shown
// (RestoredFolds) are kept as they are.
func SaveState(eb *editbuffer.EditBuffer, m *Meta) error {
	if eb == nil || m == nil {
		return nil
	}
	abs := absPath(eb.GetPath())
	file, err := viewStateFile(abs)
	if err != nil {
		return err
	}
	state.AppState().Delete(legacyKey(abs))
	pruneOnce.Do(func() { pruneViewStates(filepath.Dir(file), time.Now()) })

	n := eb.Rows().Length()
	vs := viewState{Version: viewStateVersion, Path: abs}
	pos := m.RowsPos
	if pos.RowIndex >= 0 && pos.RowIndex < n {
		vs.Cursor = viewCursor{Row: pos.RowIndex, Col: pos.ColIndex, Line: lineHash(rowBytes(eb, pos.RowIndex))}
	}

	marks := m.Folds
	if !m.FoldsStarted {
		marks = m.RestoredFolds
	} else if m.FoldsVersion != eb.Version() {
		marks = nil
	}
	for _, f := range marks {
		if f.Row >= 0 && f.Row < n {
			vs.Folds = append(vs.Folds, viewFold{Kind: f.Kind, Row: f.Row, Line: lineHash(rowBytes(eb, f.Row))})
		}
	}
	sort.Slice(vs.Folds, func(i, j int) bool { return vs.Folds[i].Row < vs.Folds[j].Row })
	vs.Embeds = embedSavedList(eb)

	if vs.Cursor.Row == 0 && vs.Cursor.Col == 0 && len(vs.Folds) == 0 && len(vs.Embeds) == 0 {
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(vs)
	if err != nil {
		return err
	}
	return writeFileAtomic(file, b)
}

// writeFileAtomic writes b to file through a temporary file in the same
// directory, renamed over file.
func writeFileAtomic(file string, b []byte) error {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".view-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, file); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

var pruneOnce sync.Once

// pruneViewStates removes the view states of dir not written for
// ViewStateMaxAge, then the oldest ones above ViewStateMaxFiles, and the
// temporary files left by a write that was cut short.
func pruneViewStates(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type file struct {
		name string
		mod  time.Time
	}
	var kept []file
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		name := e.Name()
		switch {
		case filepath.Ext(name) == ".tmp":
			if now.Sub(info.ModTime()) > time.Hour {
				os.Remove(filepath.Join(dir, name))
			}
		case filepath.Ext(name) != ".json":
		case now.Sub(info.ModTime()) > ViewStateMaxAge:
			os.Remove(filepath.Join(dir, name))
		default:
			kept = append(kept, file{name, info.ModTime()})
		}
	}
	if len(kept) <= ViewStateMaxFiles {
		return
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].mod.After(kept[j].mod) })
	for _, f := range kept[ViewStateMaxFiles:] {
		os.Remove(filepath.Join(dir, f.name))
	}
}

// loadViewState reads the view state of abs. ok is false when there is none
// (or it cannot be read, or it is of another file).
func loadViewState(abs string) (vs viewState, ok bool) {
	file, err := viewStateFile(abs)
	if err != nil {
		return vs, false
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return vs, false
	}
	if json.Unmarshal(b, &vs) != nil || vs.Version != viewStateVersion || vs.Path != abs {
		return viewState{}, false
	}
	return vs, true
}

// rowLines gives the hashes of the rows of a buffer, each worked out once.
type rowLines struct {
	eb     *editbuffer.EditBuffer
	hashes map[int]string
}

func (rl *rowLines) at(r int) string {
	h, ok := rl.hashes[r]
	if !ok {
		h = lineHash(rowBytes(rl.eb, r))
		rl.hashes[r] = h
	}
	return h
}

// find returns the row that has the text of hash line, the one nearest to
// row (row itself first; the earlier one of two as near), not one that skip
// refuses. It returns -1 when there is none.
func (rl *rowLines) find(row int, line string, skip func(int) bool) int {
	n := rl.eb.Rows().Length()
	match := func(r int) bool {
		return r >= 0 && r < n && (skip == nil || !skip(r)) && rl.at(r) == line
	}
	row = min(max(row, 0), max(n-1, 0))
	for d := 0; row-d >= 0 || row+d < n; d++ {
		if match(row - d) {
			return row - d
		}
		if d > 0 && match(row+d) {
			return row + d
		}
	}
	return -1
}

// restoreState gives a freshly loaded bufferSet the view state saved for its
// file (the cursor position, and the folds for the first view to apply, see
// Meta.RestoredFolds), fitted to the current rows: the file may have changed
// since. It does nothing when no state was saved.
//
// Call it only when the bufferSet is created, never for an already open one.
func (bs *bufferSet) restoreState() {
	abs := absPath(bs.GetPath())
	vs, ok := loadViewState(abs)
	if !ok {
		var old legacyState
		if !state.AppState().Load(legacyKey(abs), &old) {
			return
		}
		vs = viewState{Cursor: viewCursor{Row: old.RowsPos.RowIndex, Col: old.RowsPos.ColIndex}}
	}

	for _, em := range vs.Embeds {
		if em.Path != "" {
			SetEmbedSavedView(bs.EditBuffer, em.Path, EmbedView{Scale: em.Scale, ScrollX: em.ScrollX})
		}
	}

	m := newMeta()
	m.RowsPos = editbuffer.RowsPos{RowIndex: vs.Cursor.Row, ColIndex: vs.Cursor.Col}
	rl := &rowLines{eb: bs.EditBuffer, hashes: map[int]string{}}
	if vs.Cursor.Line != "" {
		if r := rl.find(vs.Cursor.Row, vs.Cursor.Line, nil); r >= 0 && r != vs.Cursor.Row {
			m.RowsPos = editbuffer.RowsPos{RowIndex: r, ColIndex: vs.Cursor.Col}
		}
	}
	m.ClampRowsPos(bs.EditBuffer)
	m.PrevScreenPos.Col = ColumnUnknown // a byte index is not a column

	// The folds are in the order of their rows: each one is looked for
	// first where the one before it moved to.
	used := map[FoldMark]bool{}
	shift := 0
	for _, f := range vs.Folds {
		if f.Kind == "" || f.Line == "" {
			continue
		}
		taken := func(r int) bool { return used[FoldMark{Row: r, Kind: f.Kind}] }
		if r := rl.find(f.Row+shift, f.Line, taken); r >= 0 {
			mark := FoldMark{Row: r, Kind: f.Kind}
			used[mark] = true
			shift = r - f.Row
			m.RestoredFolds = append(m.RestoredFolds, mark)
		}
	}
	bs.PushMeta(m)
}
