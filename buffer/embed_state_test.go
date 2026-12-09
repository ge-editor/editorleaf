package buffer

import (
	"os"
	"testing"
)

// The display states of the images are saved with the file's view state,
// by the file of the image, and restored when the file is opened again.
func TestEmbedStateRoundTrip(t *testing.T) {
	path, views := viewStateEnv(t, "# notes\n![a](a.png)\n")
	bs := loadedSet(t, path)
	SetEmbedSavedView(bs.EditBuffer, "/img/a.png", EmbedView{Scale: 1.5, ScrollX: 8})
	SetEmbedSavedView(bs.EditBuffer, "/img/b.png", EmbedView{}) // initial: not saved
	// The cursor at the start and no folds: the images alone are saved.
	if err := SaveState(bs.EditBuffer, newMeta()); err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(views); len(files) != 1 {
		t.Fatalf("view state not written: %v", files)
	}
	ReleaseEmbedSaved(bs.EditBuffer)
	if _, ok := EmbedSavedView(bs.EditBuffer, "/img/a.png"); ok {
		t.Fatal("not released")
	}

	bs2 := loadedSet(t, path)
	bs2.restoreState()
	v, ok := EmbedSavedView(bs2.EditBuffer, "/img/a.png")
	if !ok || v != (EmbedView{Scale: 1.5, ScrollX: 8}) {
		t.Fatalf("restored: %+v %v", v, ok)
	}
	if _, ok := EmbedSavedView(bs2.EditBuffer, "/img/b.png"); ok {
		t.Fatal("an initial state was saved")
	}

	// Back to the initial state everywhere: the saved state is removed.
	SetEmbedSavedView(bs2.EditBuffer, "/img/a.png", EmbedView{})
	if err := SaveState(bs2.EditBuffer, newMeta()); err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(views); len(files) != 0 {
		t.Fatalf("view state not removed: %v", files)
	}
}

func TestEmbedViewsDeepCopy(t *testing.T) {
	m := newMeta()
	m.EmbedViews = map[string]EmbedView{"/a.png": {Scale: 2}}
	c := m.DeepCopy()
	c.EmbedViews["/a.png"] = EmbedView{Scale: 3}
	if m.EmbedViews["/a.png"].Scale != 2 {
		t.Fatal("the views of a copy are shared")
	}
}
