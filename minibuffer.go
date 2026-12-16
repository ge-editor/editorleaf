// editorleaf/minibuffer.go

package editorleaf

import (
	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/editorleaf/diagnostic"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/editorleaf/spell"
	"github.com/ge-editor/editorleaf/syntax"
	"github.com/ge-editor/gecore/screen"
	"github.com/ge-editor/locale"
)

func newMinibuffer() *Editorleaf {
	eb := editbuffer.NewFile("*minibuffer*")
	eb.New()
	e := &Editorleaf{
		screen:     screen.Get(),
		editBuffer: eb,
		meta:       buffer.NewMinibufferMeta(),
		mode:       ModeEditor,
		locale:     locale.New(),
	}
	e.bsArray = NewBoundariesArray(e)
	e.InitTreesitter()

	return e
}

// releaseMinibuffer frees what newMinibuffer set up for the buffer of a
// minibuffer editor. Every session has a buffer of its own that is never put
// in BufferSets, so BufferSets.RemoveByBufferFile, which releases the buffers
// of files, never sees it: without this, the subscriptions of InitTreesitter
// and the state the packages keep per buffer (the spell check with its
// engine, the diagnostics, the syntax entry) would stay for as long as ge
// runs, one set per session. Calling it again does nothing.
func (e *Editorleaf) releaseMinibuffer() {
	e.WillCloseTreesitter()
	eb := e.editBuffer
	if eb == nil {
		return
	}
	diagnostic.Release(eb)
	spell.Release(eb)
	syntax.Release(eb)
}
