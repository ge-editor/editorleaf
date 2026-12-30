// editorleaf/buffer/readonly_store.go
//
// The files the user made read-only (ESC x read-only, C-x C-q), kept between
// sessions per workspace, in one JSON file of the state directory next to
// marks.json:
//
//	{
//	  "version": 2,
//	  "workspaces": [
//	    {
//	      "id": "3f0c…",                                  (Workspace.ID: the reference)
//	      "name": "ge-dev",                               (for the reader)
//	      "path": "/home/u/go/ge-dev/ge-dev.ge-workspace", (for the reader)
//	      "files": ["/home/u/go/ge-dev/ge/main.go"]
//	    }
//	  ]
//	}
//
// A file is locked in the workspaces whose list has it, and only there: the
// buffers are shared by the workspaces, so the pane that shows a buffer gives
// it the lock of its own workspace (editorleaf/readonly.go). The workspace is
// found by its ID, which survives renames and moved workspace files; the name
// and the path are written for the person who reads the file, and are brought
// up to date whenever the list is written. "id" "" is the editor without a
// workspace.
//
// Unlike the view states it is not pruned by age or count: a lock is a
// protection the user asked for and must not go away by itself. Only the
// files that no longer exist, and the workspaces left without files, are
// dropped when the list is written.
//
// The list is read again when its file has changed (another ge process wrote
// it), so the processes see each other's locks; it is written atomically,
// after reading it again, while the lock of the state directory is held
// (filestore.WithLock).
//
// The file and its permission are never touched: the lock is of the buffer
// (editbuffer.SetLocked).

package buffer

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ge-editor/gecore/filestore"
	"github.com/ge-editor/gecore/state"
)

// ReadonlyStoreFile returns the file of the list of locked files. Tests may
// replace it.
var ReadonlyStoreFile = func() (string, error) {
	dir, err := state.StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "readonly.json"), nil
}

const readonlyStoreVersion = 2

// LockWorkspace is the workspace a lock is kept for.
type LockWorkspace struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	Path string `json:"path,omitempty"`
}

type readonlyWorkspace struct {
	LockWorkspace
	Files []string `json:"files"`
}

type readonlyStore struct {
	Version    int                 `json:"version"`
	Workspaces []readonlyWorkspace `json:"workspaces"`
}

func (rs *readonlyStore) find(id string) *readonlyWorkspace {
	for i := range rs.Workspaces {
		if rs.Workspaces[i].ID == id {
			return &rs.Workspaces[i]
		}
	}
	return nil
}

// The list as last read, and the modification time and size of its file
// then: it is read again only when they change.
var readonlyCache struct {
	sync.Mutex
	store   readonlyStore
	modTime time.Time
	size    int64
	loaded  bool
}

// readonlyKey is the name of path in the list: absolute, with the symbolic
// links resolved, so that a file opened through a link is the same file.
func readonlyKey(path string) string {
	abs := absPath(path)
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

// loadReadonlyStore returns the list, read again when its file changed. A
// missing file is an empty list. The caller holds readonlyCache.
func loadReadonlyStore() (readonlyStore, error) {
	c := &readonlyCache
	file, err := ReadonlyStoreFile()
	if err != nil {
		return readonlyStore{}, err
	}
	info, err := os.Stat(file)
	if errors.Is(err, os.ErrNotExist) {
		c.store, c.modTime, c.size, c.loaded = readonlyStore{}, time.Time{}, 0, true
		return c.store, nil
	}
	if err != nil {
		return readonlyStore{}, err
	}
	if c.loaded && info.ModTime().Equal(c.modTime) && info.Size() == c.size {
		return c.store, nil
	}

	b, err := os.ReadFile(file)
	if err != nil {
		return readonlyStore{}, err
	}
	var rs readonlyStore
	if err := json.Unmarshal(b, &rs); err != nil {
		return readonlyStore{}, err
	}
	if rs.Version != readonlyStoreVersion {
		// Version 1 (one list for all the workspaces) is not taken over: a
		// lock of it cannot be given to a workspace.
		rs = readonlyStore{}
	}
	c.store, c.modTime, c.size, c.loaded = rs, info.ModTime(), info.Size(), true
	return rs, nil
}

// IsLockedInStore reports whether the file of path is in the list of locked
// files of the workspace wsID.
func IsLockedInStore(wsID, path string) bool {
	if path == "" {
		return false
	}
	readonlyCache.Lock()
	defer readonlyCache.Unlock()
	rs, err := loadReadonlyStore()
	if err != nil {
		return false
	}
	w := rs.find(wsID)
	return w != nil && slices.Contains(w.Files, readonlyKey(path))
}

// CanStoreLock reports whether the lock of path can be kept between sessions:
// only an existing regular file can (not "unnamed", "*stdin*" or a file never
// saved).
func CanStoreLock(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// SetLockedInStore puts the file of path in the list of locked files of the
// workspace ws (locked) or takes it out. current tells the name and the path
// of the workspaces open now by their IDs (ok false: not open), to bring the
// entries up to date. The files that no longer exist, and the workspaces left
// without files, are dropped.
func SetLockedInStore(ws LockWorkspace, path string, locked bool, current func(id string) (LockWorkspace, bool)) error {
	readonlyCache.Lock()
	defer readonlyCache.Unlock()
	return withStoreLock(ReadonlyStoreFile, func() error {
		return setLockedInStore(ws, path, locked, current)
	})
}

// withStoreLock runs fn while no other ge can change the file.
func withStoreLock(file func() (string, error), fn func() error) error {
	path, err := file()
	if err != nil {
		return err
	}
	return filestore.WithLock(filepath.Dir(path), fn)
}

func setLockedInStore(ws LockWorkspace, path string, locked bool, current func(id string) (LockWorkspace, bool)) error {
	readonlyCache.loaded = false // what is in the file now counts
	rs, err := loadReadonlyStore()
	if err != nil {
		return err
	}
	key := readonlyKey(path)

	out := readonlyStore{Version: readonlyStoreVersion}
	found := false
	for _, w := range rs.Workspaces {
		if w.ID == ws.ID {
			found = true
			w.LockWorkspace = ws
		} else if cur, ok := current(w.ID); ok {
			w.LockWorkspace = cur
		}

		files := make([]string, 0, len(w.Files)+1)
		for _, f := range w.Files {
			if w.ID == ws.ID && f == key {
				continue
			}
			if _, err := os.Stat(f); err != nil {
				continue // removed or moved away
			}
			files = append(files, f)
		}
		if w.ID == ws.ID && locked {
			files = append(files, key)
		}
		slices.Sort(files)
		w.Files = slices.Compact(files)
		if len(w.Files) > 0 {
			out.Workspaces = append(out.Workspaces, w)
		}
	}
	if !found && locked {
		out.Workspaces = append(out.Workspaces, readonlyWorkspace{LockWorkspace: ws, Files: []string{key}})
	}
	slices.SortFunc(out.Workspaces, func(a, b readonlyWorkspace) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return writeReadonlyStore(out)
}

// writeReadonlyStore writes the list. The caller holds readonlyCache.
func writeReadonlyStore(out readonlyStore) error {
	file, err := ReadonlyStoreFile()
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(file, append(b, '\n')); err != nil {
		return err
	}
	readonlyCache.loaded = false // read what was written at the next lookup
	return nil
}
