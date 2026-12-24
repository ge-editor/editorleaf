// editorleaf/buffer/closed_store.go
//
// The closed buffers of the workspaces: the files that were open in a
// workspace but not shown in any of its panes when the workspace was left (ge
// quit, or the workspace closed). The buffer list (C-x C-b) shows them after
// the open buffers so that they can be opened again. They are kept between
// sessions per workspace, in one JSON file of the state directory next to
// marks.json and readonly.json:
//
//	{
//	  "version": 1,
//	  "workspaces": [
//	    {
//	      "id": "3f0c…",                                  (Workspace.ID: the reference)
//	      "name": "ge-dev",                               (for the reader)
//	      "path": "/home/u/go/ge-dev/ge-dev.ge-workspace", (for the reader)
//	      "files": ["/home/u/go/ge-dev/ge/main.go", …]    (the most recently used first)
//	    }
//	  ]
//	}
//
// Unlike the view states it is not pruned by age or count, and a file that no
// longer exists stays too: an entry goes away only when the user removes it
// from the buffer list (Delete, or Enter on a file that is gone) or closes
// the buffer of the file (C-x k). The workspace is found by its ID; the name
// and the path are written for the person who reads the file, and are brought
// up to date whenever the list is written.
//
// The list of a workspace is replaced as a whole (UpdateClosedBuffers); the
// lists of the other workspaces, also those of workspaces that are not open in
// this process, are kept. The file is read again before it is written, and is
// written atomically. Two processes changing it at the very same moment may
// lose one of the two changes.

package buffer

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/ge-editor/gecore/state"
)

// ClosedBuffersFile returns the file of the closed buffers. Tests may replace
// it.
var ClosedBuffersFile = func() (string, error) {
	dir, err := state.StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "closed-buffers.json"), nil
}

const closedStoreVersion = 1

// ClosedBuffers is the list of closed buffers of one workspace: the paths of
// the files, the most recently used first. The workspace is described as for
// the locks (LockWorkspace).
type ClosedBuffers struct {
	LockWorkspace
	Files []string `json:"files"`
}

type closedStore struct {
	Version    int             `json:"version"`
	Workspaces []ClosedBuffers `json:"workspaces"`
}

// closedStoreMu serializes the reads and writes of this process.
var closedStoreMu sync.Mutex

// readClosedStore reads the file. A missing file, and a file of another
// version, are an empty list.
func readClosedStore() (closedStore, error) {
	file, err := ClosedBuffersFile()
	if err != nil {
		return closedStore{}, err
	}
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return closedStore{Version: closedStoreVersion}, nil
	}
	if err != nil {
		return closedStore{}, err
	}
	var cs closedStore
	if err := json.Unmarshal(b, &cs); err != nil {
		return closedStore{}, err
	}
	if cs.Version != closedStoreVersion {
		return closedStore{Version: closedStoreVersion}, nil
	}
	return cs, nil
}

// LoadClosedBuffers returns the closed buffers of the workspace id, the most
// recently used first (nil when it has none).
func LoadClosedBuffers(id string) ([]string, error) {
	closedStoreMu.Lock()
	defer closedStoreMu.Unlock()
	cs, err := readClosedStore()
	if err != nil {
		return nil, err
	}
	for _, w := range cs.Workspaces {
		if w.ID == id {
			return slices.Clone(w.Files), nil
		}
	}
	return nil, nil
}

// UpdateClosedBuffers replaces the lists of the workspaces of lists (found by
// their IDs) and keeps those of the others. current tells the name and the
// path of the workspaces open now by their IDs (ok false: not open), to bring
// the entries of the others up to date. A workspace left without files is
// dropped from the file. An entry without an ID is ignored.
//
// A file that cannot be read (broken JSON) is not overwritten: the error is
// returned and the lists of the other workspaces stay as they are on disk.
func UpdateClosedBuffers(lists []ClosedBuffers, current func(id string) (LockWorkspace, bool)) error {
	closedStoreMu.Lock()
	defer closedStoreMu.Unlock()

	cs, err := readClosedStore()
	if err != nil {
		return err
	}

	replace := make(map[string]ClosedBuffers, len(lists))
	for _, l := range lists {
		if l.ID != "" {
			replace[l.ID] = l
		}
	}

	out := closedStore{Version: closedStoreVersion}
	done := make(map[string]bool, len(replace))
	for _, w := range cs.Workspaces {
		if done[w.ID] {
			continue // a duplicate entry in the file
		}
		if l, ok := replace[w.ID]; ok {
			w = l
		} else if cur, ok := current(w.ID); ok {
			w.LockWorkspace = cur
		}
		done[w.ID] = true
		if len(w.Files) > 0 {
			out.Workspaces = append(out.Workspaces, w)
		}
	}
	for _, l := range lists {
		if l.ID == "" || done[l.ID] {
			continue
		}
		done[l.ID] = true
		if len(l.Files) > 0 {
			out.Workspaces = append(out.Workspaces, l)
		}
	}
	slices.SortFunc(out.Workspaces, func(a, b ClosedBuffers) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return writeClosedStore(out)
}

// writeClosedStore writes the lists. The caller holds closedStoreMu.
func writeClosedStore(out closedStore) error {
	file, err := ClosedBuffersFile()
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(file, append(b, '\n'))
}
