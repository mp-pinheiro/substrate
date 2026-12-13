package prose

import (
	"regexp"
	"slices"
	"strings"
)

const (
	hidden  = '\x00'
	omitted = '\x01'
)

type textRange struct{ start, end int }

type inlineScan struct {
	text              string
	markerLines       []int
	linkStarts        []int
	multilineComments []textRange
}

var (
	autolink = regexp.MustCompile(`^<(?:[A-Za-z][A-Za-z0-9+.-]{1,31}:[^\x00-\x20<>]*|[a-zA-Z0-9.!#$%&'*+/=?^_\x60{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9.-]*[a-zA-Z0-9])?)>`)
	htmlTag  = regexp.MustCompile(`^(?:</[A-Za-z][A-Za-z0-9-]*[ \t\r\n]*>|<[A-Za-z][A-Za-z0-9-]*(?:[ \t\r\n]+[A-Za-z_:][\w.:-]*(?:[ \t\r\n]*=[ \t\r\n]*(?:"[^"]*"|'[^']*'|[^ \t\r\n"'=<>\x60]+))?)*[ \t\r\n]*/?>)`)
	blankRun = regexp.MustCompile(`\n[ \t\r]*\n`)
)

func stripInline(text string, markdown bool) inlineScan {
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
				if close := linkSuffixEnd(text, end); close > end {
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
			if strings.HasPrefix(rest, "<!--") {
				body := i + len("<!--")
				close := strings.Index(text[body:], "-->")
				if close < 0 {
					result.multilineComments = append(result.multilineComments, textRange{i, len(text) + 1})
					end = len(text)
				} else {
					end = body + close + len("-->")
					comment := text[body : body+close]
					if strings.ContainsRune(comment, '\n') {
						result.multilineComments = append(result.multilineComments, textRange{i, end})
					} else if strings.TrimSpace(comment) == "gate:allow-prose" {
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
		for i, char := range mask {
			for next < len(result.linkStarts) && result.linkStarts[next] == i {
				result.linkStarts[next] = len(out)
				next++
			}
			if char != omitted {
				out = append(out, char)
			}
		}
		result.text = string(out)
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

func linkSuffixEnd(text string, start int) int {
	if start >= len(text) {
		return -1
	}
	switch text[start] {
	case '(':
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
	case '[':
		for at := start + 1; at < len(text); at++ {
			switch text[at] {
			case '[':
				return -1
			case ']':
				return at + 1
			case '\\':
				if at+1 < len(text) && isASCIIPunctuation(text[at+1]) {
					at++
				}
			}
		}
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
