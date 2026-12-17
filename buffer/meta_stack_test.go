package buffer

import "testing"

// The views of a buffer that are pushed and never popped (two panes that go
// to another buffer, one that comes back) do not pile up.
func TestPushMetaKeepsTheLatest(t *testing.T) {
	bs := &bufferSet{}
	var last *Meta
	for i := 0; i < 100; i++ {
		last = newMeta()
		bs.PushMeta(last)
	}
	if n := len(bs.GetMetas()); n != maxMetas {
		t.Fatalf("%d metas kept, want %d", n, maxMetas)
	}
	if bs.PopMeta() != last {
		t.Fatal("the last pushed meta is not popped first")
	}
}
