package comments

import (
	"slices"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestIntroducedTracksSpansNotLocations(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "base")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	scan := func(source string) FileScan {
		return scanCommentFixture(t, scanner, lm, "sample.yml", source)
	}
	const first = "# First note.\n"
	const middle = "# Middle note.\n"
	const last = "# Last note.\n"
	base := scan("ready: true\n" + first + middle + last + "value: 3\n")
	if len(base.Spans) != 1 || base.Spans[0].Identity != strings.TrimSuffix(first+middle+last, "\n") || base.Spans[0].End != 4 {
		t.Fatalf("base span: %+v", base)
	}
	for _, test := range []struct {
		name, source string
		want         []int
	}{
		{"moved", "\nvalue: 3\n  " + first + "  " + middle + "  " + last + "ready: true\n", nil},
		{"trimmed", "ready: true\n" + first + last + "value: 3\n", nil},
		{"single remaining line", "ready: true\n" + middle + "value: 3\n", nil},
		{"reworded", "ready: true\n" + first + "# Another detail.\n" + last + "value: 3\n", []int{3}},
		{"reordered", "ready: true\n" + last + middle + first + "value: 3\n", nil},
		{"copied", first + middle + last + "ready: true\n" + first + middle + last + "value: 3\n", []int{1}},
		{"copied after deletion", first + last + "ready: true\n" + first + middle + last + "value: 3\n", []int{1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var lines []int
			for _, f := range Introduced(scan(test.source), base) {
				lines = append(lines, f.Line)
			}
			if !slices.Equal(lines, test.want) {
				t.Errorf("introduced lines %v, want %v", lines, test.want)
			}
		})
	}
}

func TestIntroducedKeepsTrimmedProseBlock(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "base")
	scanner.cfg.Comment.Policy = config.PolicyIntent
	const (
		prefix  = "state: steady\n# custom layout\n"
		removed = "# layered defaults\n"
		suffix  = "# stable order\n# early policy\n"
		want    = "sample.yml:2: prose-block: 3+ consecutive comment lines starting here"
	)
	base := scanCommentFixture(t, scanner, lm, "sample.yml", prefix+removed+suffix)
	current := scanCommentFixture(t, scanner, lm, "sample.yml", prefix+suffix)
	for _, findings := range [][]Finding{base.Findings, current.Findings} {
		if len(findings) != 1 || findings[0].String() != want || findings[0].Mode != config.ModeBlock {
			t.Fatalf("findings %v, want exactly one blocking %q", findings, want)
		}
	}
	if got := Introduced(current, base); len(got) != 0 {
		t.Errorf("trimming the prose block introduced %v, want no findings", got)
	}
}

func TestIntroducedOneToOneAfterDeletions(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "base")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	const alpha = "# Alpha.\n"
	const beta = "# Beta.\n"
	const gamma = "# Gamma.\n"
	base := scanCommentFixture(t, scanner, lm, "sample.yml", alpha+beta+"\n"+alpha+gamma)
	current := scanCommentFixture(t, scanner, lm, "sample.yml", alpha+"\n"+beta+"\n"+beta)
	got := Introduced(current, base)
	if len(got) != 1 || got[0].Line != 5 {
		t.Errorf("should retain both distinct deletions but not copy: %v", got)
	}
}

func TestIntroducedRequiresNewCommentAndBlockMode(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "typescript")
	scanner.cfg.Comment.Block = []string{"restates-template"}
	const comment = "// Increments the count.\n"
	const code = "count++;\n"
	base := scanCommentFixture(t, scanner, lm, "sample.ts", comment+"total++;\n")
	current := scanCommentFixture(t, scanner, lm, "sample.ts", comment+code+"\n// Added retry accounting.\n"+code)
	if len(current.Findings) != 2 || len(base.Findings) != 0 || current.Findings[0].Mode != config.ModeBlock || current.Findings[1].Mode != config.ModeAdvisory {
		t.Fatalf("template and advisory fixtures: base %v, current %v", base.Findings, current.Findings)
	}
	if got := Introduced(current, base); len(got) != 0 {
		t.Errorf("code rename or new advisory introduced: %v", got)
	}
	if got := Introduced(current, FileScan{}); len(got) != 1 || got[0].Line != 1 {
		t.Errorf("block mode filtering without a base: %v", got)
	}
}

func TestNewMarkersUseCommentSpans(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "typescript")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	const marked = "// Domain contract gate:allow-comment\n"
	const code = "const x = 1;\n"
	base := scanCommentFixture(t, scanner, lm, "sample.ts", marked+code+"// Untagged contract\n")
	const doubled = "// Untagged contract gate:allow-comment gate:allow-comment"
	const foreign = "// Not a comment exemption gate:allow-commentary"
	current := scanCommentFixture(t, scanner, lm, "sample.ts", "\n  "+marked+code+"\n"+marked+"\n"+
		doubled+"\nconst literal = 'gate:allow-comment';\n"+foreign+"\n")
	got := NewMarkers(current, base)
	want := []MarkerUse{
		{Line: 5, Kind: commentMarker, Text: strings.TrimSpace(marked)},
		{Line: 7, Kind: commentMarker, Text: doubled},
		{Line: 7, Kind: commentMarker, Text: doubled},
		{Line: 9, Kind: "gate:allow-commentary", Text: foreign},
	}
	if !slices.Equal(got, want) {
		t.Errorf("new markers %+v, want %+v", got, want)
	}
	if f := Introduced(current, base); len(f) != 1 || f[0].Line != 9 || f[0].Rule != config.RuleAuthored {
		t.Errorf("only unsuppressed lookalike should be refused: %v", f)
	}
}

func TestNewMarkersOnOneSourceLine(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "typescript")
	const old = "/* First gate:allow-comment */"
	const added = "/* Second gate:allow-comment */"
	base := scanCommentFixture(t, scanner, lm, "sample.ts", old+" 1;\n")
	for _, chunk := range []string{old + " " + added, added + " " + old, old + " " + old} {
		current := scanCommentFixture(t, scanner, lm, "sample.ts", chunk+" 1;\n")
		want := added
		if !strings.Contains(chunk, added) {
			want = old
		}
		if got := NewMarkers(current, base); !slices.Equal(got, []MarkerUse{{Line: 1, Kind: commentMarker, Text: want}}) {
			t.Errorf("%q: new markers %v, want %q", chunk, got, want)
		}
	}
}
