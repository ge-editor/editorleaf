// editorleaf/buffer/path_move.go
//
// What ge keeps by the path of a file follows the file when it is renamed in
// ge (editorleaf.RenameFile): the view states (view_state.go), the locks
// (readonly_store.go) and the closed buffers (closed_store.go).

package buffer

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// PathMove is the rename of a file or a directory: Map gives the new path of
// a file it moves. Make it, and call Map for the paths that may go through a
// symbolic link, before the rename: the old directory cannot be resolved
// afterwards (Map remembers the directories it resolved).
type PathMove struct {
	from, to         string // absolute
	realFrom, realTo string // with the directory resolved
	dirs             map[string]string
}

// NewPathMove is the rename of from to to.
func NewPathMove(from, to string) *PathMove {
	mv := &PathMove{from: absPath(from), to: absPath(to), dirs: map[string]string{}}
	mv.realFrom, mv.realTo = mv.real(mv.from), mv.real(mv.to)
	return mv
}

// real is path with the symbolic links of its directory resolved. The last
// element is not resolved: renaming a link renames the link.
func (mv *PathMove) real(path string) string {
	dir := filepath.Dir(path)
	r, ok := mv.dirs[dir]
	if !ok {
		var err error
		if r, err = filepath.EvalSymlinks(dir); err != nil {
			r = dir
		}
		mv.dirs[dir] = r
	}
	return filepath.Join(r, filepath.Base(path))
}

// Map returns the path that path (the renamed file, or a file under the
// renamed directory) has after the rename. ok is false for any other path.
func (mv *PathMove) Map(path string) (to string, ok bool) {
	if path == "" {
		return "", false
	}
	abs := absPath(path)
	if rest, ok := cutDir(abs, mv.from); ok {
		return mv.to + rest, true
	}
	rest, ok := cutDir(mv.real(abs), mv.realFrom)
	if !ok {
		return "", false
	}
	if rest == "" { // keep the way the path goes
		return filepath.Join(filepath.Dir(abs), filepath.Base(mv.to)), true
	}
	return mv.realTo + rest, true
}

// cutDir returns what follows dir in path ("" or "/..."), ok false when path
// is neither dir nor under it.
func cutDir(path, dir string) (rest string, ok bool) {
	rest, ok = strings.CutPrefix(path, dir)
	if !ok || rest != "" && rest[0] != filepath.Separator {
		return "", false
	}
	return rest, true
}

// mapFiles replaces the moved paths of files, and tells whether there was one.
func (mv *PathMove) mapFiles(files []string) ([]string, bool) {
	changed := false
	out := make([]string, 0, len(files))
	for _, f := range files {
		if to, ok := mv.Map(f); ok {
			f, changed = to, true
		}
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out, changed
}

// MoveStores makes the view states, the locks and the closed buffers follow
// mv. Call it after the rename; isDir tells that a directory was renamed.
// What cannot be written is returned as an error, the rest is done.
func MoveStores(mv *PathMove, isDir bool) error {
	return errors.Join(moveViewStates(mv, isDir), moveLocks(mv), moveClosedBuffers(mv))
}

func moveViewStates(mv *PathMove, isDir bool) error {
	if !isDir {
		return moveViewState(mv, mv.from)
	}
	// The names of the files are hashes: each one is read for its path.
	dir, err := ViewStateDir()
	if err != nil {
		return err
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return err
	}
	var errs error
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var vs struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(b, &vs) == nil {
			if _, ok := mv.Map(vs.Path); ok {
				errs = errors.Join(errs, moveViewState(mv, vs.Path))
			}
		}
	}
	return errs
}

// moveViewState writes the view state of from under its new path.
func moveViewState(mv *PathMove, from string) error {
	vs, ok := loadViewState(from)
	if !ok {
		return nil
	}
	if vs.Path, ok = mv.Map(from); !ok {
		return nil
	}
	for i, em := range vs.Embeds {
		if to, ok := mv.Map(em.Path); ok {
			vs.Embeds[i].Path = to
		}
	}
	oldFile, err := viewStateFile(from)
	if err != nil {
		return err
	}
	newFile, err := viewStateFile(vs.Path)
	if err != nil {
		return err
	}
	b, err := json.Marshal(vs)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(newFile, b); err != nil {
		return err
	}
	return os.Remove(oldFile)
}

func moveLocks(mv *PathMove) error {
	readonlyCache.Lock()
	defer readonlyCache.Unlock()
	return withStoreLock(ReadonlyStoreFile, func() error { return moveLocksLocked(mv) })
}

func moveLocksLocked(mv *PathMove) error {
	readonlyCache.loaded = false // what is in the file now counts
	rs, err := loadReadonlyStore()
	if err != nil {
		return err
	}
	out := readonlyStore{Version: readonlyStoreVersion}
	changed := false
	for _, w := range rs.Workspaces {
		var c bool
		w.Files, c = mv.mapFiles(w.Files)
		slices.Sort(w.Files)
		changed = changed || c
		out.Workspaces = append(out.Workspaces, w)
	}
	if !changed {
		return nil
	}
	return writeReadonlyStore(out)
}

func moveClosedBuffers(mv *PathMove) error {
	closedStoreMu.Lock()
	defer closedStoreMu.Unlock()
	return withStoreLock(ClosedBuffersFile, func() error { return moveClosedLocked(mv) })
}

func moveClosedLocked(mv *PathMove) error {
	cs, err := readClosedStore()
	if err != nil {
		return err
	}
	changed := false
	for i := range cs.Workspaces {
		var c bool
		cs.Workspaces[i].Files, c = mv.mapFiles(cs.Workspaces[i].Files)
		changed = changed || c
	}
	if !changed {
		return nil
	}
	return writeClosedStore(cs)
}
