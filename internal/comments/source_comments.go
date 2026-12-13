package comments

import (
	"sort"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
)

type sourceToken struct {
	first, last, row  int
	pythonDoc, joined bool
	decl              string
}

type sourceComment struct {
	start             int
	lines             []commentLine
	block, doc        bool
	pythonDoc, joined bool
	decl, literal     string
	before, after     string
}

type commentLine struct {
	raw, body string
	full      bool
}

func (c sourceComment) end() int { return c.start + len(c.lines) - 1 }

func extractSourceComments(name, source string, lines []string, entry config.LangEntry, matches []sgMatch) ([]sourceComment, []string) {
	var tokens []sourceToken
	if entry.Mode == "ast" {
		tokens = make([]sourceToken, 0, len(matches))
		for _, match := range matches {
			tokens = append(tokens, sourceToken{
				first: match.Range.Bytes.Start, last: match.Range.Bytes.End,
				pythonDoc: match.Rule == "doc", joined: match.Meta.Single.Joined != nil, decl: match.Meta.Single.Decl.Text,
			})
		}
		sort.Slice(tokens, func(i, j int) bool { return tokens[i].first < tokens[j].first })
		row, offset := 0, 0
		for i := range tokens {
			for tokens[i].first > offset+len(lines[row]) {
				offset += len(lines[row]) + 1
				row++
			}
			tokens[i].row = row
		}
	} else {
		tokens = lexComments(name, source, lines, entry)
	}
	if len(tokens) == 0 {
		return nil, lines
	}
	code := append([]string(nil), lines...)
	parts := make([]sourceComment, len(tokens))
	for i := len(tokens) - 1; i >= 0; i-- {
		t := tokens[i]
		raw := source[t.first:t.last]
		column := t.first - strings.LastIndexByte(source[:t.first], '\n') - 1
		var pair [2]string
		doc := t.pythonDoc
		if !doc {
			pair, doc = commentBlock(entry, raw)
		}
		part := sourceComment{
			start: t.row + 1, block: pair[0] != "", doc: doc,
			pythonDoc: t.pythonDoc, joined: t.joined, decl: t.decl, before: code[t.row][:column],
		}
		if t.pythonDoc {
			part.literal = raw
		}
		for row, rest := t.row, raw; ; row++ {
			segment, tail, more := strings.Cut(rest, "\n")
			first := row == t.row
			hi := column + len(segment)
			if !more {
				part.after = code[row][hi:]
			}
			if !t.pythonDoc {
				code[row] = omitComment(code[row], column, hi)
			}
			part.lines = append(part.lines, commentLine{
				raw: strings.TrimSpace(segment), body: commentBody(segment, entry.Markers, pair, first, !more),
			})
			if !more {
				break
			}
			rest = tail
			column = 0
		}
		parts[i] = part
	}

	spans := parts[:0]
	for _, part := range parts {
		for i := range part.lines {
			part.lines[i].full = !hasNonSpace(code[part.start+i-1])
		}
		if len(spans) > 0 && len(part.lines) == 1 && part.fullLineToken() {
			prev := &spans[len(spans)-1]
			if prev.fullLineToken() && prev.end()+1 == part.start {
				prev.lines = append(prev.lines, part.lines[0])
				continue
			}
		}
		spans = append(spans, part)
	}
	return spans, code
}

func (c sourceComment) fullLineToken() bool {
	return !c.block && !c.doc && c.lines[0].full
}

func omitComment(line string, lo, hi int) string {
	prefix, suffix := line[:lo], line[hi:]
	if !hasNonSpace(suffix) {
		return prefix
	}
	if !hasNonSpace(prefix) {
		return suffix
	}
	return prefix + " " + suffix
}

func commentBlock(entry config.LangEntry, raw string) ([2]string, bool) {
	for _, pair := range entry.Block {
		if strings.HasPrefix(raw, pair[0]) {
			return pair, pair == [2]string{"/*", "*/"} && strings.HasPrefix(raw, "/**")
		}
	}
	if strings.HasPrefix(raw, "/*") {
		return [2]string{"/*", "*/"}, false
	}
	if entry.ASTLang == "lua" {
		if tail, ok := strings.CutPrefix(raw, "--["); ok {
			n := len(tail) - len(strings.TrimLeft(tail, "="))
			if n < len(tail) && tail[n] == '[' {
				return [2]string{raw[:n+4], "]" + tail[:n] + "]"}, false
			}
		}
	}
	return [2]string{}, false
}

func commentBody(raw string, markers []string, pair [2]string, first, last bool) string {
	if pair[0] == "" {
		if first {
			for _, marker := range markers {
				if tail, ok := strings.CutPrefix(raw, marker); ok {
					return strings.TrimSpace(tail)
				}
			}
		}
		return strings.TrimSpace(raw)
	}
	if first {
		raw = strings.TrimPrefix(raw, pair[0])
	}
	if last {
		raw = strings.TrimSuffix(raw, pair[1])
	}
	if pair[0] == "/*" {
		if first {
			raw = strings.TrimLeft(raw, "*")
		} else if tail, ok := strings.CutPrefix(strings.TrimSpace(raw), "*"); ok && (tail == "" || isSpaceByte(tail[0])) {
			raw = tail
		}
	}
	return strings.TrimSpace(raw)
}

func lexComments(name, source string, lines []string, entry config.LangEntry) []sourceToken {
	var tokens []sourceToken
	var open sourceToken
	var closeBlock string
	var quote byte
	var heredocs []hereDelimiter
	arithmeticDepth := 0
	shell := shellSourceFile(name, entry)
	yaml := strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml")
	offset := 0
	for row, line := range lines {
		if yaml {
			quote = 0
		}
		start := offset
		offset += len(line) + 1
		if len(heredocs) > 0 {
			if heredocs[0].closes(line) {
				heredocs = heredocs[1:]
			}
			continue
		}
		for col := 0; col < len(line) || col == 0 && closeBlock != ""; {
			if closeBlock != "" {
				n := strings.Index(line[col:], closeBlock)
				if n == -1 {
					break
				}
				col += n + len(closeBlock)
				open.last = start + col
				tokens = append(tokens, open)
				closeBlock = ""
				continue
			}
			if quote != 0 {
				end := quoteEnd(line, col, quote)
				if end == -1 {
					break
				}
				col, quote = end, 0
				continue
			}
			tail := line[col:]
			if arithmeticDepth > 0 {
				switch tail[0] {
				case '(':
					arithmeticDepth++
				case ')':
					arithmeticDepth--
				case '\'', '"', '`':
					quote = tail[0]
					col++
					continue
				}
				col++
				continue
			}
			switch tail[0] {
			case '\'', '"', '`':
				quote = tail[0]
				col++
				continue
			case '\\':
				col += 2
				continue
			case '(':
				if entry.Heredoc && strings.HasPrefix(tail, "((") {
					arithmeticDepth = 2
					col += 2
					continue
				}
			case '<':
				if entry.Heredoc && strings.HasPrefix(tail, "<<") {
					col += 2
					if hd, end := parseHereDelimiter(tail[2:]); hd.tag != "" {
						heredocs = append(heredocs, hd)
						col += end
					}
					continue
				}
			}
			for _, pair := range entry.Block {
				if strings.HasPrefix(tail, pair[0]) {
					open = sourceToken{first: start + col, row: row}
					closeBlock = pair[1]
					col += len(pair[0])
					break
				}
			}
			if closeBlock != "" {
				continue
			}
			found := false
			for _, marker := range entry.Markers {
				if strings.HasPrefix(tail, marker) && validHashPosition(line, col, marker, shell, yaml) {
					tokens = append(tokens, sourceToken{first: start + col, last: start + len(line), row: row})
					found = true
					break
				}
			}
			if found {
				break
			}
			col++
		}
	}
	if closeBlock != "" {
		open.last = len(source)
		if strings.HasSuffix(source, "\n") {
			open.last--
		}
		tokens = append(tokens, open)
	}
	return tokens
}

func validHashPosition(line string, col int, marker string, shell, yaml bool) bool {
	if marker != "#" || col == 0 || !shell && !yaml || isSpaceByte(line[col-1]) {
		return true
	}
	return shell && strings.ContainsRune(";&|()<>", rune(line[col-1]))
}

type hereDelimiter struct {
	tag    string
	indent bool
}

func parseHereDelimiter(text string) (hereDelimiter, int) {
	original := text
	tail, indent := strings.CutPrefix(text, "-")
	tail = trimLeadingSpace(tail)
	if tail == "" || tail[0] == '<' {
		return hereDelimiter{}, 0
	}
	if tail[0] == '\'' || tail[0] == '"' {
		end := quoteEnd(tail, 1, tail[0])
		if end == -1 {
			return hereDelimiter{}, 0
		}
		return hereDelimiter{tail[1 : end-1], indent}, len(original) - len(tail) + end
	}
	n := strings.IndexAny(tail, " \t\r;|&<>()")
	if n == -1 {
		n = len(tail)
	}
	return hereDelimiter{strings.TrimPrefix(tail[:n], `\`), indent}, len(original) - len(tail) + n
}

func (d hereDelimiter) closes(line string) bool {
	line = strings.TrimSuffix(line, "\r")
	if d.indent {
		line = trimLeadingSpace(line)
	}
	return line == d.tag
}

func skipQuote(s string, start int) int {
	if end := quoteEnd(s, start+1, s[start]); end != -1 {
		return end
	}
	return len(s)
}

func quoteEnd(s string, start int, quote byte) int {
	for i := start; i < len(s); i++ {
		if s[i] == '\\' && quote != '\'' {
			i++
		} else if s[i] == quote {
			return i + 1
		}
	}
	return -1
}
