package editorleaf

import (
	"testing"
	"unicode/utf8"

	"github.com/ge-editor/locale"
	"github.com/ge-editor/theme"
)

// cacheOf lays text (a row, without its LF) out like drawLineWithCompute
// does, as far as trailingWhitespaceStart looks: one cell per character at
// the byte position of its first byte, none at the continuation bytes, TAB
// with its class, and the LF at the end.
func cacheOf(text string) ([]layoutCell, []byte) {
	cache := make([]layoutCell, len(text)+1)
	for p := 0; p < len(text); {
		r, size := utf8.DecodeRuneInString(text[p:])
		var class locale.CharClass
		if r == '\t' {
			class = locale.TAB
		}
		cacheCellInfo(&cache, p, spanRef{}, size, 1, class, 0, 0, 0)
		p += size
	}
	cacheCellInfo(&cache, len(text), spanRef{}, 1, 1, locale.NEWLINE, 0, 0, 0)
	return cache, []byte(text)
}

func TestTrailingWhitespaceStart(t *testing.T) {
	tests := []struct {
		name string
		text string
		want int
	}{
		{"empty row", "", -1},
		{"no trailing", "ab", -1},
		{"spaces", "a  ", 1},
		{"space and tab", "ab \t", 2},
		{"space inside only", "a b", -1},
		{"only whitespace", "\t ", 0},
		{"after a multi-byte character", "あ ", 3},
		{"multi-byte after a space", " あ", -1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := trailingWhitespaceStart(cacheOf(tt.text)); got != tt.want {
				t.Errorf("trailingWhitespaceStart = %d, want %d", got, tt.want)
			}
		})
	}
}

// The character of a cell is read from the text of the row; TAB, LF and EOF
// are drawn as their marks.
func TestLayoutCellGlyph(t *testing.T) {
	cache, text := cacheOf("aあ\t")
	for _, tc := range []struct {
		p    int
		want rune
	}{
		{0, 'a'},
		{1, 'あ'},
		{4, theme.MarkTab},
		{5, theme.MarkNewline},
	} {
		if got := cache[tc.p].cell(text, tc.p).Ch; got != tc.want {
			t.Errorf("cell(%d).Ch = %q, want %q", tc.p, got, tc.want)
		}
	}
	eof := layoutCell{size: 1, class: uint32(locale.EOF)}
	if got := eof.glyph(text, len(text)); got != theme.MarkEOF {
		t.Errorf("EOF glyph = %q, want %q", got, theme.MarkEOF)
	}
}

// A mark on a tab colors the first column of it, not the width of the tab.
func TestMarkCellWidth(t *testing.T) {
	for _, tc := range []struct {
		name string
		cell locale.Cell
		want int
	}{
		{"tab of 4", locale.Cell{Ch: '»', Size: 1, Width: 4, Class: locale.TAB}, 1},
		{"tab of 8", locale.Cell{Ch: '»', Size: 1, Width: 8, Class: locale.TAB}, 1},
		{"tab of 1 (at the last column of a tab stop)", locale.Cell{Ch: '»', Size: 1, Width: 1, Class: locale.TAB}, 1},
		{"letter", locale.Cell{Ch: 'a', Size: 1, Width: 1}, 1},
		{"wide character", locale.Cell{Ch: 'あ', Size: 3, Width: 2}, 2}, // all of it
		{"control code ^X", locale.Cell{Ch: 1, Size: 1, Width: 2, Class: locale.CONTROLCODE}, 2},
	} {
		if got := markCellWidth(tc.cell); got != tc.want {
			t.Errorf("%s: markCellWidth = %d, want %d", tc.name, got, tc.want)
		}
	}
}
