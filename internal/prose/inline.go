package prose

import (
	"slices"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

const (
	hidden  = '\x00'
	omitted = '\x01'
)

type textRange struct{ start, end int }

type inlineShift struct{ at, removed int }

type codeSpan struct {
	at   int
	body string
}

type inlineScan struct {
	text          string
	markerLines   []int
	linkStarts    []int
	shifts        []inlineShift
	codes         []codeSpan
	hasReferences bool
}

func (s inlineScan) localSource(raw string, positions bool) inlineScan {
	if s.hasReferences {
		return stripInline(raw, true, nil, positions)
	}
	return s
}

func (s inlineScan) sourceRange(r textRange) textRange {
	return textRange{s.sourceOffset(r.start), s.sourceOffset(r.end-1) + 1}
}

func (s inlineScan) sourceOffset(at int) int {
	i, exact := slices.BinarySearchFunc(s.shifts, at, func(p inlineShift, offset int) int { return p.at - offset })
	if !exact {
		i--
	}
	if i >= 0 {
		at += s.shifts[i].removed
	}
	return at
}

var (
	autolink = lazyre.MustCompile(`^<(?:[A-Za-z][A-Za-z0-9+.-]{1,31}:[^\x00-\x20<>]*|[a-zA-Z0-9.!#$%&'*+/=?^_\x60{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9.-]*[a-zA-Z0-9])?)>`)
	htmlTag  = lazyre.MustCompile(`^(?:</[A-Za-z][A-Za-z0-9-]*[ \t\r\n]*>|<[A-Za-z][A-Za-z0-9-]*(?:[ \t\r\n]+[A-Za-z_:][\w.:-]*(?:[ \t\r\n]*=[ \t\r\n]*(?:"[^"]*"|'[^']*'|[^ \t\r\n"'=<>\x60]+))?)*[ \t\r\n]*/?>)`)
	blankRun = lazyre.MustCompile(`\n[ \t\r]*\n`)
)

func stripInline(text string, markdown bool, references map[string]struct{}, positions bool) inlineScan {
	result := inlineScan{text: text}
	if !strings.ContainsAny(text, "`[<\\") {
		return result
	}
	var mask []byte
	mark := func(start, end int, barrier bool) {
		if mask == nil {
			mask = []byte(text)
		}
		for i := start; i < end; i++ {
			if mask[i] != '\n' {
				mask[i] = omitted
			}
		}
		if barrier {
			mask[start] = hidden
		}
	}
	var brackets []int
	var codeStarts []int
	noMoreComments := false
	line := 0
	for i := 0; i < len(text); {
		end := i + 1
		switch text[i] {
		case '\\':
			if i+1 < len(text) && isASCIIPunctuation(text[i+1]) {
				end++
			}
		case '`':
			ticks := sameRun(text, i)
			end = i + ticks
			if close := closingTicks(text, end, ticks); close >= 0 {
				codeStarts = append(codeStarts, i)
				result.codes = append(result.codes, codeSpan{at: -1, body: text[i+ticks : close]})
				end = close + ticks
				mark(i, end, true)
			}
		case '[':
			if markdown {
				brackets = append(brackets, i)
			}
		case ']':
			if markdown && len(brackets) > 0 {
				open := brackets[len(brackets)-1]
				brackets = brackets[:len(brackets)-1]
				if close, reference := linkEnd(text, open, i, references); close >= end {
					result.hasReferences = result.hasReferences || reference
					if open > 0 && text[open-1] == '!' && !escaped(text, open-1) {
						mark(open-1, open, false)
					}
					mark(open, open+1, false)
					result.linkStarts = append(result.linkStarts, open+1)
					mark(i, close, false)
					end = close
				}
			}
		case '<':
			if !markdown {
				break
			}
			rest := text[i:]
			if !noMoreComments && strings.HasPrefix(rest, "<!--") {
				close := strings.Index(rest[2:], "-->")
				if close < 0 {
					noMoreComments = true
					break
				}
				body, stop := i+4, i+2+close
				end = stop + 3
				if body <= stop {
					comment := text[body:stop]
					if !strings.ContainsRune(comment, '\n') && strings.TrimSpace(comment) == "gate:allow-prose" {
						if len(result.markerLines) == 0 || result.markerLines[len(result.markerLines)-1] != line {
							result.markerLines = append(result.markerLines, line)
						}
					}
				}
				mark(i, end, false)
			} else if loc := autolink.FindStringIndex(rest); loc != nil {
				end = i + loc[1]
				mark(i, end, true)
			} else if loc := htmlTag.FindStringIndex(rest); loc != nil {
				end = i + loc[1]
				mark(i, end, false)
			}
		}
		if markdown {
			if end == i+1 {
				if text[i] == '\n' {
					line++
				}
			} else {
				line += strings.Count(text[i:end], "\n")
			}
		}
		i = end
	}
	if mask != nil {
		out := mask[:0]
		slices.Sort(result.linkStarts)
		next := 0
		track := positions && (len(references) == 0 || result.hasReferences)
		removed := 0
		code := 0
		for i, char := range mask {
			for next < len(result.linkStarts) && result.linkStarts[next] == i {
				result.linkStarts[next] = len(out)
				next++
			}
			for code < len(codeStarts) && codeStarts[code] <= i {
				if codeStarts[code] == i && char == hidden {
					result.codes[code].at = len(out)
				}
				code++
			}
			if char != omitted {
				if track && i-len(out) != removed {
					removed = i - len(out)
					result.shifts = append(result.shifts, inlineShift{at: len(out), removed: removed})
				}
				out = append(out, char)
			}
		}
		result.text = string(out)
		result.codes = slices.DeleteFunc(result.codes, func(c codeSpan) bool { return c.at < 0 })
	}
	return result
}

func closingTicks(text string, start, ticks int) int {
	for start < len(text) {
		i := strings.IndexByte(text[start:], '`')
		if i < 0 || blankRun.MatchString(text[start:start+i]) {
			return -1
		}
		start += i
		n := sameRun(text, start)
		if n == ticks {
			return start
		}
		start += n
	}
	return -1
}

func sameRun(text string, start int) int {
	i := start + 1
	for i < len(text) && text[i] == text[start] {
		i++
	}
	return i - start
}

func isASCIIPunctuation(c byte) bool {
	return c >= '!' && c <= '/' || c >= ':' && c <= '@' || c >= '[' && c <= '`' || c >= '{' && c <= '~'
}

func escaped(text string, at int) bool {
	start := at
	for start > 0 && text[start-1] == '\\' {
		start--
	}
	return (at-start)%2 != 0
}

func linkSpace(text string, start int) int {
	for start < len(text) && strings.IndexByte(" \t\r\n", text[start]) >= 0 {
		start++
	}
	return start
}

func linkEnd(text string, open, close int, references map[string]struct{}) (int, bool) {
	start := close + 1
	if start < len(text) && text[start] == '(' {
		if end := inlineLinkEnd(text, start); end >= 0 {
			if open > 0 && text[open-1] == '^' && !escaped(text, open-1) && chatAttributionTarget.MatchString(text[start:end]) {
				return -1, false
			}
			return end, false
		}
	}
	if len(references) == 0 {
		return -1, false
	}
	end := start
	if start < len(text) && text[start] == '[' {
		if labelEnd := linkLabelEnd(text, start+1); labelEnd >= 0 {
			if labelEnd > start+1 {
				if _, ok := references[referenceKey(text[start+1:labelEnd])]; ok {
					return labelEnd + 1, true
				}
				return -1, false
			}
			end = labelEnd + 1
		}
	}
	if linkLabelEnd(text, open+1) == close {
		if _, ok := references[referenceKey(text[open+1:close])]; ok {
			return end, true
		}
	}
	return -1, false
}

func referenceKey(label string) string {
	return strings.ToUpper(strings.ToLower(identity(label)))
}

func linkLabelEnd(text string, start int) int {
	for at := start; at < len(text); at++ {
		switch text[at] {
		case '[':
			return -1
		case ']':
			return at
		case '\\':
			if at+1 < len(text) && isASCIIPunctuation(text[at+1]) {
				at++
			}
		}
	}
	return -1
}

func inlineLinkEnd(text string, start int) int {
	at := linkSpace(text, start+1)
	if at < len(text) && text[at] == ')' {
		return at + 1
	}
	end := destinationEnd(text, at)
	if end < 0 {
		return -1
	}
	at = linkSpace(text, end)
	if at != end {
		if title := linkTitleEnd(text, at); title >= 0 {
			at = linkSpace(text, title)
		}
	}
	if at < len(text) && text[at] == ')' {
		return at + 1
	}
	return -1
}

func destinationEnd(text string, start int) int {
	if start >= len(text) {
		return -1
	}
	if text[start] == '<' {
		for at := start + 1; at < len(text); at++ {
			switch text[at] {
			case '<', '\n':
				return -1
			case '>':
				return at + 1
			case '\\':
				if at+1 < len(text) && isASCIIPunctuation(text[at+1]) {
					at++
				}
			}
		}
		return -1
	}
	depth := 0
	at := start
	for ; at < len(text); at++ {
		ch := text[at]
		if ch <= ' ' || ch == ')' && depth == 0 {
			break
		}
		switch ch {
		case '(':
			depth++
		case ')':
			depth--
		case '\\':
			if at+1 < len(text) && isASCIIPunctuation(text[at+1]) {
				at++
			}
		}
	}
	if depth == 0 && at > start {
		return at
	}
	return -1
}

func linkTitleEnd(text string, start int) int {
	if start >= len(text) || strings.IndexByte("\"'(", text[start]) < 0 {
		return -1
	}
	end := text[start]
	if end == '(' {
		end = ')'
	}
	for i := start + 1; i < len(text); i++ {
		if text[i] == end {
			return i + 1
		}
		if text[i] == '\\' && i+1 < len(text) && isASCIIPunctuation(text[i+1]) {
			i++
		}
	}
	return -1
}
