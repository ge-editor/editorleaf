package editorleaf

import (
	"bytes"
	"sort"
)

// Partial layout of an edited row.
//
// Laying a row out is linear in its length (drawLineWithCompute decodes
// every character, measures it and finds the wraps), and an edit used to
// throw the layout of its row away. For a very long row (a minified file, a
// log line) that made every key cost the whole row: 4 MB took ~370 ms and
// ~100 MB of allocation per key.
//
// An edit inside one row now keeps the old layout (layoutReuse). The next
// layout of the row starts again a little before the edit and stops as soon
// as it wraps where the old layout wrapped (moved by the size of the edit);
// the rest of the row is taken from the old layout. Both ends are wraps made
// at a breakpoint (Boundary.Reset): after such a wrap the next logical row
// is laid out from a clean state, so from there on the layout depends only
// on the bytes, which are the same, and on where the tab stops are counted
// from (Boundary.ResumeTotal).
//
// Where it starts: two logical rows before the one that holds the edit (and
// further back, to the first Reset boundary). The end of a logical row is
// decided by looking at the characters up to a few cells into the next one
// (the breakpoints near the right edge, the prohibited characters), so the
// logical row just before the edit may change; the one before that cannot,
// as long as a logical row is wider than what is looked at
// (minPartialLayoutWidth).
//
// A row whose layout depends on more than its bytes is laid out whole: a
// concealed row, an embedded block, a change of its hanging indent.

// layoutReuse is the layout of a row before the edits made to it since, and
// where those edits are:
//
//	new[:start] == old[:start] and new[newEnd:] == old[oldEnd:]
type layoutReuse struct {
	row    int
	old    RowLayout
	start  int
	oldEnd int
	newEnd int
}

// minPartialLayoutWidth is the narrowest edit area that a row is laid out
// partially in (see the comment above).
const minPartialLayoutWidth = 20

// noteRowEdit records an edit of row that replaced the bytes [s:oldE) of
// the row with the bytes [s:newE) of the new row, keeping the layout of the
// row before it (when there is none yet), and clears the layout of the row.
func (b *BoundariesArray) noteRowEdit(row, s, oldE, newE int) {
	if r := b.reuse; r != nil && r.row == row {
		// Another edit before the row was laid out again: merge.
		r.start = min(r.start, s)
		if oldE > r.newEnd {
			r.oldEnd += oldE - r.newEnd
			r.newEnd = oldE
		}
		r.newEnd += newE - oldE
		b.clearRowLayout(row)
		return
	}
	b.reuse = nil
	if row < len(b.rows) {
		old := b.rows[row]
		if old.Boundaries != nil && old.Embed == nil && !old.Concealed && len(old.RuneWidthCache) > 0 {
			b.reuse = &layoutReuse{row: row, old: old, start: s, oldEnd: oldE, newEnd: newE}
		}
	}
	b.clearRowLayout(row)
}

// hasReuse reports whether the row rowIndex has a kept layout.
func (b *BoundariesArray) hasReuse(rowIndex int) bool {
	return b.reuse != nil && b.reuse.row == rowIndex
}

// layoutResume is where a partial layout of a row starts, and what it ends
// with (see layoutReuse).
type layoutResume struct {
	r *layoutReuse

	cells     []layoutCell // the new RuneWidthCache: valid before startByte
	tail      []layoutCell // the cells of the old row from oldEnd
	prefix    []Boundary   // the logical rows before startByte
	startByte int
	total     int // ResumeTotal at startByte
	delta     int // newEnd - oldEnd
}

// takeResume returns how the row rowIndex, now rowBytes long (with its LF or
// EOF), can be laid out partially, or nil: it must be laid out whole. Either
// way the kept layout is used up.
func (b *BoundariesArray) takeResume(rowIndex, rowBytes, contentWidth, hangingIndentWidth int, concealed bool) *layoutResume {
	r := b.reuse
	if r == nil || r.row != rowIndex {
		return nil
	}
	b.reuse = nil
	old := r.old
	oldLen := len(old.RuneWidthCache)
	delta := r.newEnd - r.oldEnd
	if concealed || contentWidth < minPartialLayoutWidth ||
		old.HangingIndentWidth != hangingIndentWidth ||
		oldLen+delta != rowBytes ||
		r.start < 0 || r.start > r.oldEnd || r.oldEnd > oldLen || r.newEnd > rowBytes {
		return nil
	}

	// The logical row that holds the edit, and the start: two logical rows
	// before it, back to a Reset boundary (or the start of the row).
	ob := old.Boundaries
	lc := sort.Search(len(ob), func(i int) bool { return ob[i].StopLogicalRowByteIndex > r.start })
	k := lc - 2
	for k >= 0 && !ob[k].Reset {
		k--
	}
	k = max(k, -1) // -1: from the start of the row
	rs := &layoutResume{r: r, delta: delta}
	if k >= 0 {
		rs.startByte, rs.total = ob[k].StopLogicalRowByteIndex, ob[k].ResumeTotal
	}
	rs.prefix = make([]Boundary, k+1, len(ob)+8)
	copy(rs.prefix, ob[:k+1])

	// The old cells from oldEnd move to newEnd. They are kept aside: the
	// new cells are written into the same array.
	rs.tail = append(b.scratch[:0], old.RuneWidthCache[r.oldEnd:]...)
	b.scratch = nil // in use; given back by finish
	cells := old.RuneWidthCache
	if cap(cells) < rowBytes {
		grown := make([]layoutCell, rowBytes, rowBytes+rowBytes/4)
		copy(grown, cells[:rs.startByte])
		cells = grown
	}
	rs.cells = cells[:rowBytes]
	return rs
}

// splice ends the partial layout at p, where the new layout made a Reset
// boundary (the last one of bo) with total as ResumeTotal, if the old layout
// wrapped there too. It then appends the logical rows of the old layout
// after it and puts the old cells from p in place, and reports true.
func (rs *layoutResume) splice(bo *[]Boundary, p, total, tabWidth int, row []byte) bool {
	r := rs.r
	if p < r.newEnd {
		return false
	}
	oldStop := p - rs.delta
	ob := r.old.Boundaries
	j := sort.Search(len(ob), func(i int) bool { return ob[i].StopLogicalRowByteIndex >= oldStop })
	if j >= len(ob) || ob[j].StopLogicalRowByteIndex != oldStop || !ob[j].Reset {
		return false
	}
	// The tab stops are counted from total: the rest of the row is laid
	// out the same only if they fall on the same columns, or if there is
	// no tab after p.
	dT := total - ob[j].ResumeTotal
	if dT != 0 && (tabWidth <= 0 || dT%tabWidth != 0) && p < len(row) && bytes.IndexByte(row[p:], '\t') >= 0 {
		return false
	}

	dL := int32(len(*bo) - (j + 1)) // logical rows added (or removed) before p
	for _, b := range ob[j+1:] {
		b.StartLogicalRowByteIndex += rs.delta
		b.StopLogicalRowByteIndex += rs.delta
		b.TotalCellWidth += dT
		if b.Reset {
			b.ResumeTotal += dT
		}
		*bo = append(*bo, b)
	}
	src := rs.tail[p-r.newEnd:]
	dst := rs.cells[p:]
	copy(dst, src)
	if dL != 0 {
		for i := range dst {
			if dst[i].size != 0 { // a continuation byte has no cell
				dst[i].lri += dL
			}
		}
	}
	return true
}

// finish gives the array kept aside back for the next partial layout.
func (b *BoundariesArray) finish(rs *layoutResume) {
	if rs != nil {
		b.scratch = rs.tail[:0]
	}
}
