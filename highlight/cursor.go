package highlight

import (
	"sort"

	"github.com/ge-editor/editorleaf/editbuffer"
)

// Cursor finds the span that covers a position, for positions given in
// ascending order: the characters of a row, one after another. It works on a
// snapshot of the spans of a Highlights (NewCursor), so it takes the lock of
// the Highlights once, not once for every character.
//
// The spans are sorted by Start, but their ends are not sorted (a long span
// can contain shorter ones). The first position is found with a binary search
// on the running maximum of the ends (Highlights.maxEnd); after that the
// cursor moves on over the spans that ended before the position, so a layer
// whose spans are all before the row costs nothing more than that search.
//
// Find returns the span of the lowest index that contains the position, like
// a linear search from the first span would.
type Cursor struct {
	spans  []*SpanTemplate
	maxEnd []editbuffer.RowsPos // maxEnd[i]: the latest End of spans[0..i]

	next    int                // the spans before it end at or before last
	last    editbuffer.RowsPos // the position of the previous Find
	started bool
}

// NewCursor returns a Cursor over the spans the Highlights has now.
func (h *Highlights) NewCursor() Cursor {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return Cursor{spans: h.Spans, maxEnd: h.maxEnd}
}

// Find returns the span that contains pos, or nil. A position before the one
// of the previous call starts the search again (from the binary search).
func (c *Cursor) Find(pos editbuffer.RowsPos) *Span {
	n := len(c.spans)
	if n == 0 || len(c.maxEnd) != n {
		return nil
	}

	if !c.started || posBefore(pos, c.last) {
		c.next = sort.Search(n, func(i int) bool { return posBefore(pos, c.maxEnd[i]) })
		c.started = true
	}
	c.last = pos

	// The spans that ended at or before pos cannot contain pos nor any later
	// position: leave them behind for good.
	for c.next < n {
		s := spanOf(c.spans[c.next])
		if s != nil && posBefore(pos, s.End) {
			break
		}
		c.next++
	}

	for i := c.next; i < n; i++ {
		s := spanOf(c.spans[i])
		if s == nil {
			continue // placeholder from SetSpan
		}
		// spans are sorted by Start: once a span starts after pos,
		// no later span can contain it.
		if posBefore(pos, s.Start) {
			return nil
		}
		if posBefore(pos, s.End) {
			return s
		}
	}
	return nil
}

// spanOf returns the span of a template, or nil for a placeholder.
func spanOf(t *SpanTemplate) *Span {
	if t == nil || *t == nil {
		return nil
	}
	return (*t).GetSpan()
}

// runningMaxEnd returns maxEnd for spans: maxEnd[i] is the latest End of
// spans[0..i] (placeholders count as ending at the very start).
func runningMaxEnd(spans []*SpanTemplate) []editbuffer.RowsPos {
	if len(spans) == 0 {
		return nil
	}
	out := make([]editbuffer.RowsPos, len(spans))
	var m editbuffer.RowsPos
	for i, t := range spans {
		if s := spanOf(t); s != nil && posBefore(m, s.End) {
			m = s.End
		}
		out[i] = m
	}
	return out
}

// SpansStartingOnRow returns the spans that start on the row, in their order.
// The spans have to be sorted by Start (as for Cursor). It takes the lock
// once, where looking them up one by one (SpansLength, GetSpan) took it for
// every span of the layer. A placeholder from SetSpan is left out.
func (h *Highlights) SpansStartingOnRow(row int) []*Span {
	h.mu.RLock()
	spans := h.Spans
	h.mu.RUnlock()

	startRow := func(i int) int {
		if s := spanOf(spans[i]); s != nil {
			return s.Start.RowIndex
		}
		return 0 // a placeholder (as GetSpan gives it: an empty span)
	}
	i := sort.Search(len(spans), func(i int) bool { return startRow(i) >= row })
	var out []*Span
	for ; i < len(spans); i++ {
		s := spanOf(spans[i])
		if s == nil {
			continue
		}
		if s.Start.RowIndex != row {
			break
		}
		out = append(out, s)
	}
	return out
}
