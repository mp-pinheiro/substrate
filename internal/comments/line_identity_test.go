package comments

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestLineIdentityAcrossEdits(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "typescript")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	const (
		code   = "const value = 1;\n"
		first  = "// The header is little-endian.\n"
		second = "// Incoming packets can be fragmented.\n"
		lint   = "// eslint-disable-next-line no-console\n"
		marked = "// The header is little-endian. gate:allow-comment\n"
	)
	for _, tc := range []struct {
		name, base, current string
		findings, markers   []int
	}{
		{name: "adjacent directive", base: first + code, current: first + lint + code},
		{name: "merged runs", base: first + "\n" + second + code, current: first + second + code},
		{name: "split run", base: first + second + code, current: first + code + second},
		{name: "moved trailing", base: second + "const value = 1; " + first, current: first + second + code},
		{name: "reflowed run", base: first + code, current: "// The header\n" + "// is little-endian.\n" + code},
		{name: "changed block delimiters", base: code + "/* The header is little-endian. */\n", current: code + first},
		{name: "whitespace only", base: first + code, current: " // The\theader  is little-endian.\n" + code},
		{name: "duplicate line", base: first + code, current: first + first + code, findings: []int{2}},
		{name: "duplicate after reflow", base: first + code, current: "// The header\n" + "// is little-endian.\n" + code + first, findings: []int{1}},
		{name: "changed case", base: first + code, current: "// The header is LITTLE-ENDIAN.\n" + code, findings: []int{1}},
		{name: "new prose after kept line", base: first + code, current: first + second + code, findings: []int{2}},
		{name: "old marker beside new prose", base: marked + code, current: marked + second + code, findings: []int{2}},
		{name: "duplicate marker line", base: marked + code, current: marked + marked + code, markers: []int{2}},
		{name: "new marker on kept prose", base: first + code, current: marked + code, markers: []int{1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := scanCommentFixture(t, scanner, lm, "sample.ts", tc.base)
			current := scanCommentFixture(t, scanner, lm, "sample.ts", tc.current)
			var findings, markers []int
			for _, f := range Introduced(current, base) {
				findings = append(findings, f.Line)
			}
			for _, m := range NewMarkers(current, base) {
				markers = append(markers, m.Line)
			}
			if !slices.Equal(findings, tc.findings) || !slices.Equal(markers, tc.markers) {
				t.Errorf("introduced findings/markers at %v/%v, want %v/%v", findings, markers, tc.findings, tc.markers)
			}
		})
	}
}

func TestNewProseBelowKeptBlock(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "go")
	const old = "package fixture\n\nvar x = 1\n\n/* Limits are in bytes. */\n"
	const added = "// The vendor drops the first packet on reconnect.\n" + "// A spare socket avoids the handshake.\n"
	base := scanCommentFixture(t, scanner, lm, "fixture.go", old+"var y = 2\n")
	current := scanCommentFixture(t, scanner, lm, "fixture.go", old+added+"var y = 2\n")
	got := Introduced(current, base)
	if len(got) != 1 || got[0].Line != 6 || got[0].Rule != "prose-block" || got[0].Mode != config.ModeBlock {
		t.Fatalf("expected the prose block at its first new line, got %v", got)
	}
}

func TestLineMatchingLargeFile(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "base")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	var base, candidate strings.Builder
	const blocks = 2300
	for i := range blocks {
		entry := fmt.Sprintf("# Stable ordering.\n# Shard %d is reserved.\n", i)
		base.WriteString(entry + "# Original footer.\n\n")
		candidate.WriteString(entry + "# yamllint disable-line rule:line-length\n\n")
	}
	candidate.WriteString("# Stable ordering.\n")
	old := scanCommentFixture(t, scanner, lm, "fixture.yml", base.String())
	current := scanCommentFixture(t, scanner, lm, "fixture.yml", candidate.String())
	got := Introduced(current, old)
	if len(got) != 1 || got[0].Line != blocks*4+1 || got[0].Text != "# Stable ordering." {
		t.Fatalf("expected only the extra copy at the end, got %d findings starting with %v", len(got), got[:min(3, len(got))])
	}
}
