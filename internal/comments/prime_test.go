package comments

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestPrimedScansMatchSingleFileScans(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "typescript")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	comment := qgSlash + " Explain the value."
	sources := []Source{
		{Name: "commented.ts", Content: []byte("export const a = 1;\n" + comment + "\n")},
		{Name: "copy.ts", Content: []byte("export const a = 1;\n" + comment + "\n")},
		{Name: "silent.ts", Content: []byte("export const b = 2;\n")},
		{Name: "bytes.ts", Content: []byte("export const c = 'á';\n" + qgSlash + " Opaque byte \xff here.\n")},
		{Name: "broken.ts", Content: []byte(comment + "\nexport const = {;\n")},
		{Name: "ignored.ts", Content: []byte("export const d = 1; " + qgSlash + " " + ignoreDirective + "\nexport const = {;\n")},
		{Name: "empty.ts"},
	}
	want := make([]FileScan, len(sources))
	for i, source := range sources {
		scan, err := scanner.Scan(context.Background(), lm, source.Name, source.Content)
		if err != nil {
			t.Fatal(err)
		}
		want[i] = scan
	}
	if len(want[0].Findings) != 1 || !want[4].Malformed || !want[5].Malformed {
		t.Fatalf("fixture lost its finding or its syntax error: %+v", want)
	}

	scanner.Prime(context.Background(), lm, sources)
	scanner.sgArgs = []string{"substrate-no-such-detector"}
	for range 2 {
		for i, source := range sources {
			got, err := scanner.Scan(context.Background(), lm, source.Name, source.Content)
			if err != nil {
				t.Fatalf("%s was scanned again after priming: %v", source.Name, err)
			}
			if !reflect.DeepEqual(got, want[i]) {
				t.Errorf("%s: primed scan %+v, single scan %+v", source.Name, got, want[i])
			}
		}
	}
	if _, err := scanner.Scan(context.Background(), lm, "commented.ts", []byte(comment+"\n")); err == nil {
		t.Error("changed content reused a primed result")
	}
}

func TestFailedPrimeStillFailsTheScan(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "typescript")
	scanner.sgArgs = []string{"false"}
	var sources []Source
	for i := range 3 {
		sources = append(sources, Source{Name: fmt.Sprintf("f%d.ts", i), Content: fmt.Appendf(nil, "export const v = %d;\n", i)})
	}
	scanner.Prime(context.Background(), lm, sources)
	for _, source := range sources {
		if _, err := scanner.Scan(context.Background(), lm, source.Name, source.Content); err == nil {
			t.Errorf("%s passed with a broken detector", source.Name)
		}
	}
}
