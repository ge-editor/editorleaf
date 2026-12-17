package syntax

import (
	"context"
	"math/rand"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/editorleaf/highlight"
	"github.com/ge-editor/gecore/lang"
)

// testMode is a language mode whose name selects the parser.
type testMode struct{ name string }

func (m testMode) Name() string                      { return m.name }
func (testMode) HasMatchingExtension(string) bool    { return false }
func (testMode) IsFormattingBeforeSave() bool        { return false }
func (testMode) Formatting(b []byte) ([]byte, error) { return b, nil }
func (testMode) GetDefaultTabWidth() int             { return 4 }
func (testMode) GetTabWidth() int                    { return 4 }
func (testMode) SetTabWidth(int)                     {}
func (testMode) GetDefaultSoftTab() bool             { return true }
func (testMode) GetSoftTab() bool                    { return true }
func (testMode) SetSoftTab(bool)                     {}
func (testMode) RecommendedColumnWidth() int         { return 80 }
func (testMode) PageLineCount() int                  { return 0 }
func (testMode) ShowTrailingWhitespace() bool        { return false }

// recordingParser remembers the source it was last given and publishes one
// span covering the first row, so that a published layer can be seen.
type recordingParser struct {
	mu      sync.Mutex
	src     string
	parses  int
	edits   int
	closed  bool
	created time.Time
}

func (p *recordingParser) Parse(ctx context.Context, src []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.src, p.parses = string(src), p.parses+1
}

func (p *recordingParser) Edit(ctx context.Context, e Edit, src []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.src, p.edits = string(src), p.edits+1
}

func (p *recordingParser) Spans() []highlight.Span {
	return []highlight.Span{{End: editbuffer.RowsPos{RowIndex: 0, ColIndex: 1}}}
}

func (p *recordingParser) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
}

func (p *recordingParser) state() (src string, parses, edits int, closed bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.src, p.parses, p.edits, p.closed
}

// workerHarness registers a language whose parsers it records, and runs the
// dispatched closures as the UI goroutine would.
type workerHarness struct {
	t       *testing.T
	eb      *editbuffer.EditBuffer
	layer   *highlight.HighlightsLayer
	mu      sync.Mutex
	queue   []func()
	parsers map[string][]*recordingParser
}

func newWorkerHarness(t *testing.T, text string, langs ...string) *workerHarness {
	t.Helper()
	h := &workerHarness{t: t, parsers: map[string][]*recordingParser{}}
	for _, l := range langs {
		l := l
		Register(l, func() Parser {
			p := &recordingParser{created: time.Now()}
			h.mu.Lock()
			h.parsers[l] = append(h.parsers[l], p)
			h.mu.Unlock()
			return p
		})
	}
	h.eb = editbuffer.NewEditBuffer(nil)
	if err := h.eb.LoadFrom(strings.NewReader(text)); err != nil {
		t.Fatal(err)
	}
	h.layer = highlight.NewHighlightsLayer()
	return h
}

func (h *workerHarness) setLang(name string) {
	var m lang.Mode = testMode{name: name}
	h.eb.SetLangMode(&m)
}

func (h *workerHarness) dispatch(f func()) {
	h.mu.Lock()
	h.queue = append(h.queue, f)
	h.mu.Unlock()
}

func (h *workerHarness) pump() {
	h.mu.Lock()
	q := h.queue
	h.queue = nil
	h.mu.Unlock()
	for _, f := range q {
		f()
	}
}

func (h *workerHarness) parser(lang string, i int) *recordingParser {
	h.mu.Lock()
	defer h.mu.Unlock()
	if i < len(h.parsers[lang]) {
		return h.parsers[lang][i]
	}
	return nil
}

func (h *workerHarness) text() string {
	return h.eb.Rows().JoinString([]byte{'\n'})
}

// waitSource waits until the parser was given the text of the buffer.
func (h *workerHarness) waitSource(p *recordingParser) {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.pump()
		if src, _, _, _ := p.state(); src == h.text() {
			return
		}
		if time.Now().After(deadline) {
			src, _, _, _ := p.state()
			h.t.Fatalf("parser source differs from the buffer:\n got %q\nwant %q", src, h.text())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (h *workerHarness) waitPublished() {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.pump()
		if h.layer.SpanLength(highlight.LayerSyntax) > 0 {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatal("no spans were published")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The parser always ends with the text of the buffer, whatever the edits
// (inserts and deletes, on one row or across rows, in bursts).
func TestWorkerFollowsChanges(t *testing.T) {
	h := newWorkerHarness(t, "alpha\nbeta\ngamma\n", "wtest_follow")
	h.setLang("wtest_follow")
	unsub := Subscribe(h.eb, h.layer, highlight.LayerSyntax, h.dispatch)
	defer Release(h.eb)
	defer unsub()

	p := h.parser("wtest_follow", 0)
	if p == nil {
		t.Fatal("no parser was made")
	}
	h.waitSource(p)
	h.waitPublished()

	r := rand.New(rand.NewSource(1))
	for round := 0; round < 20; round++ {
		for i := 0; i < 1+r.Intn(30); i++ {
			rows := h.eb.Rows()
			row := r.Intn(rows.Length())
			col := 0
			if n := len(rows.Row(row).Bytes()); n > 0 {
				col = r.Intn(n + 1)
			}
			switch r.Intn(3) {
			case 0:
				h.eb.InsertRegion(row, col, editbuffer.Rows_{[]byte("xy")})
			case 1:
				h.eb.InsertRegion(row, col, editbuffer.Rows_{[]byte("a"), []byte("b")})
			default:
				end := editbuffer.RowsPos{RowIndex: row, ColIndex: col}
				if row+1 < rows.Length() && r.Intn(2) == 0 {
					end = editbuffer.RowsPos{RowIndex: row + 1, ColIndex: 0}
				} else if col < len(rows.Row(row).Bytes()) {
					end.ColIndex = col + 1
				}
				h.eb.RemoveRegion(editbuffer.RowsPos{RowIndex: row, ColIndex: col}, end)
			}
		}
		h.waitSource(p)
	}
	if _, _, edits, _ := p.state(); edits == 0 {
		t.Fatal("the changes were not given to the parser as edits")
	}
}

// A new language mode stops the parser of the old one and parses the text
// with the new one.
func TestWorkerFollowsLanguageMode(t *testing.T) {
	h := newWorkerHarness(t, "one\ntwo\n", "wtest_a", "wtest_b")
	h.setLang("wtest_a")
	unsub := Subscribe(h.eb, h.layer, highlight.LayerSyntax, h.dispatch)
	defer Release(h.eb)
	defer unsub()

	a := h.parser("wtest_a", 0)
	h.waitSource(a)

	h.setLang("wtest_b")
	if _, _, _, closed := a.state(); !closed {
		t.Fatal("the parser of the old mode was not closed")
	}
	b := h.parser("wtest_b", 0)
	if b == nil {
		t.Fatal("no parser for the new mode")
	}
	h.eb.InsertRegion(0, 0, editbuffer.Rows_{[]byte("z")})
	h.waitSource(b)
}

// Release stops the worker (its parser is closed when Release returns) and
// a later Subscribe starts a new one.
func TestReleaseStopsWorker(t *testing.T) {
	h := newWorkerHarness(t, "x\n", "wtest_release")
	h.setLang("wtest_release")
	unsub := Subscribe(h.eb, h.layer, highlight.LayerSyntax, h.dispatch)
	p := h.parser("wtest_release", 0)
	h.waitSource(p)

	unsub()
	Release(h.eb)
	if _, _, _, closed := p.state(); !closed {
		t.Fatal("Release did not close the parser")
	}

	unsub = Subscribe(h.eb, h.layer, highlight.LayerSyntax, h.dispatch)
	defer Release(h.eb)
	defer unsub()
	q := h.parser("wtest_release", 1)
	if q == nil {
		t.Fatal("no new parser after Release")
	}
	h.waitSource(q)
}

// The last pane that goes away while there is no parser for the mode leaves
// nothing behind.
func TestSubscribeWithoutParser(t *testing.T) {
	h := newWorkerHarness(t, "x\n")
	h.setLang("wtest_none")
	unsub := Subscribe(h.eb, h.layer, highlight.LayerSyntax, h.dispatch)
	unsub()
	registry.Lock()
	_, ok := registry.entries[h.eb]
	registry.Unlock()
	if ok {
		t.Fatal("an entry without a worker and without panes was kept")
	}
}

// batchParser is a recordingParser that is also a BatchEditor.
type batchParser struct {
	recordingParser
	applied, reparses int
}

func (p *batchParser) ApplyEdit(Edit) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.applied++
}

func (p *batchParser) Reparse(ctx context.Context, src []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.src, p.reparses = string(src), p.reparses+1
}

// A BatchEditor gets every change as an edit and parses once per batch,
// with the source of the whole batch.
func TestWorkerBatchEditor(t *testing.T) {
	var bp *batchParser
	Register("wtest_batch", func() Parser { bp = &batchParser{}; return bp })
	h := newWorkerHarness(t, strings.Repeat("abc def\n", 200))
	h.setLang("wtest_batch")
	unsub := Subscribe(h.eb, h.layer, highlight.LayerSyntax, h.dispatch)
	defer Release(h.eb)
	defer unsub()
	h.waitSource(&bp.recordingParser)
	h.waitPublished()

	const n = 500
	for j := n - 1; j >= 0; j-- { // like Replace All: a delete and an insert each
		h.eb.RemoveRegion(editbuffer.RowsPos{RowIndex: j % 200, ColIndex: 0}, editbuffer.RowsPos{RowIndex: j % 200, ColIndex: 1})
		h.eb.InsertRegion(j%200, 0, editbuffer.Rows_{[]byte("Z")})
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.pump()
		bp.mu.Lock()
		src, applied, reparses, edits := bp.src, bp.applied, bp.reparses, bp.edits
		bp.mu.Unlock()
		if src == h.text() && applied == 2*n {
			if edits != 0 {
				t.Fatalf("Edit was called %d times; a BatchEditor gets ApplyEdit", edits)
			}
			if reparses >= 2*n {
				t.Fatalf("%d reparses for %d changes: not batched", reparses, 2*n)
			}
			t.Logf("%d changes, %d reparses", 2*n, reparses)
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("applied %d of %d edits; source matches: %v", applied, 2*n, src == h.text())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSpliceInPlace(t *testing.T) {
	for _, c := range []struct {
		src        string
		start, end int
		repl, want string
	}{
		{"hello world", 0, 5, "HI", "HI world"},
		{"hello world", 6, 11, "everyone!", "hello everyone!"},
		{"abc", 1, 1, "XYZ", "aXYZbc"},
		{"abc", 0, 3, "", ""},
		{"", 0, 0, "x", "x"},
	} {
		src := []byte(c.src)
		if got := string(spliceInPlace(src, c.start, c.end, []byte(c.repl))); got != c.want {
			t.Errorf("splice(%q, %d, %d, %q) = %q, want %q", c.src, c.start, c.end, c.repl, got, c.want)
		}
	}
}
