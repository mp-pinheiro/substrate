package prose

import (
	"slices"
	"strings"
	"testing"
)

func sentence(words int) string {
	return "Read" + strings.Repeat(" the", words-1) + "."
}

func paragraphOf(sentences, words int) string {
	parts := make([]string, sentences)
	for i := range parts {
		parts[i] = sentence(words)
	}
	return strings.Join(parts, " ")
}

func sectionOf(paragraphs int) string {
	parts := []string{"## Parser"}
	for range paragraphs {
		parts = append(parts, paragraphOf(3, 38))
	}
	return strings.Join(parts, "\n\n")
}

func TestDensityCountsProseOnly(t *testing.T) {
	cfg := strictConfig()
	code := "```\n" + strings.Repeat("word ", 500) + "\n```"
	table := "| A | B |\n| - | - |\n" + strings.Repeat("| "+strings.Repeat("cell ", 20)+" | x |\n", 30)
	inline := "Read `" + strings.Repeat("a ", 60) + "` now."
	for _, text := range []string{"## Parser\n\n" + code, "## Parser\n\n" + table, inline} {
		if found := scan(text, cfg).Findings; len(found) != 0 {
			t.Errorf("counted non-prose text: %v", found)
		}
	}
	marked := sentence(41) + " <!-- gate:allow-prose -->"
	if found := scan(marked, cfg).Findings; len(found) != 0 {
		t.Errorf("marker did not exempt the sentence: %v", found)
	}
}

func TestDensityIntroduced(t *testing.T) {
	cfg := strictConfig()
	long := sentence(41)
	edited := "Write" + strings.TrimPrefix(long, "Read")
	section := sectionOf(4)
	cases := []struct {
		name, base, current string
		rules               []string
	}{
		{"unchanged long sentence", long + "\n\nRead the log.", long + "\n\nRead the other log.", nil},
		{"edited long sentence", long, edited, []string{"sentence-length"}},
		{"edit inside a long paragraph", paragraphOf(5, 30), paragraphOf(4, 30) + " Write" + strings.Repeat(" the", 29) + ".", []string{"paragraph-length"}},
		{"unchanged long section", section, section + "\n\n## Other\n\nRead the log.", nil},
		{"edit inside a long section keeps its size", section, strings.Replace(section, "Read", "Write", 1), nil},
		{"trim a long section", section + "\n\n" + paragraphOf(1, 30), section, nil},
		{"grow a long section", section, section + "\n\n" + paragraphOf(1, 30), []string{"section-length"}},
		{"new long section", "## Other\n\nRead the log.", "## Other\n\nRead the log.\n\n" + section, []string{"section-length"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var rules []string
			for _, f := range Introduced(scan(tc.current, cfg), scan(tc.base, cfg)) {
				rules = append(rules, f.Rule)
			}
			if !slices.Equal(rules, tc.rules) {
				t.Fatalf("want %v, got %v", tc.rules, rules)
			}
		})
	}
}
