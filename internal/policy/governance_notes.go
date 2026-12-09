package policy

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

func hiddenGovernanceRune(r rune) bool {
	return !unicode.IsPrint(r) || unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) || unicode.Is(unicode.Variation_Selector, r)
}

func governanceCodePoint(text string, i int, r rune) bool {
	return r != '\n' && r != '\t' && (r != '\r' || i+1 == len(text) || text[i+1] != '\n') && hiddenGovernanceRune(r)
}

func escapeGovernanceText(text string) string {
	var escaped strings.Builder
	last := 0
	for i, r := range text {
		if hiddenGovernanceRune(r) {
			escaped.WriteString(text[last:i])
			fmt.Fprintf(&escaped, "U+%04X", r)
			_, width := utf8.DecodeRuneInString(text[i:])
			last = i + width
		}
	}
	if last == 0 {
		return text
	}
	escaped.WriteString(text[last:])
	return escaped.String()
}

func addedGovernanceContent(before, after string) string {
	if before == after {
		return ""
	}
	var notes strings.Builder
	add := func(format string, a ...any) {
		if notes.Len() == 0 {
			notes.WriteString("\n\nAdded hidden content:")
		}
		notes.WriteString("\n- ")
		fmt.Fprintf(&notes, format, a...)
	}
	if strings.Contains(after, "<!--") {
		var existing map[string]int
		eachGovernanceComment(before, func(text string) {
			if existing == nil {
				existing = make(map[string]int)
			}
			existing[strings.ReplaceAll(text, "\r\n", "\n")]++
		})
		eachGovernanceComment(after, func(text string) {
			key := strings.ReplaceAll(text, "\r\n", "\n")
			if existing[key] > 0 {
				existing[key]--
				return
			}
			add("HTML comment: %q", escapeGovernanceText(text))
		})
	}
	var codePoints map[rune]int
	for i, r := range after {
		if governanceCodePoint(after, i, r) {
			if codePoints == nil {
				codePoints = make(map[rune]int)
			}
			codePoints[r]++
		}
	}
	if codePoints != nil {
		for i, r := range before {
			if n := codePoints[r]; n > 0 && governanceCodePoint(before, i, r) {
				codePoints[r] = n - 1
			}
		}
		for i, r := range after {
			if codePoints[r] > 0 && governanceCodePoint(after, i, r) {
				add("Non-printing code point: U+%04X", r)
				delete(codePoints, r)
			}
		}
	}
	return notes.String()
}

func eachGovernanceComment(text string, fn func(string)) {
	for {
		_, rest, found := strings.Cut(text, "<!--")
		if !found {
			return
		}
		if next, ok := strings.CutPrefix(rest, ">"); ok {
			fn("")
			text = next
			continue
		}
		if next, ok := strings.CutPrefix(rest, "->"); ok {
			fn("")
			text = next
			continue
		}
		for i := 0; ; {
			j := strings.Index(rest[i:], "--")
			if j < 0 {
				fn(rest)
				return
			}
			i += j
			end := i + 2
			if end < len(rest) && rest[end] == '!' {
				end++
			}
			if end < len(rest) && rest[end] == '>' {
				fn(rest[:i])
				text = rest[end+1:]
				break
			}
			i++
		}
	}
}
