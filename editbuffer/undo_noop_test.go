package editbuffer

import "testing"

// An action that changes nothing (an empty insertion, such as a key that has
// no text) is not recorded: the buffer stays unmodified.
func TestNoopActionIsNotRecorded(t *testing.T) {
	u := NewUndoStack()
	u.SetSavePoint()

	for _, data := range []Rows_{nil, {}, {Row_{}}} {
		u.PushAction(&EditAction{Class: INSERT, Data: data}, true)
		u.PushAction(&EditAction{Class: DELETE, Data: data}, false)
	}
	u.PushAction(nil, true)
	u.PushActionGroup(&actionGroup{actions: []*EditAction{nil, {Class: INSERT, Data: Rows_{Row_{}}}}})

	if u.IsDirty() || !u.IsUndoEmpty() {
		t.Fatalf("no-op actions were recorded: index %d", u.index)
	}

	// A real edit still is, and a newline (two empty rows) is one.
	u.PushAction(&EditAction{Class: INSERT, Data: Rows_{Row_{}, Row_{}}}, true)
	if !u.IsDirty() {
		t.Fatal("a newline was not recorded")
	}
}

// The no-op actions of a group are left out; the others stay, in order.
func TestPushActionGroupLeavesOutNoops(t *testing.T) {
	u := NewUndoStack()
	a := &EditAction{Class: INSERT, Data: Rows_{Row_("a")}}
	b := &EditAction{Class: INSERT, Data: Rows_{Row_("b")}}
	u.PushActionGroup(&actionGroup{actions: []*EditAction{a, {Class: INSERT}, nil, b}})
	g := u.Undo()
	if g == nil || len(g.actions) != 2 || string(g.actions[0].Data[0]) != "a" || string(g.actions[1].Data[0]) != "b" {
		t.Fatalf("group = %+v", g)
	}
}
