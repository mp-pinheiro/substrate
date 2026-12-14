package comments

import (
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
)

type sourceToken struct {
	first, last, row  int
	pythonDoc, joined bool
	bareString        bool
	covered           bool
	dynamicImport     bool
	inStatement       bool
	luaDoc            bool
	closesNamespace   bool
	namespace         string
	decl              string
	literal           sgOffsets
}

type sourceComment struct {
	start             int
	lines             []commentLine
	block, doc        bool
	bareString        bool
	dynamicImport     bool
	closesNamespace   bool
	namespace         string
	pythonDoc, joined bool
	decl, literal     string
	before, after     string
}

type commentLine struct {
	raw, body string
	full      bool
}

func (c sourceComment) end() int { return c.start + len(c.lines) - 1 }

func orderSourceTokens(lines []string, tokens []sourceToken) []sourceToken {
	sort.Slice(tokens, func(i, j int) bool {
		if tokens[i].first == tokens[j].first {
			return tokens[i].last > tokens[j].last
		}
		return tokens[i].first < tokens[j].first
	})
	row, offset, literalEnd, commentEnd := 0, 0, 0, 0
	ordered := tokens[:0]
	for _, t := range tokens {
		if !t.bareString && !t.pythonDoc {
			if t.first < commentEnd {
				previous := &ordered[len(ordered)-1]
				if previous.first == t.first && previous.last == t.last {
					previous.inStatement = previous.inStatement || t.inStatement
					previous.luaDoc = previous.luaDoc || t.luaDoc
					previous.dynamicImport = previous.dynamicImport || t.dynamicImport
					if t.closesNamespace {
						previous.closesNamespace, previous.namespace = true, t.namespace
					}
				}
				continue
			}
			commentEnd = t.last
		}
		t.covered = t.first < literalEnd
		if t.bareString {
			literalEnd = max(literalEnd, t.last)
		}
		for t.first > offset+len(lines[row]) {
			offset += len(lines[row]) + 1
			row++
		}
		t.row = row
		ordered = append(ordered, t)
	}
	return ordered
}

func extractSourceComments(name, source string, lines []string, entry config.LangEntry, matches []sgMatch, luaDocs bool) ([]sourceComment, []string) {
	var tokens []sourceToken
	if entry.Mode == "ast" {
		tokens = astSourceTokens(lines, entry.ASTLang, matches)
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
		if !t.pythonDoc && !t.bareString {
			pair = commentBlock(entry, raw)
		}
		part := sourceComment{
			start: t.row + 1, block: pair[0] != "" || t.bareString, bareString: t.bareString,
			doc: t.pythonDoc || pair[0] == "/*" && strings.HasPrefix(raw, "/**") && !t.inStatement,
			pythonDoc: t.pythonDoc, joined: t.joined, decl: t.decl, before: code[t.row][:column],
			dynamicImport: t.dynamicImport, closesNamespace: t.closesNamespace, namespace: t.namespace,
		}
		if t.pythonDoc {
			part.literal = raw
		}
		for row, rest := t.row, raw; ; row++ {
			segment, tail, _ := strings.Cut(rest, "\n")
			last := tail == ""
			first := row == t.row
			hi := column + len(segment)
			if last {
				part.after = code[row][hi:]
			}
			if !t.pythonDoc && !t.covered {
				code[row] = omitComment(code[row], column, hi)
			}
			var line commentLine
			if !t.bareString {
				line.raw = strings.TrimSpace(segment)
				line.body = commentBody(segment, entry.Markers, pair, first, last)
			}
			part.lines = append(part.lines, line)
			if last {
				break
			}
			rest = tail
			column = 0
		}
		if t.bareString {
			lead := strings.Count(source[t.first:t.literal.Start], "\n")
			setStringCommentLines(part.lines[lead:], source[t.literal.Start:t.literal.End], isPythonAST(entry.ASTLang), t.joined)
		}
		parts[i] = part
	}
	if luaDocs && strings.EqualFold(entry.ASTLang, "lua") {
		markLuaDocLines(parts, tokens, code)
	}

	spans := parts[:0]
	for _, part := range parts {
		for i := range part.lines {
			part.lines[i].full = !hasNonSpace(code[part.start+i-1])
		}
		if len(spans) > 0 && len(part.lines) == 1 && part.fullLineToken() {
			prev := &spans[len(spans)-1]
			if prev.fullLineToken() && prev.end()+1 == part.start && prev.dynamicImport == part.dynamicImport && prev.doc == part.doc {
				prev.lines = append(prev.lines, part.lines[0])
				continue
			}
		}
		spans = append(spans, part)
	}
	return spans, code
}

func (c sourceComment) fullLineToken() bool {
	return !c.block && !c.pythonDoc && c.lines[0].full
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

func (c sourceComment) starDocBlock() bool {
	return c.block && !c.bareString && strings.HasPrefix(c.lines[0].raw, "/**")
}

func commentBlock(entry config.LangEntry, raw string) [2]string {
	for _, pair := range entry.Block {
		if strings.HasPrefix(raw, pair[0]) {
			return pair
		}
	}
	if strings.HasPrefix(raw, "/*") {
		return [2]string{"/*", "*/"}
	}
	if entry.ASTLang == "lua" {
		return luaCommentBlock(raw)
	}
	return [2]string{}
}

func luaCommentBlock(raw string) [2]string {
	if tail, ok := strings.CutPrefix(raw, "--["); ok {
		n := len(tail) - len(strings.TrimLeft(tail, "="))
		if n < len(tail) && tail[n] == '[' {
			return [2]string{raw[:n+4], "]" + tail[:n] + "]"}
		}
	}
	return [2]string{}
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
	ext := filepath.Ext(name)
	if (ext == ".yml" || ext == ".yaml") && slices.Contains(entry.Markers, "#") {
		return lexYAMLComments(lines)
	}
	if ext == ".sql" || entry.Profile == "sql" {
		return lexSQLComments(source, lines, entry)
	}
	var tokens []sourceToken
	var open sourceToken
	var closeBlock string
	var quote byte
	var quoteEscapes bool
	var template []int
	var heredocs []hereDelimiter
	parenDepth := 0
	shell := shellSourceFile(name, entry)
	zsh := strings.HasPrefix(ext, ".zsh") || entry.Heredoc && zshShebang(lines)
	hcl := ext == ".tf" || ext == ".tfvars" || ext == ".hcl" || entry.Profile == "terraform"
	offset := 0
	for row, line := range lines {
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
				end := scanQuote(line, col, quote, quoteEscapes)
				if end == -1 {
					break
				}
				col, quote = end, 0
				continue
			}
			tail := line[col:]
			if len(template) > 0 {
				var consumed int
				template, consumed = hclTemplateStep(template, tail)
				if consumed != 0 {
					col += consumed
					continue
				}
			}
			if (shell || zsh) && tail[0] == '$' && strings.HasPrefix(tail, "$'") {
				quote, quoteEscapes = '\'', true
				col += 2
				continue
			}
			if parenDepth > 0 {
				switch tail[0] {
				case '(':
					parenDepth++
				case ')':
					parenDepth--
				case '\\':
					col += 2
					continue
				case '\'', '"', '`':
					quote, quoteEscapes = tail[0], tail[0] != '\''
					col++
					continue
				}
				col++
				continue
			}
			switch tail[0] {
			case '\'', '"', '`':
				if hcl && tail[0] == '"' {
					template = append(template, 0)
				} else {
					quote, quoteEscapes = tail[0], tail[0] != '\''
				}
				col++
				continue
			case '\\':
				col += 2
				continue
			case '(':
				switch {
				case (shell || zsh) && entry.Heredoc && strings.HasPrefix(tail, "(("):
					parenDepth = 2
				case zsh && zshGlobGroup(line, col):
					parenDepth = 1
				}
				if parenDepth > 0 {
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
				if strings.HasPrefix(tail, marker) && validHashPosition(line, col, marker, shell || zsh) {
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

func validHashPosition(line string, col int, marker string, shell bool) bool {
	if marker != "#" || col == 0 || !shell || isSpaceByte(line[col-1]) {
		return true
	}
	return shell && strings.ContainsRune(";&|()<>", rune(line[col-1]))
}

func zshShebang(lines []string) bool {
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "#!") {
		return false
	}
	fields := strings.Fields(lines[0][2:])
	if len(fields) == 0 {
		return false
	}
	if filepath.Base(fields[0]) == "zsh" {
		return true
	}
	if filepath.Base(fields[0]) != "env" {
		return false
	}
	for _, field := range fields[1:] {
		if strings.HasPrefix(field, "-") || strings.ContainsRune(field, '=') {
			continue
		}
		return field == "zsh"
	}
	return false
}

func zshGlobGroup(line string, col int) bool {
	tail := line[col:]
	if !strings.HasPrefix(tail, "(#") || len(tail) < 3 {
		return false
	}
	if tail[2] == 'q' {
		return col > 0 && !isSpaceByte(line[col-1]) && !strings.ContainsRune(";&|<>(", rune(line[col-1]))
	}
	const flags = "aiIlbBmMsec"
	group, _, closed := strings.Cut(tail[2:], ")")
	return closed && group != "" && strings.ContainsRune(flags, rune(group[0])) &&
		strings.IndexFunc(group, func(r rune) bool { return !strings.ContainsRune(flags+"0123456789,", r) }) == -1
}

func hclTemplateStep(stack []int, tail string) ([]int, int) {
	i := len(stack) - 1
	if stack[i] != 0 {
		switch tail[0] {
		case '{':
			stack[i]++
		case '}':
			stack[i]--
			if stack[i] == 0 {
				stack = stack[:i]
			}
		default:
			return stack, 0
		}
		return stack, 1
	}
	switch tail[0] {
	case '"':
		return stack[:i], 1
	case '\\':
		return stack, 2
	case '$', '%':
		if len(tail) >= 3 && tail[1] == tail[0] && tail[2] == '{' {
			return stack, 3
		}
		if len(tail) >= 2 && tail[1] == '{' {
			return append(stack, 1), 2
		}
	}
	return stack, 1
}

type yamlNodeState uint8

const (
	yamlNode yamlNodeState = iota
	yamlPlain
	yamlClosed
)

type yamlLexer struct {
	flow                            int
	state                           yamlNodeState
	quote                           byte
	plainMin, blockMin, blockIndent int
	collections                     []int
}

func lexYAMLComments(lines []string) []sourceToken {
	var tokens []sourceToken
	y := yamlLexer{plainMin: -1}
	offset := 0
	for row, line := range lines {
		if col := y.commentColumn(line); col >= 0 {
			tokens = append(tokens, sourceToken{first: offset + col, last: offset + len(line), row: row})
		}
		offset += len(line) + 1
	}
	return tokens
}

func (y *yamlLexer) commentColumn(line string) int {
	bare := strings.TrimLeft(line, " ")
	if bare == "" || bare == "\r" {
		return -1
	}
	indent := len(line) - len(bare)
	if y.blockMin > 0 {
		if indent >= max(y.blockMin, y.blockIndent) {
			if y.blockIndent == 0 {
				y.blockIndent = indent
			}
			return -1
		}
		y.blockMin, y.blockIndent = 0, 0
	}
	plainMin := indent
	parent := 0
	if y.flow == 0 && y.quote == 0 {
		if line := trimLeadingSpace(bare); strings.HasPrefix(line, "#") {
			y.plainMin = -1
			return len(bare) - len(line) + indent
		}
		for len(y.collections) > 0 {
			i := len(y.collections) - 1
			if y.collections[i] < indent {
				parent = y.collections[i]
				break
			}
			y.collections = y.collections[:i]
		}
		y.state = yamlNode
		if y.plainMin >= 0 && indent >= y.plainMin {
			y.state, plainMin = yamlPlain, y.plainMin
		}
	}
	y.plainMin = -1
	col, key := indent, indent
	if indent == 0 && y.flow == 0 && y.quote == 0 && yamlSeparated(line, 3) {
		switch {
		case strings.HasPrefix(line, "---"):
			col, key, y.state = 3, -1, yamlNode
		case strings.HasPrefix(line, "..."):
			col, y.state = 3, yamlClosed
		}
	}
	for col < len(line) {
		if y.quote != 0 {
			end := yamlQuoteEnd(line, col, y.quote)
			if end < 0 {
				return -1
			}
			col, y.quote, y.state = end, 0, yamlClosed
			continue
		}
		c := line[col]
		if isSpaceByte(c) {
			col++
			continue
		}
		if c == '#' && (col == indent || isSpaceByte(line[col-1])) {
			return col
		}
		if key < 0 {
			key = col
		}
		switch c {
		case '\'', '"':
			if y.state == yamlNode {
				y.quote = c
				col++
				continue
			}
		case '[', '{':
			if y.state == yamlNode {
				y.flow++
				col++
				continue
			}
		case ']', '}':
			if y.flow > 0 {
				y.flow--
				y.state = yamlClosed
				col++
				continue
			}
		case ',':
			if y.flow > 0 {
				y.state = yamlNode
				col++
				continue
			}
		case ':':
			if yamlSeparated(line, col+1) || y.flow > 0 && (y.state == yamlClosed || strings.ContainsRune("[]{},", rune(line[col+1]))) {
				if y.flow == 0 {
					parent, plainMin = key, key+1
					y.collections = append(y.collections, parent)
				}
				y.state, key = yamlNode, -1
				col++
				continue
			}
		case '-', '?':
			if y.flow == 0 && y.state == yamlNode && yamlSeparated(line, col+1) {
				parent, plainMin, key = col, col+1, -1
				y.collections = append(y.collections, parent)
				col++
				continue
			}
		case '!', '&':
			if y.state == yamlNode {
				col += yamlPropertyLen(line[col:], y.flow > 0)
				continue
			}
		case '|', '>':
			if y.flow == 0 && y.state == yamlNode {
				if indicator, ok := yamlBlockHeader(line[col+1:]); ok {
					y.blockMin = parent + max(1, indicator)
					if indicator != 0 {
						y.blockIndent = y.blockMin
					}
					y.state = yamlClosed
				}
			}
		}
		if y.state == yamlNode {
			y.state = yamlPlain
		}
		col++
	}
	if y.state == yamlPlain && y.flow == 0 && y.quote == 0 {
		y.plainMin = plainMin
	}
	return -1
}

func yamlSeparated(line string, col int) bool {
	return col >= len(line) || isSpaceByte(line[col])
}

func yamlPropertyLen(text string, flow bool) int {
	if tail, ok := strings.CutPrefix(text, "!<"); ok {
		if i := strings.IndexByte(tail, '>'); i >= 0 {
			return i + 3
		}
	}
	for i := 1; i < len(text); i++ {
		if isSpaceByte(text[i]) || flow && strings.ContainsRune("[]{},", rune(text[i])) {
			return i
		}
	}
	return len(text)
}

func yamlBlockHeader(text string) (int, bool) {
	indent, chomp := 0, false
	for i := range text {
		c := text[i]
		switch {
		case c >= '1' && c <= '9' && indent == 0:
			indent = int(c - '0')
		case (c == '+' || c == '-') && !chomp:
			chomp = true
		case isSpaceByte(c):
			rest := trimLeadingSpace(text[i:])
			return indent, rest == "" || rest[0] == '#'
		default:
			return 0, false
		}
	}
	return indent, true
}

func yamlQuoteEnd(s string, start int, quote byte) int {
	for i := start; i < len(s); i++ {
		if s[i] == '\\' && quote == '"' || s[i] == quote && quote == '\'' && i+1 < len(s) && s[i+1] == quote {
			i++
		} else if s[i] == quote {
			return i + 1
		}
	}
	return -1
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
	return scanQuote(s, start, quote, quote != '\'')
}

func scanQuote(s string, start int, quote byte, escapes bool) int {
	for i := start; i < len(s); i++ {
		if s[i] == '\\' && escapes {
			i++
		} else if s[i] == quote {
			return i + 1
		}
	}
	return -1
}
