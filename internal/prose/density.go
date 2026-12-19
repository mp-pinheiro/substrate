package prose

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

const (
	sentenceWords  = 40
	paragraphWords = 120
	sectionWords   = 400
	parentheticals = 2
)

type sectionScan struct {
	key   string
	words int
}

type sectionState struct {
	open, marked bool
	key, title   string
	line         int
	firstUnit    int
	words        int
}

func wordCount(text string) int {
	n, inWord := 0, false
	for _, r := range text {
		if unicode.IsSpace(r) {
			inWord = false
			continue
		}
		if !inWord && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == hidden) {
			n++
			inWord = true
		}
	}
	return n
}

func excerptOf(text string) string {
	return strings.ReplaceAll(identity(text), string(hidden), " ")
}

func (s *markdownScanner) addDensity(line int, rule, text string, units textRange) {
	s.result.Findings = append(s.result.Findings, Finding{
		Name: s.result.Name, Line: line, Pack: densityPack, Rule: rule, Text: text,
		Mode: s.checker.cfg.ProsePackMode(densityPack, false),
	})
	s.result.findingUnits = append(s.result.findingUnits, units)
}

func (s *markdownScanner) density(kind blockKind, line int, text string, lines lineIndex, units []textRange, firstUnit int, markers []int) {
	if kind == heading {
		s.closeSection()
		marked := len(markers) != 0
		s.section = sectionState{open: true, marked: marked, key: identity(text), title: excerptOf(text), line: line, firstUnit: firstUnit}
		return
	}
	if kind != paragraph && kind != listParagraph {
		return
	}
	if !s.section.open {
		s.section = sectionState{open: true, line: line, firstUnit: firstUnit}
	}
	words := wordCount(text)
	s.section.words += words
	if words > paragraphWords && len(markers) == 0 {
		s.addDensity(line, "paragraph-length", fmt.Sprintf("paragraph of %d words", words),
			textRange{firstUnit, firstUnit + len(units)})
	}
	for i, u := range units {
		first, last := lines.lineAt(u.start), lines.lineAt(u.end-1)
		if slices.ContainsFunc(markers, func(m int) bool { return m >= first && m <= last }) {
			continue
		}
		sentence := text[u.start:u.end]
		within := textRange{firstUnit + i, firstUnit + i + 1}
		if n := wordCount(sentence); n > sentenceWords {
			s.addDensity(line+first, "sentence-length", fmt.Sprintf("sentence of %d words: %s", n, excerptOf(sentence)), within)
		}
		if n := strings.Count(sentence, "("); n > parentheticals {
			s.addDensity(line+first, "parentheticals", fmt.Sprintf("%d parentheticals: %s", n, excerptOf(sentence)), within)
		}
	}
}

func (s *markdownScanner) closeSection() {
	section := s.section
	s.section = sectionState{}
	if !section.open {
		return
	}
	s.result.sections = append(s.result.sections, sectionScan{key: section.key, words: section.words})
	if section.words <= sectionWords || section.marked {
		return
	}
	label := section.title
	if label == "" {
		label = "text before the first heading"
	}
	if s.result.sectionFindings == nil {
		s.result.sectionFindings = make(map[int]int)
	}
	s.result.sectionFindings[len(s.result.Findings)] = len(s.result.sections) - 1
	s.addDensity(section.line, "section-length", fmt.Sprintf("section of %d words: %s", section.words, label),
		textRange{section.firstUnit, len(s.result.Units)})
}

func sectionIntroduced(current, base FileScan) map[int]bool {
	if len(current.sectionFindings) == 0 {
		return nil
	}
	available := make(map[string][]int, len(base.sections))
	for _, section := range base.sections {
		available[section.key] = append(available[section.key], section.words)
	}
	order := make([]int, 0, len(current.sectionFindings))
	for finding := range current.sectionFindings {
		order = append(order, finding)
	}
	slices.Sort(order)
	introduced := make(map[int]bool, len(current.sectionFindings))
	for _, finding := range order {
		section := current.sections[current.sectionFindings[finding]]
		candidates := available[section.key]
		match := slices.IndexFunc(candidates, func(words int) bool { return words >= section.words })
		if match < 0 {
			introduced[finding] = true
			continue
		}
		available[section.key] = slices.Delete(candidates, match, match+1)
	}
	return introduced
}
