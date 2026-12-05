package editbuffer

import "testing"

func pos(row, col int) RowsPos { return RowsPos{RowIndex: row, ColIndex: col} }

func typed(u *UndoStack, col int, s string) {
	u.PushAction(&EditAction{Class: INSERT, Kind: KindTypeChar,
		Before: pos(0, col), After: pos(0, col+len(s)), Data: Rows_{Row_(s)}}, true)
}

func backspace(u *UndoStack, col int, s string) {
	// As DeleteRuneBackward: Before is where the cursor was, After where it went.
	u.PushAction(&EditAction{Class: DELETE_BACKWARD, Kind: KindBackspace,
		Before: pos(0, col), After: pos(0, col-len(s)), Data: Rows_{Row_(s)}}, true)
}

func steps(u *UndoStack) int {
	n := 0
	for u.Undo() != nil {
		n++
	}
	return n
}

func TestTypingIsOneStep(t *testing.T) {
	u := NewUndoStack()
	typed(u, 0, "a")
	typed(u, 1, "b")
	typed(u, 2, "c")
	g := u.Undo()
	if g == nil || len(g.actions) != 1 || string(g.actions[0].Data[0]) != "abc" {
		t.Fatalf("typing was not joined: %+v", g)
	}
	if !u.IsUndoEmpty() {
		t.Fatal("typing must be one step")
	}
}

func TestBackspacesAreOneStep(t *testing.T) {
	u := NewUndoStack()
	typed(u, 0, "abcd")
	u.Seal()
	backspace(u, 4, "d")
	backspace(u, 3, "c")
	backspace(u, 2, "b")
	g := u.Undo()
	if g == nil || len(g.actions) != 1 {
		t.Fatalf("backspaces were not joined: %+v", g)
	}
	a := g.actions[0]
	if string(a.Data[0]) != "bcd" || !a.Before.Equals(pos(0, 4)) || !a.After.Equals(pos(0, 1)) {
		t.Fatalf("joined backspaces = %q %v -> %v", a.Data[0], a.Before, a.After)
	}
}

func TestDifferentKindsAreSeparateSteps(t *testing.T) {
	u := NewUndoStack()
	typed(u, 0, "ab")
	// A line break, then typing on: three steps.
	u.PushAction(&EditAction{Class: INSERT, Kind: KindCommand,
		Before: pos(0, 2), After: pos(1, 0), Data: Rows_{Row_(""), Row_("")}}, true)
	u.PushAction(&EditAction{Class: INSERT, Kind: KindTypeChar,
		Before: pos(1, 0), After: pos(1, 1), Data: Rows_{Row_("c")}}, true)
	if n := steps(u); n != 3 {
		t.Fatalf("steps = %d, want 3", n)
	}
}

func TestCommandsAreNeverJoined(t *testing.T) {
	// Two C-k at the same place, as Emacs: two steps.
	u := NewUndoStack()
	for range 2 {
		u.PushAction(&EditAction{Class: DELETE, Kind: KindCommand,
			Before: pos(0, 0), After: pos(0, 0), Data: Rows_{Row_("line")}}, true)
	}
	if n := steps(u); n != 2 {
		t.Fatalf("steps = %d, want 2", n)
	}
}

func TestTypingAfterAGroupIsAStepOfItsOwn(t *testing.T) {
	u := NewUndoStack()
	u.BeginGroup()
	u.PushAction(&EditAction{Class: DELETE_BACKWARD, Kind: KindCommand,
		Before: pos(0, 3), After: pos(0, 0), Data: Rows_{Row_("old")}}, true)
	u.PushAction(&EditAction{Class: INSERT, Kind: KindTypeChar,
		Before: pos(0, 0), After: pos(0, 3), Data: Rows_{Row_("new")}}, true)
	u.EndGroup()
	typed(u, 3, "x") // right where the replacement ended
	if n := steps(u); n != 2 {
		t.Fatalf("steps = %d, want 2 (the replacement, then the typing)", n)
	}
}

func TestNestedGroupsAreOneStep(t *testing.T) {
	u := NewUndoStack()
	typed(u, 0, "a")
	u.BeginGroup()
	u.PushAction(&EditAction{Class: INSERT, Before: pos(0, 1), After: pos(0, 2), Data: Rows_{Row_("b")}}, true)
	u.BeginGroup()
	u.PushAction(&EditAction{Class: INSERT, Before: pos(0, 2), After: pos(0, 3), Data: Rows_{Row_("c")}}, true)
	u.EndGroup()
	u.PushAction(&EditAction{Class: INSERT, Before: pos(0, 3), After: pos(0, 4), Data: Rows_{Row_("d")}}, true)
	u.EndGroup()
	if n := steps(u); n != 2 {
		t.Fatalf("steps = %d, want 2", n)
	}
}

func TestTypingAfterUndoIsAStepOfItsOwn(t *testing.T) {
	u := NewUndoStack()
	typed(u, 0, "abc")
	u.Seal() // a cursor movement
	typed(u, 5, "x")
	u.Undo() // x is gone; the cursor is at 5
	typed(u, 3, "d")
	if g := u.Undo(); g == nil || string(g.actions[0].Data[0]) != "d" {
		t.Fatalf("typing after undo was joined with the step before: %+v", g)
	}
}

func TestGenChangesOnJoin(t *testing.T) {
	u := NewUndoStack()
	typed(u, 0, "a")
	idx, gen := u.Index(), u.Gen()
	typed(u, 1, "b")
	if u.Index() != idx {
		t.Fatal("the typing should have been joined")
	}
	if u.Gen() == gen {
		t.Fatal("Gen must change when an edit is joined")
	}
	gen = u.Gen()
	u.Seal()
	if u.Gen() != gen {
		t.Fatal("Seal does not change the history")
	}
}

func TestLastStepKind(t *testing.T) {
	u := NewUndoStack()
	if u.LastStepKind() != KindCommand {
		t.Fatal("no step: KindCommand")
	}
	u.BeginGroup()
	typed(u, 0, "a")
	u.Seal()
	typed(u, 5, "a")
	u.EndGroup()
	if k := u.LastStepKind(); k != KindTypeChar {
		t.Fatalf("kind = %v, want KindTypeChar", k)
	}
	u.BeginGroup()
	typed(u, 9, "a")
	backspace(u, 10, "a")
	u.EndGroup()
	if k := u.LastStepKind(); k != KindCommand {
		t.Fatalf("mixed kinds = %v, want KindCommand", k)
	}
}
