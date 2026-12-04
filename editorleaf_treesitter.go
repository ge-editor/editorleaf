package editorleaf

import (
	"sync"
	"sync/atomic"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/editorleaf/diagnostic"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/editorleaf/highlight"
	"github.com/ge-editor/editorleaf/spell"
	"github.com/ge-editor/editorleaf/syntax"
	"github.com/ge-editor/gecore/screen"
)

func (e *Editorleaf) InitTreesitter() {
	// Idempotent: e.editBuffer can be reassigned after this Editorleaf
	// was created (open-file into an existing pane, buffer switch, or a
	// new sibling pane cloning its neighbor's buffer -- see
	// editorleaf/vcommand2.go, editorleaf.go's buffer-set replace path,
	// and leaftype.go's NewSiblingLeaf). Unsubscribe from any previous
	// buffer first so re-calling Init for the same pane never subscribes
	// twice. Only this pane's HighlightLayer is (un)registered; the
	// syntax.Worker (parser + tree) belongs to the EditBuffer and is
	// reused, so none of this reparses anything.
	e.WillCloseTreesitter()

	// The layout cache follows every edit of the buffer (layout_change.go).
	e.layoutUnsubscribe = e.editBuffer.AddChangeListener(e.onBufferChangeForLayout)

	e.syntaxUnsubscribe = syntax.Subscribe(
		e.editBuffer,
		e.meta.HighlightLayer,
		highlight.LayerSyntax,
		dispatchUI,
	)

	// The diagnostics of the buffer (from a language server, if any) live
	// in their own layer; subscribing replays what is already known.
	e.diagnosticUnsubscribe = diagnostic.Subscribe(
		e.editBuffer,
		e.meta.HighlightLayer,
		highlight.LayerDiagnostic,
	)

	// The misspelled words of the buffer, if the spell check is on for it.
	e.spellUnsubscribe = spell.Subscribe(
		e.editBuffer,
		e.meta.HighlightLayer,
		highlight.LayerSpell,
	)

	// A buffer starts with the spell check on if OnByDefault says so (the
	// first time only; see spell.TakeStart).
	e.autoSpell()

	// The search results follow the edits of the buffer.
	e.searchUnsubscribe = e.editBuffer.AddChangeListener(e.onBufferChangeForSearch)
}

// setBuffer is the only place that may replace e.editBuffer / e.meta.
//
// Everything derived from the pair must change together:
//  1. the subscription of e.meta.HighlightLayer to the old buffer's syntax
//     Worker is dropped BEFORE the swap (the Worker keeps running);
//  2. the boundary cache (bsArray) belongs to the old rows;
//  3. e.meta.HighlightLayer is subscribed to the new buffer's Worker AFTER
//     the swap (created on first use, otherwise its current spans are
//     installed immediately).
//
// Callers that need to save the old meta (PushMeta) must do so before
// calling setBuffer. m must not be nil.
//
// The buffer that is shown becomes the most recently used one
// (BufferSets.Touch), so that closing a buffer returns to the one used before.
func (e *Editorleaf) setBuffer(eb *editbuffer.EditBuffer, m *buffer.Meta) {
	e.WillCloseTreesitter()
	e.editBuffer, e.meta = eb, m
	e.checkFoldsVersion()
	e.startupFolds()
	BufferSets.Touch(eb)
	e.noteBufferShown()
	e.bsArray.ClearAll()
	e.InitTreesitter()
}

// WillCloseTreesitter drops this pane's subscription. It does not stop the
// buffer's Worker: that is done by syntax.Release when the buffer is killed.
func (e *Editorleaf) WillCloseTreesitter() {
	if e.syntaxUnsubscribe != nil {
		e.syntaxUnsubscribe()
		e.syntaxUnsubscribe = nil
	}
	if e.diagnosticUnsubscribe != nil {
		e.diagnosticUnsubscribe()
		e.diagnosticUnsubscribe = nil
	}
	if e.spellUnsubscribe != nil {
		e.spellUnsubscribe()
		e.spellUnsubscribe = nil
	}
	if e.searchUnsubscribe != nil {
		e.searchUnsubscribe()
		e.searchUnsubscribe = nil
	}
	if e.layoutUnsubscribe != nil {
		e.layoutUnsubscribe()
		e.layoutUnsubscribe = nil
	}
}

// syntaxUIUpdates is the queue of worker-owned highlight updates that
// dispatchUI adds to. The UI event loop applies the closures before starting
// its normal redraw.
var syntaxUIUpdates struct {
	sync.Mutex
	queue []func()
}

// DispatchUI runs fn on the UI goroutine, before the next event is handled.
// It may be called from any goroutine (a background search of the explorer).
func DispatchUI(fn func()) { dispatchUI(fn) }

// dispatchUI queues fn on syntaxUIUpdates and wakes the UI event loop.
func dispatchUI(fn func()) {
	syntaxUIUpdates.Lock()
	syntaxUIUpdates.queue = append(syntaxUIUpdates.queue, fn)
	syntaxUIUpdates.Unlock()

	// tcell/v3 injects events by sending to EventQ. Keep this non-blocking:
	// if the channel is full, the queued update will be drained on the next
	// event already waiting in the queue.
	postSyntaxUpdateWake()
}

/* func postSyntaxUpdateWake() {
	// EventQ is closed by Fini. A worker finishing as the app shuts down
	// must not panic while trying to schedule its final UI update.
	defer func() { _ = recover() }()
	select {
	// case screen.Get().EventQ() <- tcell.NewEventInterrupt("ge-syntax-update"):
	// Redraw on resize event
	case screen.Get().EventQ() <- tcell.NewEventResize(screen.Get().Size()):
	default:
	}
} */

// syntaxWakePending is set while a wake-up of the event loop for the queued
// updates is in the queue: one is enough, however many updates come
// (a language server sends many notifications at once). The loop clears it
// when it takes the updates (ApplyPendingSyntaxUpdates).
var syntaxWakePending atomic.Bool

func postSyntaxUpdateWake() {
	if !syntaxWakePending.CompareAndSwap(false, true) {
		return // the one in the queue takes these updates too
	}
	// A resize of the same size: the loop draws after it. Dropped (queue
	// full, terminal given away, screen closed): the updates are taken
	// with the next event.
	s := screen.Get()
	if s == nil || !s.Post(tcell.NewEventResize(s.Size())) {
		syntaxWakePending.Store(false)
	}
}

// ApplyPendingSyntaxUpdates runs queued highlight-layer changes on the UI
// event loop. Call before handling an event so the following draw sees them.
func ApplyPendingSyntaxUpdates() {
	syntaxWakePending.Store(false) // an update queued from now on wakes the loop again
	syntaxUIUpdates.Lock()
	updates := syntaxUIUpdates.queue
	syntaxUIUpdates.queue = nil
	syntaxUIUpdates.Unlock()

	for _, update := range updates {
		update()
	}
}
