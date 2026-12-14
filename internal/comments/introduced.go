package comments

import (
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
)

type Span struct {
	Start, End int
	Identity   string
	Lines      []string
	Doc        bool
	normalized []string
	exempt     []bool
}

type MarkerUse struct {
	Line int
	Kind string
	Text string
}

type FileScan struct {
	Name          string
	Findings      []Finding
	Spans         []Span
	Docs          []DocSpan
	Markers       []MarkerUse
	Malformed     bool
	GeneratedLine int
	lines         []string
}

func Introduced(current, base FileScan) []Finding {
	var introduced []Finding
	var kept []lineMatches
	compared := false
	for _, finding := range current.Findings {
		if finding.Mode != config.ModeBlock || finding.span == 0 {
			continue
		}
		if !compared {
			kept = matchCommentLines(current, base)
			compared = true
		}
		n := firstNewFindingLine(current.Spans, kept, finding)
		if n == 0 {
			continue
		}
		if n != finding.Line && finding.Rule == config.RuleAuthored {
			finding.Text = current.lines[n-1]
		}
		finding.Line = n
		introduced = append(introduced, finding)
	}
	return introduced
}

func NewMarkers(current, base FileScan) []MarkerUse {
	if len(current.Markers) == 0 || len(base.Markers) == 0 {
		return current.Markers
	}
	kept := matchCommentLines(current, base)
	var markers []MarkerUse
	for i, span := range current.Spans {
		for row, text := range span.Lines {
			if !lineKept(kept, i, row) {
				markers = appendMarkerUses(markers, span.Start+row, text)
			}
		}
	}
	return markers
}

func firstNewFindingLine(spans []Span, kept []lineMatches, f Finding) int {
	start := f.span - 1
	end := max(f.Line, f.endLine)
	span := spans[start]
	allowBlank := f.Rule == config.RuleAuthored && span.normalized[f.Line-span.Start] == ""
	for i := start; i < len(spans) && spans[i].Start <= end; i++ {
		span = spans[i]
		for n := max(f.Line, span.Start); n <= min(end, span.End); n++ {
			row := n - span.Start
			if !lineKept(kept, i, row) && !span.exempts(row) && (allowBlank || span.normalized[row] != "") {
				return n
			}
		}
		if f.endLine == 0 || f.Rule == config.RuleAuthored {
			break
		}
	}
	return 0
}

func (s Span) exempts(row int) bool {
	return s.exempt != nil && s.exempt[row]
}

type lineMatches struct {
	all  bool
	rows []bool
}

func lineKept(matches []lineMatches, span, row int) bool {
	return matches != nil && (matches[span].all || matches[span].rows != nil && matches[span].rows[row])
}

func matchCommentLines(current, base FileScan) []lineMatches {
	if len(current.Spans) == 0 || len(base.Spans) == 0 {
		return nil
	}
	kept := make([]lineMatches, len(current.Spans))
	used := make([]bool, len(base.Spans))
	next := make([]int, len(base.Spans))
	runs := make(map[commentSite]int, len(base.Spans))
	remaining := len(current.Spans)
	currentSites := sourceSites{lines: current.lines}
	baseSites := sourceSites{lines: base.lines}

	matchRuns := func(textKey func(Span) string, includeSite bool) {
		key := func(sites *sourceSites, span Span) commentSite {
			text := textKey(span)
			if includeSite {
				return sites.at(text, span.Start, span.End)
			}
			return commentSite{text: text}
		}
		for i := len(base.Spans) - 1; i >= 0; i-- {
			if !used[i] {
				k := key(&baseSites, base.Spans[i])
				if k.text != "" {
					next[i], runs[k] = runs[k], i+1
				}
			}
		}
		for i, span := range current.Spans {
			if !kept[i].all {
				k := key(&currentSites, span)
				if j := runs[k] - 1; j >= 0 {
					runs[k] = next[j]
					used[j], kept[i].all = true, true
					remaining--
				}
			}
		}
		clear(runs)
	}
	exact := func(s Span) string { return strings.Join(s.normalized, "\n") }
	for _, key := range []func(Span) string{exact, runWords} {
		matchRuns(key, true)
		if remaining == 0 {
			return kept
		}
		matchRuns(key, false)
		if remaining == 0 {
			return kept
		}
	}

	lines := make(map[string]int)
	sites := make(map[commentSite]int)
	for i, span := range base.Spans {
		if !used[i] {
			for j, text := range span.normalized {
				lines[text]++
				if text != "" {
					n := span.Start + j
					sites[baseSites.at(text, n, n)]++
				}
			}
		}
	}
	for i, span := range current.Spans {
		if kept[i].all {
			continue
		}
		for j, text := range span.normalized {
			if text != "" && lines[text] > 0 {
				n := span.Start + j
				k := currentSites.at(text, n, n)
				if sites[k] > 0 {
					sites[k]--
					lines[text]--
					kept[i].keep(j, len(span.normalized))
				}
			}
		}
	}
	for i, span := range current.Spans {
		if kept[i].all {
			continue
		}
		for j, text := range span.normalized {
			if !lineKept(kept, i, j) && lines[text] > 0 {
				lines[text]--
				kept[i].keep(j, len(span.normalized))
			}
		}
	}
	return kept
}

func (m *lineMatches) keep(row, count int) {
	if count == 1 {
		m.all = true
		return
	}
	if m.rows == nil {
		m.rows = make([]bool, count)
	}
	m.rows[row] = true
}

type commentSite struct {
	text, before, after string
}

type sourceSites struct {
	lines                 []string
	start, end            int
	before, after         string
}

func (s *sourceSites) at(text string, start, end int) commentSite {
	if s.start != start {
		s.start, s.before = start, ""
		for n := start - 2; n >= 0; n-- {
			if s.before = strings.TrimSpace(s.lines[n]); s.before != "" {
				break
			}
		}
	}
	if s.end != end {
		s.end, s.after = end, ""
		for n := end; n < len(s.lines); n++ {
			if s.after = strings.TrimSpace(s.lines[n]); s.after != "" {
				break
			}
		}
	}
	return commentSite{text: text, before: s.before, after: s.after}
}

func runWords(span Span) string {
	if len(span.normalized) == 1 {
		return span.normalized[0]
	}
	var words strings.Builder
	for _, line := range span.normalized {
		if line != "" {
			if words.Len() > 0 {
				words.WriteByte(' ')
			}
			words.WriteString(line)
		}
	}
	return words.String()
}
