package transaction

import (
	"reflect"
	"testing"
)

func TestPatchScopeKeepsBothSidesOfRenames(t *testing.T) {
	const oldPath = "docs/old name.md"
	const newPath = "src/new\tname_test.go"
	const binary = "src-other/data.bin"
	raw := ":100644 100644 1234567 1234568 R075\x00" + oldPath + "\x00" + newPath + "\x00" +
		":000000 100644 0000000 1234569 A\x00" + binary + "\x00" +
		"2\t1\t\x00" + oldPath + "\x00" + newPath + "\x00-\t-\t" + binary + "\x00"
	got, err := parsePatchScope(raw, []string{"src"})
	if err != nil {
		t.Fatal(err)
	}
	want := patchScope{
		Tests:                patchLines{Added: 2},
		Docs:                 patchLines{Deleted: 1},
		TopLevelDirectories:  []string{"docs", "src", "src-other"},
		RootFiles:            []string{},
		NewFilesOutsideRoots: []string{binary},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("patch scope = %+v, want %+v", got, want)
	}
}
