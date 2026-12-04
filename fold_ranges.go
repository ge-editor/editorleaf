// editorleaf/fold_ranges.go
//
// The ranges of rows the buffer can fold (see syntax.Fold): the source the
// folding works from.

package editorleaf

import (
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/editorleaf/syntax"
)

// foldCache keeps the folds a syntax.Folder computed for a version of a
// buffer: they are asked for at every draw.
type foldCache struct {
	eb      *editbuffer.EditBuffer
	version uint64
	folds   []syntax.Fold
}

// foldRanges returns the folds of the buffer, sorted by Start, and a
// version that changes when they may have changed. The folds come from the
// Folder of the language when it has one, else from the outline of its
// parser. UI or draw goroutine (they do not run at the same time).
//
// The lowest bit of the version tells where the folds came from: 1 for a
// Folder (they are those of the text as it is now), 0 for an outline (it may
// still be on its way after an edit).
func (e *Editorleaf) foldRanges() ([]syntax.Fold, uint64) {
	eb := e.editBuffer
	if eb == nil {
		return nil, 0
	}
	if folder, ok := syntax.LookupFolder(e.modeName()); ok {
		ver := eb.Version()
		c := &e.foldCache
		if c.eb != eb || c.version != ver || c.folds == nil {
			rows := eb.Rows()
			src := make([][]byte, rows.Length())
			for i := range src {
				src[i] = []byte((*rows)[i])
			}
			folds := folder(src)
			if folds == nil {
				folds = []syntax.Fold{}
			}
			*c = foldCache{eb: eb, version: ver, folds: folds}
		}
		return c.folds, ver<<1 | 1
	}
	scopes, ver := syntax.OutlineOf(eb)
	return syntax.FoldsFromOutline(scopes), ver << 1
}
