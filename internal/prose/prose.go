package prose

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/mp-pinheiro/substrate/internal/config"
)

type Context int

const (
	Document Context = iota
	DocComment
	CommitMessage
)

type Finding struct {
	Name             string
	Line             int
	Pack, Rule, Text string
	Mode             config.Mode
}

func (f Finding) String() string {
	excerpt := strings.TrimSpace(f.Text)
	if strings.ContainsAny(excerpt, "\r\n") {
		excerpt = identity(excerpt)
	}
	remaining := 80
	for i := range excerpt {
		if remaining == 0 {
			excerpt = excerpt[:i]
			break
		}
		remaining--
	}
	return fmt.Sprintf("%s:%d: prose/%s: %s: %s", f.Name, f.Line, f.Pack, f.Rule, excerpt)
}

type Unit struct {
	Line     int
	Identity string
}

type FileScan struct {
	Name     string
	Findings []Finding
	Units    []Unit
	Markers  []int

	findingUnits []textRange
	markerKeys   []string
	marked       map[int]bool
}

func CheckText(name, text string, ctx Context, cfg *config.Config) []Finding {
	text = stripInline(text, false).text
	c := newChecker(ctx, cfg)
	found := c.matches(text, nil, syntax{})
	lines := indexLines(text)
	blank := false
	for line := range len(lines) + 1 {
		start, end := lines.bounds(text, line)
		pad, col := indentation(text[start:end], 0)
		headingText := strings.TrimRight(text[start+pad:end], " \t\r")
		if col <= 3 {
			if loc := atxHeading.FindStringIndex(headingText); loc != nil {
				body := closingATX.ReplaceAllString(headingText[loc[1]:], "")
				if titleCase.MatchString(body) {
					found = append(found, match{start + pad + loc[1], start + pad + loc[1] + len(body), headingsPack, "title-case"})
				}
			} else if blank && isSolidThematic(headingText) {
				found = append(found, match{start + pad, start + pad + len(headingText), headingsPack, "horizontal-rule"})
			}
		}
		blank = headingText == ""
	}
	var findings []Finding
	for _, m := range orderMatches(found) {
		findings = append(findings, c.finding(name, text, 1+lines.lineAt(m.start), m))
	}
	return findings
}

func (c checker) finding(name, text string, line int, m match) Finding {
	excerpt := text[m.start:m.end]
	if strings.ContainsRune(excerpt, hidden) {
		excerpt = strings.ReplaceAll(excerpt, string(hidden), " ")
	}
	return Finding{
		Name: name, Line: line, Pack: m.pack, Rule: m.rule, Text: strings.TrimSpace(excerpt),
		Mode: c.cfg.ProsePackMode(m.pack, c.ctx == CommitMessage),
	}
}

func (s *markdownScanner) emit(kind blockKind, line int, raw string) {
	inline := stripInline(raw, true)
	text := inline.text
	lines := indexLines(text)
	units := unitsIn(text, kind)
	firstUnit := len(s.result.Units)
	for _, u := range units {
		s.result.Units = append(s.result.Units, Unit{
			Line: line + 1 + lines.lineAt(u.start), Identity: identity(text[u.start:u.end]),
		})
	}
	for _, marker := range inline.markerLines {
		start, end := lines.bounds(text, marker)
		s.result.Markers = append(s.result.Markers, line+1+marker)
		key := identity(text[start:end])
		if key != "" {
			within := intersectUnits(units, start, end)
			if within.start != within.end {
				var parts strings.Builder
				parts.WriteString(key)
				if s.result.marked == nil {
					s.result.marked = make(map[int]bool)
				}
				for i := firstUnit + within.start; i < firstUnit+within.end; i++ {
					s.result.marked[i] = true
					parts.WriteByte(0)
					parts.WriteString(s.result.Units[i].Identity)
				}
				key = parts.String()
			}
		}
		s.result.markerKeys = append(s.result.markerKeys, key)
	}
	if len(units) == 0 {
		return
	}

	var found []match
	switch kind {
	case thematicBreak:
		found = append(found, match{units[0].start, units[0].end, headingsPack, "horizontal-rule"})
	case tableRow:
		for _, cell := range tableCells(text) {
			added := len(found)
			found = s.checker.matches(text[cell.start:cell.end], found, syntax{linkStarts: inline.linkStarts, offset: cell.start})
			for i := added; i < len(found); i++ {
				found[i].start += cell.start
				found[i].end += cell.start
			}
		}
	default:
		found = s.checker.matches(text, found, syntax{linkStarts: inline.linkStarts, listLabel: kind == listParagraph})
		if kind == heading && titleCase.MatchString(identity(text)) {
			found = append(found, match{units[0].start, units[0].end, headingsPack, "title-case"})
		}
	}
	for _, m := range orderMatches(found) {
		i := lines.lineAt(m.start)
		if slices.Contains(inline.markerLines, i) {
			continue
		}
		within := intersectUnits(units, m.start, m.end)
		s.result.Findings = append(s.result.Findings, s.checker.finding(s.result.Name, text, line+1+i, m))
		s.result.findingUnits = append(s.result.findingUnits, textRange{firstUnit + within.start, firstUnit + within.end})
	}
}

type lineIndex []int

func indexLines(text string) lineIndex {
	var starts lineIndex
	for i := 0; i < len(text); {
		n := strings.IndexByte(text[i:], '\n')
		if n < 0 {
			break
		}
		i += n + 1
		starts = append(starts, i)
	}
	return starts
}

func (lines lineIndex) lineAt(offset int) int {
	return sort.Search(len(lines), func(i int) bool { return lines[i] > offset })
}

func (lines lineIndex) bounds(text string, line int) (int, int) {
	start, end := 0, len(text)
	if line > 0 {
		start = lines[line-1]
	}
	if line < len(lines) {
		end = lines[line] - 1
	}
	return start, end
}

func unitsIn(text string, kind blockKind) []textRange {
	var units []textRange
	appendUnit := func(start, end int) {
		start = end - len(strings.TrimLeftFunc(text[start:end], gap))
		end = start + len(strings.TrimRightFunc(text[start:end], gap))
		if start < end {
			units = append(units, textRange{start, end})
		}
	}
	start := 0
	if kind == paragraph || kind == listParagraph {
		for i, r := range text {
			if strings.ContainsRune(".!?", r) && (i+1 == len(text) || unicode.IsSpace(runeAfter(text, i+1))) {
				appendUnit(start, i+1)
				start = i + 1
			}
		}
	}
	appendUnit(start, len(text))
	return units
}

func intersectUnits(units []textRange, start, end int) textRange {
	return textRange{
		sort.Search(len(units), func(i int) bool { return units[i].end > start }),
		sort.Search(len(units), func(i int) bool { return units[i].start >= end }),
	}
}

func gap(r rune) bool {
	return r == hidden || unicode.IsSpace(r)
}

func identity(text string) string {
	text = strings.TrimFunc(text, gap)
	wasSpace := false
	for _, r := range text {
		isSpace := gap(r)
		if isSpace && (wasSpace || r != ' ') {
			return strings.Join(strings.FieldsFunc(text, gap), " ")
		}
		wasSpace = isSpace
	}
	return text
}
