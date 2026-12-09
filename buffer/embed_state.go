// editorleaf/buffer/embed_state.go
//
// The display states of the embedded contents (images) kept for a file: the
// last one set in any view of it, by the file of the content. The views keep
// their own (Meta.EmbedViews); this is what is saved with the view state of
// the file (view_state.go) and what a new view starts with.

package buffer

import (
	"sort"
	"sync"

	"github.com/ge-editor/editorleaf/editbuffer"
)

var (
	embedSavedMu sync.Mutex
	embedSaved   = map[*editbuffer.EditBuffer]map[string]EmbedView{}
)

// EmbedSavedView returns the display state kept for the content of path in
// the file of eb.
func EmbedSavedView(eb *editbuffer.EditBuffer, path string) (EmbedView, bool) {
	embedSavedMu.Lock()
	defer embedSavedMu.Unlock()
	v, ok := embedSaved[eb][path]
	return v, ok
}

// SetEmbedSavedView keeps v as the display state of the content of path in
// the file of eb (the last one set in a view).
func SetEmbedSavedView(eb *editbuffer.EditBuffer, path string, v EmbedView) {
	embedSavedMu.Lock()
	defer embedSavedMu.Unlock()
	m := embedSaved[eb]
	if m == nil {
		m = map[string]EmbedView{}
		embedSaved[eb] = m
	}
	m[path] = v
}

// ReleaseEmbedSaved forgets the display states of the file of eb (its
// buffer is closed).
func ReleaseEmbedSaved(eb *editbuffer.EditBuffer) {
	embedSavedMu.Lock()
	defer embedSavedMu.Unlock()
	delete(embedSaved, eb)
}

// embedSavedList returns the display states of eb that are not the initial
// one, in the order of their paths.
func embedSavedList(eb *editbuffer.EditBuffer) []viewEmbed {
	embedSavedMu.Lock()
	defer embedSavedMu.Unlock()
	var out []viewEmbed
	for path, v := range embedSaved[eb] {
		if v == (EmbedView{}) {
			continue
		}
		out = append(out, viewEmbed{Path: path, Scale: v.Scale, ScrollX: v.ScrollX})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}
