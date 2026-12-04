package syntax

import (
	"reflect"
	"testing"
)

func TestFoldsFromOutline(t *testing.T) {
	scopes := []Scope{
		{HeaderRow: 0, EndRow: 10},
		{HeaderRow: 1, EndRow: 4},
		{HeaderRow: 2, EndRow: 2}, // one row: nothing to hide, but a level
		{HeaderRow: 3, EndRow: 4},
		{HeaderRow: 5, EndRow: 9},
		{HeaderRow: 12, EndRow: 15},
	}
	want := []Fold{
		{Start: 0, End: 10, Kind: "scope", Level: 1},
		{Start: 1, End: 4, Kind: "scope", Level: 2},
		{Start: 3, End: 4, Kind: "scope", Level: 3},
		{Start: 5, End: 9, Kind: "scope", Level: 2},
		{Start: 12, End: 15, Kind: "scope", Level: 1},
	}
	if got := FoldsFromOutline(scopes); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestRegisterFolder(t *testing.T) {
	RegisterFolder(" Test-Lang ", func([][]byte) []Fold { return []Fold{{Start: 1, End: 2}} })
	f, ok := LookupFolder("test-lang")
	if !ok || len(f(nil)) != 1 {
		t.Fatal("folder not found")
	}
	if _, ok := LookupFolder("other"); ok {
		t.Fatal("unexpected folder")
	}
}
