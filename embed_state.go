// editorleaf/embed_state.go
//
// The display states of the embedded contents kept for a file: the last one
// set in any view of it (buffer/embed_state.go), and what is released when
// the file is closed.

package editorleaf

import (
	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/editorleaf/embed"
	"github.com/ge-editor/gecore/graphics"
)

func embedSavedView(eb *editbuffer.EditBuffer, path string) (buffer.EmbedView, bool) {
	return buffer.EmbedSavedView(eb, path)
}

func setEmbedSavedView(eb *editbuffer.EditBuffer, path string, v buffer.EmbedView) {
	buffer.SetEmbedSavedView(eb, path, v)
}

func init() {
	buffer.OnRemove(releaseEmbeds)
}

// releaseEmbeds deletes from the terminal the images of the file of eb,
// which is closed, and forgets what was read of them. An image that another
// file shows too is given to the terminal again when it is drawn.
func releaseEmbeds(eb *editbuffer.EditBuffer) {
	if eb == nil || eb.Rows() == nil {
		return
	}
	m := eb.GetLangMode()
	if m == nil || *m == nil {
		return
	}
	d, ok := embed.LookupDetector(normalizeModeName((*m).Name()))
	if !ok {
		return
	}
	backend := graphics.Current()
	seen := map[string]bool{}
	rows := eb.Rows()
	for i := range rows.Length() {
		spec, ok := d([]byte(*rows.Row(i)))
		if !ok {
			continue
		}
		path := embed.ResolvePath(eb.GetPath(), spec.Target)
		if seen[path] {
			continue
		}
		seen[path] = true
		if backend != nil {
			if c := embed.Load(path); c.Key != "" {
				backend.ReleaseKey(c.Key)
			}
		}
		embed.Forget(path)
	}
}
