package editorleaf

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/gdamore/tcell/v3/tty"

	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/editorleaf/embed"
	"github.com/ge-editor/editorleaf/highlight"
	"github.com/ge-editor/editorleaf/search"
	"github.com/ge-editor/gecore/graphics"
	"github.com/ge-editor/gecore/lang"
	"github.com/ge-editor/gecore/screen"
	"github.com/ge-editor/locale"
)

// A terminal of 80 x 24 cells of 10 x 20 pixels, for the tests of the
// embedded contents.
const (
	testCols, testRows   = 80, 24
	testCellW, testCellH = 10, 20
)

type fakeTty struct {
	mu   sync.Mutex
	out  bytes.Buffer
	stop chan struct{}
}

func (f *fakeTty) Start() error             { return nil }
func (f *fakeTty) Stop() error              { return nil }
func (f *fakeTty) Drain() error             { return nil }
func (f *fakeTty) NotifyResize(chan<- bool) {}
func (f *fakeTty) WindowSize() (tty.WindowSize, error) {
	return tty.WindowSize{Width: testCols, Height: testRows, PixelWidth: testCols * testCellW, PixelHeight: testRows * testCellH}, nil
}
func (f *fakeTty) Read(b []byte) (int, error) { <-f.stop; return 0, nil }
func (f *fakeTty) Write(b []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.out.Write(b)
}
func (f *fakeTty) Close() error { return nil }

var (
	testScreenOnce sync.Once
	testScreen     *screen.Screen
)

// testScr returns a screen of tcell on a fake terminal (made once: tcell
// waits for the answers of the terminal for a second).
func testScr(t *testing.T) *screen.Screen {
	t.Helper()
	testScreenOnce.Do(func() {
		os.Setenv("TERM", "xterm-256color")
		os.Setenv("COLORTERM", "truecolor")
		ft := &fakeTty{stop: make(chan struct{})}
		s, err := tcell.NewTerminfoScreenFromTty(ft)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Init(); err != nil {
			t.Fatal(err)
		}
		w, h := s.Size()
		testScreen = &screen.Screen{Screen: s, Rect: screen.Rect{Width: w, Height: h}}
	})
	return testScreen
}

// testMode is the language mode of the tests: the files ".tmd" have the
// images of Markdown.
type testMode struct{}

func (testMode) Name() string                        { return "testmd" }
func (testMode) HasMatchingExtension(p string) bool  { return strings.HasSuffix(p, ".tmd") }
func (testMode) IsFormattingBeforeSave() bool        { return false }
func (testMode) Formatting(b []byte) ([]byte, error) { return b, nil }
func (testMode) GetDefaultTabWidth() int             { return 4 }
func (testMode) GetTabWidth() int                    { return 4 }
func (testMode) SetTabWidth(int)                     {}
func (testMode) GetDefaultSoftTab() bool             { return true }
func (testMode) GetSoftTab() bool                    { return true }
func (testMode) SetSoftTab(bool)                     {}
func (testMode) RecommendedColumnWidth() int         { return 1000 }
func (testMode) PageLineCount() int                  { return 0 }
func (testMode) ShowTrailingWhitespace() bool        { return false }

// testOrgMode is the mode of the files ".torg": the images of Org.
type testOrgMode struct{ testMode }

func (testOrgMode) Name() string                       { return "testorg" }
func (testOrgMode) HasMatchingExtension(p string) bool { return strings.HasSuffix(p, ".torg") }

var testModeOnce sync.Once

func registerTestMode() {
	testModeOnce.Do(func() {
		if len(lang.Modes.GetModes()) == 0 {
			lang.Modes.Register(testMode{}) // the default (fundamental) mode
		}
		lang.Modes.Register(testMode{})
		embed.RegisterDetector("testmd", embed.MarkdownImage)
		lang.Modes.Register(testOrgMode{})
		embed.RegisterDetector("testorg", embed.OrgImage)
		embed.RegisterAttributes("testorg", embed.OrgAttributes)
	})
}

// writePNG writes an image of w x h pixels.
func writePNG(t *testing.T, path string, w, h int) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
}

// testGraphics sets the Kitty backend writing to out, for the test.
func testGraphics(t *testing.T) (*graphics.Kitty, *bytes.Buffer) {
	t.Helper()
	k := graphics.NewKitty()
	var out bytes.Buffer
	graphics.SetBackend(k, &out)
	t.Cleanup(func() { graphics.SetBackend(nil, nil) })
	return k, &out
}

// newTestEditor returns an editor of the text of the file dir/doc.tmd in a
// pane of width x height (with its mode line).
func newTestEditor(t *testing.T, dir, text string, width, height int) *Editorleaf {
	t.Helper()
	return newTestEditorNamed(t, dir, "doc.tmd", text, width, height)
}

// newTestEditorNamed is newTestEditor of the file dir/name (its extension
// chooses the mode: ".tmd" Markdown, ".torg" Org).
func newTestEditorNamed(t *testing.T, dir, name, text string, width, height int) *Editorleaf {
	t.Helper()
	registerTestMode()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	eb := editbuffer.NewFile(path)
	if err := eb.Load(); err != nil {
		t.Fatal(err)
	}
	return newTestEditorOf(t, eb, width, height)
}

// newTestEditorOf returns another editor of eb (a second view).
func newTestEditorOf(t *testing.T, eb *editbuffer.EditBuffer, width, height int) *Editorleaf {
	e := &Editorleaf{
		screen:     testScr(t),
		editBuffer: eb,
		meta:       &buffer.Meta{Search: &search.SearchResults{}, HighlightLayer: highlight.NewHighlightsLayer()},
		mode:       ModeEditor,
		locale:     locale.New(),
		active:     true,
	}
	e.bsArray = NewBoundariesArray(e)
	// The layout follows the edits (InitTreesitter subscribes it).
	e.layoutUnsubscribe = eb.AddChangeListener(e.onBufferChangeForLayout)
	t.Cleanup(func() { e.layoutUnsubscribe() })
	if BufferSets == nil {
		BufferSets = &buffer.BufferSets{} // the edits look at the views of all buffers
	}
	e.Resize(screen.Rect{X: 0, Y: 0, Width: width, Height: height})
	return e
}

// draw draws e completely.
func draw(t *testing.T, e *Editorleaf) {
	t.Helper()
	screen.ForceRedraw()
	screen.BeginFrame()
	if e.Draw(context.Background()) {
		t.Fatal("draw canceled")
	}
}

// textAt returns the text of the screen row y from x, n cells (a cell with
// nothing: " ").
func textAt(s *screen.Screen, x, y, n int) string {
	var b strings.Builder
	for i := range n {
		str, _, _ := s.Get(x+i, y)
		if str == "" {
			str = " "
		}
		b.WriteString(str)
	}
	return b.String()
}

// placeholderAt returns the row and the column of the image cell at (x, y),
// and the image's ID (its color); ok is false when the cell is not one.
func placeholderAt(s *screen.Screen, x, y int) (row, col int, id graphics.ID, ok bool) {
	str, st, _ := s.Get(x, y)
	rs := []rune(str)
	if len(rs) != 3 || rs[0] != graphics.Placeholder {
		return 0, 0, 0, false
	}
	idx := func(r rune) int {
		for i := range graphics.MaxCells {
			if d, _ := graphics.Diacritic(i); d == r {
				return i
			}
		}
		return -1
	}
	r, g, b := st.GetForeground().RGB()
	return idx(rs[1]), idx(rs[2]), graphics.ID(r<<16 | g<<8 | b), true
}
