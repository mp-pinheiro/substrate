package comments

import (
	"slices"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestCopiesNameTheNewLocation(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "go")
	const prefix = "package a\n\n"
	const separator = "var x = 1\n\n"
	const suffix = "func f() {}\n"
	for _, tc := range []struct {
		name, note string
		marker     bool
	}{
		{"finding", "// TODO fix the parser\n", false},
		{"marker", "// gate:allow-direct-install\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scanner.cfg.Comment.Policy = config.PolicyIntent
			base := scanCommentFixture(t, scanner, lm, "a.go", prefix+separator+tc.note+suffix)
			for _, candidate := range []struct {
				src  string
				line int
			}{
				{prefix + tc.note + separator + tc.note + suffix, 3},
				{prefix + separator + tc.note + suffix + "\n" + tc.note, 8},
			} {
				current := scanCommentFixture(t, scanner, lm, "a.go", candidate.src)
				var got []int
				if tc.marker {
					for _, marker := range NewMarkers(current, base) {
						got = append(got, marker.Line)
					}
				} else {
					for _, finding := range Introduced(current, base) {
						got = append(got, finding.Line)
					}
				}
				if !slices.Equal(got, []int{candidate.line}) {
					t.Errorf("%q: got new lines %v, want copy at %d", candidate.src, got, candidate.line)
				}
			}
		})
	}
}
