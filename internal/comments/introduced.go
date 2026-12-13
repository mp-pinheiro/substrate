package comments

import (
	"sort"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
)

type Span struct {
	Start, End int
	Identity   string
	Lines      []string
	Doc        bool
}

type MarkerUse struct {
	Line int
	Text string
}

type FileScan struct {
	Name      string
	Findings  []Finding
	Spans     []Span
	Docs      []DocSpan
	Markers   []MarkerUse
	Malformed bool
}

func Introduced(current, base FileScan) []Finding {
	var introduced []Finding
	var kept []bool
	compared := false
	for _, finding := range current.Findings {
		if finding.Mode != config.ModeBlock {
			continue
		}
		i := finding.span - 1
		if i < 0 || i >= len(current.Spans) || !coversLine(current.Spans[i], finding.Line) {
			i = spanAt(current.Spans, finding.Line)
		}
		if i < 0 {
			continue
		}
		if !compared {
			kept = keptSpans(current.Spans, base.Spans)
			compared = true
		}
		if kept == nil || !kept[i] {
			introduced = append(introduced, finding)
		}
	}
	return introduced
}

func NewMarkers(current, base FileScan) []MarkerUse {
	if len(current.Markers) == 0 {
		return nil
	}
	kept := keptSpans(current.Spans, base.Spans)
	var markers []MarkerUse
	var overlap map[MarkerUse]int
	for _, marker := range current.Markers {
		i := spanAt(current.Spans, marker.Line)
		if i < 0 {
			continue
		}
		if kept == nil || i == 0 || !coversLine(current.Spans[i-1], marker.Line) {
			if kept == nil || !kept[i] {
				markers = append(markers, marker)
			}
			continue
		}
		if overlap == nil {
			overlap = map[MarkerUse]int{}
		}
		n, cached := overlap[marker]
		if !cached {
			for j := i; j >= 0 && coversLine(current.Spans[j], marker.Line); j-- {
				span := current.Spans[j]
				row := marker.Line - span.Start
				if kept[j] && row < len(span.Lines) && span.Lines[row] == marker.Text {
					n += commentMarkerCount(marker.Text)
				}
			}
		}
		if n == 0 {
			markers = append(markers, marker)
		} else {
			n--
		}
		overlap[marker] = n
	}
	return markers
}

func coversLine(span Span, line int) bool { return span.Start <= line && line <= span.End }

func spanAt(spans []Span, line int) int {
	i := sort.Search(len(spans), func(i int) bool { return spans[i].Start > line }) - 1
	if i >= 0 && coversLine(spans[i], line) {
		return i
	}
	return -1
}

func keptSpans(current, base []Span) []bool {
	if len(current) == 0 || len(base) == 0 {
		return nil
	}
	kept := make([]bool, len(current))
	exact := make(map[string]int, len(base))
	for _, span := range base {
		exact[span.Identity]++
	}
	var byFirstLine map[string][]int
	for i, span := range current {
		if exact[span.Identity] > 0 {
			exact[span.Identity]--
			kept[i] = true
		} else if len(span.Lines) > 0 {
			if byFirstLine == nil {
				byFirstLine = make(map[string][]int)
			}
			byFirstLine[strings.TrimSpace(span.Lines[0])] = nil
		}
	}
	if len(byFirstLine) == 0 {
		return kept
	}
	for i, span := range base {
		if exact[span.Identity] == 0 {
			continue
		}
		exact[span.Identity]--
		for _, line := range span.Lines {
			line = strings.TrimSpace(line)
			if choices, ok := byFirstLine[line]; ok && (len(choices) == 0 || choices[len(choices)-1] != i) {
				byFirstLine[line] = append(choices, i)
			}
		}
	}

	claimed := make([]int, len(base))
	seen := make([]int, len(base))
	var claim func(int, int) bool
	claim = func(i, visit int) bool {
		lines := current[i].Lines
		for _, j := range byFirstLine[strings.TrimSpace(lines[0])] {
			if seen[j] == visit || len(lines) >= len(base[j].Lines) || !containsInOrder(base[j].Lines, lines) {
				continue
			}
			seen[j] = visit
			if claimed[j] == 0 || claim(claimed[j]-1, visit) {
				claimed[j] = i + 1
				return true
			}
		}
		return false
	}
	for i, span := range current {
		if !kept[i] && len(span.Lines) > 0 {
			kept[i] = claim(i, i+1)
		}
	}
	return kept
}

func containsInOrder(base, current []string) bool {
	for _, line := range base {
		if strings.TrimSpace(line) == strings.TrimSpace(current[0]) {
			current = current[1:]
			if len(current) == 0 {
				return true
			}
		}
	}
	return false
}
