package buffer

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func useTempClosedBuffersFile(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "closed-buffers.json")
	old := ClosedBuffersFile
	ClosedBuffersFile = func() (string, error) { return file, nil }
	t.Cleanup(func() { ClosedBuffersFile = old })
	return file
}

func noOpenWorkspace(string) (LockWorkspace, bool) { return LockWorkspace{}, false }

func TestClosedBuffersMissingFile(t *testing.T) {
	useTempClosedBuffersFile(t)
	files, err := LoadClosedBuffers("w1")
	if err != nil || files != nil {
		t.Fatalf("LoadClosedBuffers = %v, %v; want nil, nil", files, err)
	}
}

func TestClosedBuffersKeepOrderAndOthers(t *testing.T) {
	useTempClosedBuffersFile(t)
	w1 := LockWorkspace{ID: "w1", Name: "one"}
	w2 := LockWorkspace{ID: "w2", Name: "two"}

	// The order is kept as given (the most recently used first), also for
	// files that do not exist.
	if err := UpdateClosedBuffers([]ClosedBuffers{
		{LockWorkspace: w1, Files: []string{"/z/b.go", "/z/a.go"}},
		{LockWorkspace: w2, Files: []string{"/y/c.go"}},
	}, noOpenWorkspace); err != nil {
		t.Fatal(err)
	}

	// Replacing w1 keeps w2, a workspace that is not open now.
	if err := UpdateClosedBuffers([]ClosedBuffers{
		{LockWorkspace: w1, Files: []string{"/z/a.go"}},
	}, noOpenWorkspace); err != nil {
		t.Fatal(err)
	}
	got1, _ := LoadClosedBuffers("w1")
	got2, _ := LoadClosedBuffers("w2")
	if !slices.Equal(got1, []string{"/z/a.go"}) || !slices.Equal(got2, []string{"/y/c.go"}) {
		t.Fatalf("w1 = %v, w2 = %v", got1, got2)
	}

	// An empty list drops the workspace from the file.
	if err := UpdateClosedBuffers([]ClosedBuffers{{LockWorkspace: w1}}, noOpenWorkspace); err != nil {
		t.Fatal(err)
	}
	if got, _ := LoadClosedBuffers("w1"); got != nil {
		t.Fatalf("w1 = %v, want nil", got)
	}
}

func TestClosedBuffersRefreshOpenWorkspace(t *testing.T) {
	file := useTempClosedBuffersFile(t)
	if err := UpdateClosedBuffers([]ClosedBuffers{
		{LockWorkspace: LockWorkspace{ID: "w2", Name: "old"}, Files: []string{"/y/c.go"}},
	}, noOpenWorkspace); err != nil {
		t.Fatal(err)
	}
	current := func(id string) (LockWorkspace, bool) {
		if id == "w2" {
			return LockWorkspace{ID: "w2", Name: "new", Path: "/y/new.ge-workspace"}, true
		}
		return LockWorkspace{}, false
	}
	if err := UpdateClosedBuffers(nil, current); err != nil {
		t.Fatal(err)
	}
	cs, err := readClosedStore()
	if err != nil {
		t.Fatal(err)
	}
	if len(cs.Workspaces) != 1 || cs.Workspaces[0].Name != "new" || cs.Workspaces[0].Path != "/y/new.ge-workspace" {
		t.Fatalf("workspaces = %+v (file %s)", cs.Workspaces, file)
	}
}

func TestClosedBuffersBrokenFileNotOverwritten(t *testing.T) {
	file := useTempClosedBuffersFile(t)
	if err := os.WriteFile(file, []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := UpdateClosedBuffers([]ClosedBuffers{
		{LockWorkspace: LockWorkspace{ID: "w1"}, Files: []string{"/z/a.go"}},
	}, noOpenWorkspace)
	if err == nil {
		t.Fatal("UpdateClosedBuffers on a broken file: want an error")
	}
	b, _ := os.ReadFile(file)
	if string(b) != "{broken" {
		t.Fatalf("the broken file was overwritten: %q", b)
	}
}

func TestEditClosedBuffersGetsWhatIsInTheFile(t *testing.T) {
	dir := t.TempDir()
	old := ClosedBuffersFile
	ClosedBuffersFile = func() (string, error) { return filepath.Join(dir, "closed-buffers.json"), nil }
	defer func() { ClosedBuffersFile = old }()

	w := LockWorkspace{ID: "w"}
	_ = UpdateClosedBuffers([]ClosedBuffers{{LockWorkspace: w, Files: []string{"/a"}}}, noOpenWorkspace)
	if got, _ := LoadClosedBuffers("w"); !slices.Equal(got, []string{"/a"}) {
		t.Fatalf("got %v", got)
	}
	add := func(p string) {
		if err := EditClosedBuffers([]LockWorkspace{w}, func(id string, files []string) []string {
			return append([]string{p}, files...)
		}, noOpenWorkspace); err != nil {
			t.Fatal(err)
		}
	}
	add("/b")
	add("/c")
	if got, _ := LoadClosedBuffers("w"); !slices.Equal(got, []string{"/c", "/b", "/a"}) {
		t.Fatalf("got %v", got)
	}
}
