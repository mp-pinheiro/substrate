package prose

import (
	"slices"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
)

type unitKey struct {
	identity string
	marked   bool
}

func Introduced(current, base FileScan) []Finding {
	if !slices.ContainsFunc(current.Findings, func(f Finding) bool { return f.Mode == config.ModeBlock }) {
		return nil
	}
	added := unmatchedUnits(current, base)
	grown := sectionIntroduced(current, base)
	var findings []Finding
	for i, f := range current.Findings {
		if f.Mode != config.ModeBlock {
			continue
		}
		if _, section := current.sectionFindings[i]; section {
			if grown[i] {
				findings = append(findings, f)
			}
			continue
		}
		var within textRange
		if i < len(current.findingUnits) {
			within = current.findingUnits[i]
		} else {
			within = unitsAtLine(current.Units, f.Line)
		}
		if slices.Contains(added[within.start:within.end], true) {
			findings = append(findings, f)
		}
	}
	return findings
}

func unmatchedUnits(current, base FileScan) []bool {
	counts := make(map[unitKey]int, len(base.Units))
	for i := range base.Units {
		counts[base.unitKey(i)]++
	}
	added := make([]bool, len(current.Units))
	for i := range current.Units {
		added[i] = !consume(counts, current.unitKey(i))
	}
	for i, unmatched := range added {
		if unmatched {
			key := current.unitKey(i)
			key.marked = !key.marked
			added[i] = !consume(counts, key)
		}
	}
	return added
}

func (s FileScan) unitKey(i int) unitKey {
	unit := s.Units[i]
	if s.marked != nil || len(s.markerKeys) != 0 {
		return unitKey{unit.Identity, s.marked[i]}
	}
	return unitKey{unit.Identity, slices.Contains(s.Markers, unit.Line)}
}

func NewMarkers(current, base FileScan) []int {
	if len(current.Markers) == 0 {
		return nil
	}
	counts := make(map[string]int, len(base.Markers))
	for i := range base.Markers {
		counts[base.markerKey(i)]++
	}
	var added []int
	for i, line := range current.Markers {
		if !consume(counts, current.markerKey(i)) {
			added = append(added, line)
		}
	}
	return added
}

func (s FileScan) markerKey(i int) string {
	if i < len(s.markerKeys) {
		return s.markerKeys[i]
	}
	within := unitsAtLine(s.Units, s.Markers[i])
	if within.start == within.end {
		return ""
	}
	var parts strings.Builder
	for i, unit := range s.Units[within.start:within.end] {
		if i > 0 {
			parts.WriteByte(' ')
		}
		parts.WriteString(unit.Identity)
	}
	return parts.String()
}

func unitsAtLine(units []Unit, line int) textRange {
	start, _ := slices.BinarySearchFunc(units, line, func(u Unit, line int) int { return u.Line - line })
	end := start
	for end < len(units) && units[end].Line == line {
		end++
	}
	return textRange{start, end}
}

func consume[K comparable](counts map[K]int, key K) bool {
	if counts[key] == 0 {
		return false
	}
	counts[key]--
	return true
}
