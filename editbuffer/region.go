package editbuffer

func (rs *Rows_) insertRegion(rowIndex, colIndex int, rows Rows_) {
	if len(rows) == 0 {
		return
	}
	if rowIndex < 0 || rowIndex > len(*rs) || colIndex < 0 {
		return
	}

	// Undo can restore a region whose saved row position is one past EOF after
	// another action in the group removed that row. Treat that position as the
	// end of the last surviving row so the first restored fragment joins it.
	if rowIndex == len(*rs) {
		if len(*rs) == 0 {
			return
		}
		rowIndex--
		colIndex = len((*rs)[rowIndex])
	}

	// Insert position
	row := (*rs)[rowIndex]
	if colIndex > len(row) {
		return
	}

	// Keep the left side of the current row.
	left := row[:colIndex]

	// Keep the right side of the current row.
	right := row[colIndex:]

	// Single row insertion: simply insert the bytes.
	if len(rows) == 1 {
		(*rs)[rowIndex] = append(
			append(make(Row_, 0, len(left)+len(rows[0])+len(right)),
				left...,
			),
			rows[0]...,
		)
		(*rs)[rowIndex] = append((*rs)[rowIndex], right...)
		return
	}

	// First row: left + inserted first row.
	first := make(Row_, 0, len(left)+len(rows[0]))
	first = append(first, left...)
	first = append(first, rows[0]...)

	// Last row: inserted last row + right.
	last := make(Row_, 0, len(rows[len(rows)-1])+len(right))
	last = append(last, rows[len(rows)-1]...)
	last = append(last, right...)

	// Replace the current row with the first inserted row.
	(*rs)[rowIndex] = first

	// Insert the remaining rows.
	insertIndex := rowIndex + 1

	// The middle rows are cloned: the caller (Yank, Undo, Redo) keeps rows
	// in the kill buffer or the undo stack. If the buffer shared their
	// backing arrays, an in-place edit of the buffer row (Row_.Delete uses
	// slices.Delete, which zeroes the bytes it frees since Go 1.22) would
	// write NUL bytes into the kill buffer / undo data.
	for i := 1; i < len(rows)-1; i++ {
		(*rs).InsertRow(insertIndex, rows[i].Clone())
		insertIndex++
	}

	// Insert the last row.
	(*rs).InsertRow(insertIndex, last)
}

// removeRegion removes the specified region and returns the removed bytes.
// The region is half-open: [start, end).
// No undo/redo functionality is provided by this package.
func (rs *Rows_) removeRegion(start, end RowsPos) Rows_ {
	return rs.region(start, end, true)
}

// GetRegion returns a copy of the specified region without modifying the rows.
// The region is half-open: [start, end).
// No undo/redo functionality is provided by this package.
func (rs *Rows_) GetRegion(start, end RowsPos) Rows_ {
	return rs.region(start, end, false)
}

// region returns the rows in the specified region.
// When doRemove is true, the region is also removed from rs.
//
// colIndex is a byte offset within a row.
// len(row) is a valid row-end position.
func (rs *Rows_) region(start, end RowsPos, doRemove bool) Rows_ {
	// Validate row indices.
	if start.RowIndex < 0 ||
		end.RowIndex < 0 ||
		start.RowIndex > end.RowIndex ||
		end.RowIndex >= rs.Length() {
		return nil
	}

	// A region must contain at least one byte.
	if start.RowIndex == end.RowIndex && start.ColIndex >= end.ColIndex {
		return nil
	}

	topRow := rs.Row(start.RowIndex)
	bottomRow := rs.Row(end.RowIndex)

	if topRow == nil || bottomRow == nil {
		return nil
	}

	// colIndex is a byte offset.
	// len(row) is a valid position at the end of the row.
	if start.ColIndex < 0 || start.ColIndex > topRow.Length() {
		return nil
	}

	if end.ColIndex < 0 || end.ColIndex > bottomRow.Length() {
		return nil
	}

	// Same row.
	if start.RowIndex == end.RowIndex {
		removed := Rows_{
			topRow.Copy(start.ColIndex, end.ColIndex),
		}

		if doRemove {
			topRow.Delete(start.ColIndex, end.ColIndex)
		}

		return removed
	}

	removed := make(Rows_, 0, end.RowIndex-start.RowIndex+1)

	// Top row: remove everything from start.ColIndex to the end.
	removed = append(removed,
		Row_(topRow.Bytes()[start.ColIndex:]).Clone(),
	)

	if doRemove {
		*topRow = topRow.Bytes()[:start.ColIndex]
	}

	// Middle rows.
	for i := start.RowIndex + 1; i < end.RowIndex; i++ {
		removed = append(removed, rs.Row(i).Clone())
	}

	// Bottom row: remove everything from the beginning to end.ColIndex.
	removed = append(removed,
		Row_(bottomRow.Bytes()[:end.ColIndex]).Clone(),
	)

	if doRemove {
		// Join the remaining part of the bottom row to the top row.
		*topRow = append(*topRow, bottomRow.Bytes()[end.ColIndex:]...)

		// Remove the middle rows and the bottom row.
		rs.Delete(start.RowIndex+1, end.RowIndex+1)
	}

	return removed
}
