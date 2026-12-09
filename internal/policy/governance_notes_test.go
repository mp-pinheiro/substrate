package policy

import (
	"strings"
	"testing"
)

func TestGovernanceHiddenAdditions(t *testing.T) {
	for _, tt := range []struct {
		name, before, after string
		want, absent        []string
	}{
		{
			name:   "existing comments and controls do not repeat",
			before: "<!-- Previous note -->\nHeading\u200b\n",
			after:  "<!-- Previous note -->\nHeading\u200b updated\n<!-- New note -->",
			want:   []string{`HTML comment: " New note "`},
			absent: []string{"Previous note", "U+200B"},
		},
		{
			name:   "new duplicates still count",
			before: "<!-- old -->\u200b\n",
			after:  "<!-- old -->\u200b\u200b\n<!-- old -->\n",
			want:   []string{`HTML comment: " old "`, "Non-printing code point: U+200B"},
		},
		{
			name:   "ordinary RTL text and formatting",
			before: "Hello\n",
			after:  "שלום\r\n\tالسَّلَامُ\r\n",
		},
		{
			name:   "normalizing line endings does not add an existing comment",
			before: "<!-- Previous\r\nnote -->\r\n",
			after:  "<!-- Previous\nnote -->\n",
		},
		{
			name:   "control characters and default ignorable marks display safely",
			after:  "<!-- note\nnext\x1b\x07\rline\u202e\u034f\U000E0100 -->",
			want:   []string{"noteU+000AnextU+001BU+0007U+000DlineU+202EU+034FU+E0100", "Non-printing code point: U+000D"},
			absent: []string{"\x1b", "\x07", "\r", "\u202e", "\u034f", "\U000E0100"},
		},
		{
			name:   "removing hidden content does not produce a warning",
			before: "<!-- Previous note -->\u200b",
			after:  "Visible text",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := addedGovernanceContent(tt.before, tt.after)
			if len(tt.want) == 0 && got != "" {
				t.Fatalf("unexpected hidden content notes: %q", got)
			}
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("missing %q in %q", want, got)
				}
			}
			for _, absent := range tt.absent {
				if strings.Contains(got, absent) {
					t.Errorf("unexpected %q in %q", absent, got)
				}
			}
		})
	}
}
