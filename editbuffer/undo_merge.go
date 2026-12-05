package editbuffer

// Support for edits that are made as one operation from the user's point of
// view but are carried out as many small ones, such as a rename that touches
// many places in a file.

// Index returns the position in the undo history: the number of groups that
// Undo can step back over. Remember it before an operation and hand it to
// MergeSince afterwards.
func (u *UndoStack) Index() int {
	return u.index
}

// Seal makes the most recent action unjoinable, so that the actions pushed
// next cannot be merged into it. Without it, an insertion that starts exactly
// where the user's last typed text ended would become part of that text's
// undo step.
func (u *UndoStack) Seal() {
	if u.index == 0 {
		return
	}
	g := u.stack[u.index-1]
	if n := len(g.actions); n > 0 && g.actions[n-1] != nil {
		g.actions[n-1].NoJoin = true
	}
}

// MergeSince merges every group pushed since Index() returned index into one,
// so that a single Undo (and a single Redo) covers them all. Undo applies the
// actions of a group in reverse order, so the merged group undoes exactly what
// the separate groups would have, in the same order.
//
// It must be called while the history is at its end (nothing to redo), which
// is the case right after pushing, and does nothing if fewer than two groups
// were pushed. If the saved state lay inside the merged range it can no longer
// be reached by undo, and the history is marked as modified for good.
func (u *UndoStack) MergeSince(index int) {
	if index < 0 || index >= u.index-1 || u.index != len(u.stack) {
		return
	}

	merged := &actionGroup{}
	for _, g := range u.stack[index:u.index] {
		merged.actions = append(merged.actions, g.actions...)
	}

	u.stack = append(u.stack[:index], merged)
	u.index = index + 1
	u.gen++

	if u.saveMark > index {
		u.saveMark = -1
	}
}

// Gen is a number that changes whenever the history changes: an edit is
// recorded (also one that is joined to the last step, which Index does not
// show), undone, redone or merged. Compare it to tell whether the buffer was
// edited since.
func (u *UndoStack) Gen() uint64 {
	return u.gen
}

// BeginGroup starts an edit group: everything recorded until the matching
// EndGroup is one undo step, and it is not joined with what was edited
// before. Groups may be nested; only the outermost one makes the step.
//
//	undo.BeginGroup()
//	defer undo.EndGroup()
func (u *UndoStack) BeginGroup() {
	if u.groupDepth == 0 {
		u.groupStart = u.index
		u.Seal() // do not merge into what the user typed before
	}
	u.groupDepth++
}

// EndGroup ends the group BeginGroup started. The outermost one merges the
// group into one undo step and seals it, so that what is typed next is a
// step of its own.
func (u *UndoStack) EndGroup() {
	if u.groupDepth == 0 {
		return
	}
	u.groupDepth--
	if u.groupDepth > 0 {
		return
	}
	u.MergeSince(u.groupStart)
	u.Seal()
}

// LastStepKind is the kind of the edits of the last undo step (the one Undo
// would take back): the kind they all have, or KindCommand when they are of
// different kinds or there is no step.
func (u *UndoStack) LastStepKind() EditKind {
	if u.index == 0 {
		return KindCommand
	}
	g := u.stack[u.index-1]
	if len(g.actions) == 0 || g.actions[0] == nil {
		return KindCommand
	}
	kind := g.actions[0].Kind
	for _, a := range g.actions[1:] {
		if a == nil || a.Kind != kind {
			return KindCommand
		}
	}
	return kind
}

// AtSavePoint reports whether the history is at the saved state: an undo
// step is not continued across it (the first edit after saving is a step of
// its own).
func (u *UndoStack) AtSavePoint() bool {
	return u.index == u.saveMark
}
