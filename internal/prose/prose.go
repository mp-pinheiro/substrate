package prose

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/lazyre"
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

	findingUnits    []textRange
	markerKeys      []string
	marked          map[int]bool
	sections        []sectionScan
	sectionFindings map[int]int
}

var conventionalSubject = lazyre.MustCompile(`^[a-z][a-z0-9-]*(?:\([^\r\n)]+\))?!?:[ \t]+`)

func CheckText(name, text string, ctx Context, cfg *config.Config) []Finding {
	text = stripInline(text, false, nil, false).text
	lines := indexLines(text)
	c := newChecker(ctx, cfg)
	var src syntax
	if ctx == CommitMessage {
		if loc := conventionalSubject.FindStringIndex(text); loc != nil {
			src.subjectStart = loc[1]
		}
		if len(lines) != 0 {
			src.bodyStart = lines[0]
		}
	}
	found := c.matches(text, nil, src)
	blank := false
	for line := range len(lines) + 1 {
		start, end := lines.bounds(text, line)
		pad, col := indentation(text[start:end], 0)
		headingText := strings.TrimRight(text[start+pad:end], " \t\r")
		if col <= 3 {
			if loc := atxHeading.FindStringIndex(headingText); loc != nil {
				body := closingATX.ReplaceAllString(headingText[loc[1]:], "")
				if titleCase.MatchString(body) {
					found = append(found, match{start: start + pad + loc[1], end: start + pad + loc[1] + len(body), pack: headingsPack, rule: "title-case"})
				}
			} else if blank && isSolidThematic(headingText) {
				found = append(found, match{start: start + pad, end: start + pad + len(headingText), pack: headingsPack, rule: "horizontal-rule"})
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
	if m.excerpt != "" {
		excerpt = m.excerpt
	}
	if strings.ContainsRune(excerpt, hidden) {
		excerpt = strings.ReplaceAll(excerpt, string(hidden), " ")
	}
	return Finding{
		Name: name, Line: line, Pack: m.pack, Rule: m.rule, Text: strings.TrimSpace(excerpt),
		Mode: c.cfg.ProsePackMode(m.pack, c.ctx == CommitMessage),
	}
}

func (s *markdownScanner) emit(block markdownBlock) {
	if block.kind == tableRow {
		s.emitTableRow(block)
		return
	}
	kind, line, raw := block.kind, block.line+1, block.raw
	inline := stripInline(raw, true, s.references, len(s.references) != 0)
	source := inline.localSource(raw, true)
	sourceLines := indexLines(source.text)
	units := unitsIn(source.text, kind)
	firstUnit := len(s.result.Units)
	for _, u := range units {
		s.result.Units = append(s.result.Units, Unit{
			Line: line + sourceLines.lineAt(u.start), Identity: identity(source.text[u.start:u.end]),
		})
	}
	rawLine, rest := 0, raw
	for _, marker := range inline.markerLines {
		start, end := sourceLines.bounds(source.text, marker)
		within := intersectUnits(units, start, end)
		for rawLine < marker {
			_, rest, _ = strings.Cut(rest, "\n")
			rawLine++
		}
		text, _, _ := strings.Cut(rest, "\n")
		key := identity(stripInline(text, true, nil, false).text)
		s.addMarker(line+marker, key, firstUnit+within.start, firstUnit+within.end)
	}
	if len(units) == 0 {
		return
	}
	s.density(kind, line, source.text, sourceLines, units, firstUnit, inline.markerLines)

	text := inline.text
	lines := sourceLines
	if inline.hasReferences {
		lines = indexLines(text)
		for i, u := range units {
			units[i] = source.sourceRange(u)
		}
	}
	var found []match
	if kind == thematicBreak {
		found = append(found, match{start: units[0].start, end: units[0].end, pack: headingsPack, rule: "horizontal-rule"})
	} else {
		found = s.checker.matches(text, found, syntax{linkStarts: inline.linkStarts, listLabel: kind == listParagraph})
		found = codeMatches(inline.codes, found)
		if kind == heading && titleCase.MatchString(identity(text)) {
			span := trimSpan(text, 0, len(text))
			found = append(found, match{start: span.start, end: span.end, pack: headingsPack, rule: "title-case"})
		}
	}
	for _, m := range orderMatches(found) {
		i := lines.lineAt(m.start)
		if slices.Contains(inline.markerLines, i) {
			continue
		}
		span := textRange{m.start, m.end}
		if inline.hasReferences {
			span = inline.sourceRange(span)
		}
		within := intersectUnits(units, span.start, span.end)
		s.result.Findings = append(s.result.Findings, s.checker.finding(s.result.Name, text, line+i, m))
		s.result.findingUnits = append(s.result.findingUnits, textRange{firstUnit + within.start, firstUnit + within.end})
	}
}

func (s *markdownScanner) addMarker(line int, key string, start, end int) {
	s.result.Markers = append(s.result.Markers, line)
	if key != "" && start != end {
		if s.result.marked == nil {
			s.result.marked = make(map[int]bool)
		}
		for i := start; i < end; i++ {
			s.result.marked[i] = true
		}
	}
	s.result.markerKeys = append(s.result.markerKeys, key)
}

func (s *markdownScanner) emitTableRow(block markdownBlock) {
	line := block.line + 1
	firstFinding := len(s.result.Findings)
	var row strings.Builder
	row.WriteByte('|')
	marked := false
	var found []match
	for i, cell := range tableCells(block.raw) {
		raw := block.raw[cell.start:cell.end]
		part := stripInline(raw, true, s.references, false)
		marker := len(part.markerLines) != 0
		marked = marked || marker
		key := identity(part.localSource(raw, false).text)
		if key != "" {
			row.WriteByte(' ')
			row.WriteString(key)
		}
		if !marker || key != "" || cell.start == 0 || cell.end != len(block.raw) {
			row.WriteString(" |")
		}
		if i < block.columns && !marked {
			found = s.checker.matches(part.text, found[:0], syntax{linkStarts: part.linkStarts, table: true})
			found = codeMatches(part.codes, found)
			for _, m := range orderMatches(found) {
				s.result.Findings = append(s.result.Findings, s.checker.finding(s.result.Name, part.text, line, m))
			}
		}
	}
	key := row.String()
	unit := len(s.result.Units)
	s.result.Units = append(s.result.Units, Unit{Line: line, Identity: key})
	if marked {
		clear(s.result.Findings[firstFinding:])
		s.result.Findings = s.result.Findings[:firstFinding]
		s.addMarker(line, key, unit, unit+1)
		return
	}
	for range len(s.result.Findings) - firstFinding {
		s.result.findingUnits = append(s.result.findingUnits, textRange{unit, unit + 1})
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
		if span := trimSpan(text, start, end); span.start < span.end {
			units = append(units, span)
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

func trimSpan(text string, start, end int) textRange {
	start = end - len(strings.TrimLeftFunc(text[start:end], gap))
	end = start + len(strings.TrimRightFunc(text[start:end], gap))
	return textRange{start, end}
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
