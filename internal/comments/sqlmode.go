package comments

import (
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
)

type sqlAtomKind uint8

const (
	sqlEOF sqlAtomKind = iota
	sqlWord
	sqlQuoted
	sqlDollar
	sqlSymbol
	sqlBoundary
)

type sqlAtom struct {
	kind         sqlAtomKind
	text         string
	first, limit int
}

func (a sqlAtom) keyword(word string) bool {
	return a.kind == sqlWord && strings.EqualFold(a.text, word)
}

func (a sqlAtom) symbol(symbol byte) bool {
	return a.kind == sqlSymbol && len(a.text) == 1 && a.text[0] == symbol
}

func (a sqlAtom) statementEnd() bool {
	return a.kind == sqlEOF || a.kind == sqlBoundary
}

func (a sqlAtom) nonSQLImplementation() bool {
	name := a.text
	if a.kind == sqlWord {
		name = strings.ToLower(name)
	}
	switch name {
	case "c", "internal", "plpython3u", "plpython2u", "plpythonu", "plperl", "plperlu", "pltcl", "pltclu",
		"plv8", "pllua", "plluau", "plsh", "plr", "java", "javau", "pljava", "plrust", "plrustu":
		return true
	default:
		return false
	}
}

type sqlLexer struct {
	source    string
	base      int
	offset    int
	delimiter string
	mysql     bool
	started   bool
	entry     config.LangEntry
	out       *[]sourceToken
}

func lexSQLComments(source string, lines []string, entry config.LangEntry) []sourceToken {
	var tokens []sourceToken
	scanSQLComments(source, 0, entry, &tokens)
	return orderSourceTokens(lines, tokens)
}

func scanSQLComments(source string, base int, entry config.LangEntry, out *[]sourceToken) {
	l := sqlLexer{source: source, base: base, entry: entry, out: out}
	for t := l.top(); t.kind != sqlEOF; t = l.top() {
		l.scanStatement(t)
	}
}

func (l *sqlLexer) scanDollar(a sqlAtom) {
	if a.kind == sqlDollar && a.first != a.limit {
		scanSQLComments(l.source[a.first:a.limit], l.base+a.first, l.entry, l.out)
	}
}

func (l *sqlLexer) next() sqlAtom {
	for l.offset < len(l.source) {
		tail := l.source[l.offset:]
		c := tail[0]
		if isSpaceByte(c) {
			l.offset++
			continue
		}
		if l.comment(tail) {
			continue
		}
		if l.base == 0 {
			if handled, boundary := l.clientCommand(tail); handled {
				if boundary {
					l.started = false
					return sqlAtom{kind: sqlBoundary}
				}
				continue
			}
		}
		if n := l.delimiterLen(tail); n != 0 {
			l.offset += n
			l.started = false
			return sqlAtom{kind: sqlBoundary}
		}
		l.started = true
		switch {
		case c == '$' && !l.mysql:
			if delimiter := sqlDollarTag(tail); delimiter != "" {
				first := l.offset + len(delimiter)
				end := strings.Index(l.source[first:], delimiter)
				if end < 0 {
					l.offset = len(l.source)
					return sqlAtom{kind: sqlDollar, text: l.source[first:], first: first, limit: l.offset}
				}
				limit := first + end
				l.offset = limit + len(delimiter)
				return sqlAtom{kind: sqlDollar, text: l.source[first:limit], first: first, limit: limit}
			}
		case c == '\'' || c == '"' || c == '`':
			return l.quoted(tail, l.mysql && c != '`')
		case (c == 'E' || c == 'e') && len(tail) > 1 && tail[1] == '\'':
			l.offset++
			return l.quoted(tail[1:], true)
		case sqlWordStart(c):
			n := 1
			for n < len(tail) && sqlWordByte(tail[n]) && !l.customDelimiter(tail[n:]) {
				n++
			}
			l.offset += n
			return sqlAtom{kind: sqlWord, text: tail[:n]}
		case c >= '0' && c <= '9':
			n := sqlNumericLen(tail, l.delimiter)
			l.offset += n
			return sqlAtom{kind: sqlSymbol, text: tail[:n]}
		}
		l.offset++
		return sqlAtom{kind: sqlSymbol, text: tail[:1]}
	}
	return sqlAtom{}
}

func (l *sqlLexer) delimiterLen(tail string) int {
	if l.customDelimiter(tail) {
		return len(l.delimiter)
	}
	if l.delimiter == "" && tail[0] == ';' {
		return 1
	}
	return 0
}

func (l *sqlLexer) customDelimiter(tail string) bool {
	return l.delimiter != "" && strings.HasPrefix(tail, l.delimiter)
}

func (l *sqlLexer) clientCommand(tail string) (handled, boundary bool) {
	if tail[0] == '\\' {
		line := sqlLine(tail)
		if l.mysql && !l.started && len(line) > 2 && line[1] == 'd' && isSpaceByte(line[2]) && l.setDelimiter(line[2:]) {
			l.offset += len(line)
			return true, true
		}
		n, resets := psqlCommand(line)
		l.offset += n
		return true, resets
	}
	const command = "delimiter"
	if l.started || len(tail) <= len(command) || (tail[0] != 'd' && tail[0] != 'D') ||
		!isSpaceByte(tail[len(command)]) || !strings.EqualFold(tail[:len(command)], command) {
		return false, false
	}
	lineStart := strings.LastIndexByte(l.source[:l.offset], '\n') + 1
	if hasNonSpace(l.source[lineStart:l.offset]) {
		return false, false
	}
	line := sqlLine(tail)
	if !l.setDelimiter(line[len(command):]) {
		return false, false
	}
	l.offset += len(line)
	return true, true
}

func (l *sqlLexer) setDelimiter(args string) bool {
	delimiter := trimLeadingSpace(args)
	if delimiter == "" {
		return false
	}
	switch delimiter[0] {
	case '\'', '"', '`':
		quote := delimiter[:1]
		end := scanQuote(delimiter, 1, quote[0], true)
		if end < 0 {
			return false
		}
		delimiter = delimiter[1 : end-1]
		if strings.ContainsRune(delimiter, '\\') {
			delimiter = strings.ReplaceAll(delimiter, `\`+quote, quote)
		}
	default:
		if i := strings.IndexAny(delimiter, " \t"); i >= 0 {
			delimiter = delimiter[:i]
		}
	}
	if delimiter == "" {
		return false
	}
	if delimiter == ";" {
		delimiter = ""
	}
	l.delimiter, l.mysql = delimiter, true
	return true
}

func psqlCommand(line string) (int, bool) {
	reset := false
	for i := 0; i < len(line); {
		switch c := line[i]; c {
		case '\\':
			if i+1 < len(line) && line[i+1] == '\\' {
				return i + 2, reset
			}
			start := i + 1
			i = start
			for i < len(line) && !isSpaceByte(line[i]) && !strings.ContainsRune("\\'\"`(", rune(line[i])) {
				i++
			}
			switch line[start:i] {
			case "g", "G", "gx", "gset", "gexec", "watch", "r":
				reset = true
			}
		case '\'', '"', '`':
			end := scanQuote(line, i+1, c, c == '\'')
			if end < 0 {
				return len(line), reset
			}
			i = end
		default:
			i++
		}
	}
	return len(line), reset
}

func sqlLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}

func (l *sqlLexer) comment(tail string) bool {
	for _, pair := range l.entry.Block {
		if pair[0] == "" || pair[1] == "" || !strings.HasPrefix(tail, pair[0]) {
			continue
		}
		n := len(tail)
		if pair == [2]string{"/*", "*/"} {
			n = sqlBlockLen(tail)
		} else if i := strings.Index(tail[len(pair[0]):], pair[1]); i >= 0 {
			n = len(pair[0]) + i + len(pair[1])
		}
		l.emit(n)
		return true
	}
	for _, marker := range l.entry.Markers {
		if marker != "" && strings.HasPrefix(tail, marker) {
			l.emit(len(sqlLine(tail)))
			return true
		}
	}
	return false
}

func (l *sqlLexer) emit(size int) {
	start := l.base + l.offset
	*l.out = append(*l.out, sourceToken{first: start, last: start + size})
	l.offset += size
}

func (l *sqlLexer) quoted(tail string, escapes bool) sqlAtom {
	quote := tail[0]
	for i := 1; i < len(tail); i++ {
		switch {
		case escapes && tail[i] == '\\':
			i++
		case tail[i] == quote:
			if i+1 < len(tail) && tail[i+1] == quote {
				i++
				continue
			}
			l.offset += i + 1
			return sqlAtom{kind: sqlQuoted, text: tail[1:i]}
		}
	}
	l.offset += len(tail)
	return sqlAtom{kind: sqlQuoted, text: tail[1:]}
}

func (l *sqlLexer) top() sqlAtom {
	return l.group(false)
}

func (l *sqlLexer) group(codeOperand bool) sqlAtom {
	a := l.next()
	if a.symbol('(') || a.symbol('[') {
		before, previous := sqlAtom{}, a
		executingDepth := 0
		if codeOperand && a.symbol('(') {
			executingDepth = 1
		}
		for depth := 1; depth > 0; {
			t := l.next()
			switch {
			case t.statementEnd():
				return t
			case t.symbol('(') || t.symbol('['):
				depth++
			case t.symbol(')') || t.symbol(']'):
				if executingDepth == depth {
					executingDepth = 0
				}
				depth--
			case t.keyword("immediate") && previous.keyword("execute") && before.symbol('('):
				executingDepth = depth
			case t.keyword("using") && executingDepth == depth:
				executingDepth = 0
			case t.kind == sqlDollar && (executingDepth == depth || previous.keyword("execute") && before.symbol('(')):
				l.scanDollar(t)
			}
			before, previous = previous, t
		}
	}
	return a
}

func (l *sqlLexer) after(a sqlAtom) sqlAtom {
	if a.statementEnd() {
		return a
	}
	return l.top()
}

func (l *sqlLexer) finish(t sqlAtom) {
	var context sqlValueContext
	for !t.statementEnd() {
		if t.kind == sqlDollar && (context.executing || !context.expectsValue()) {
			l.scanDollar(t)
		}
		context.see(t)
		t = l.group(context.codeOperand())
	}
}

type sqlValueContext struct {
	previous, before sqlAtom
	list             bool
	comment, setting bool
	executing        bool
}

func (c *sqlValueContext) codeOperand() bool {
	p := c.previous
	return c.executing && (p.keyword("execute") || p.keyword("immediate") || p.symbol('|'))
}

func (c *sqlValueContext) expectsValue() bool {
	if c.list {
		return true
	}
	p := c.previous
	switch p.kind {
	case sqlSymbol:
		if len(p.text) != 1 {
			return false
		}
		return strings.ContainsRune("=<>+-*/%&|^~!", rune(p.text[0]))
	case sqlWord:
		switch strings.ToLower(p.text) {
		case "return", "default", "where", "having", "and", "or", "not", "like", "ilike", "rlike", "between",
			"escape", "limit", "offset", "when", "if", "elsif", "elseif", "while", "until", "case":
			return true
		case "next":
			return c.before.keyword("return")
		case "is":
			return c.comment
		case "to":
			return c.setting || c.before.keyword("similar")
		case "by":
			return c.before.keyword("order") || c.before.keyword("group") || c.before.keyword("partition")
		case "from":
			return c.before.keyword("distinct")
		}
	}
	return false
}

func (c *sqlValueContext) see(t sqlAtom) {
	p := c.previous
	if p.kind == sqlEOF || p.symbol(';') || p.keyword("begin") || p.keyword("atomic") ||
		p.keyword("then") || p.keyword("else") || p.keyword("query") && c.before.keyword("return") {
		c.comment = t.keyword("comment")
		c.setting = t.keyword("set")
		c.executing = c.executing || t.keyword("execute")
		if t.keyword("raise") || t.keyword("assert") {
			c.list = true
		}
	}
	switch {
	case t.keyword("select"), t.keyword("perform"), t.keyword("values"), t.keyword("returning"):
		c.list = true
	case t.keyword("from"), t.keyword("into"), t.keyword("where"), t.keyword("having"), t.keyword("group"),
		t.keyword("order"), t.keyword("qualify"), t.keyword("union"), t.symbol(';'):
		c.list = false
	}
	switch {
	case t.keyword("using") && c.executing:
		c.list = true
		c.executing = false
	case t.symbol(';'):
		c.executing = false
	}
	c.before, c.previous = c.previous, t
}

func (l *sqlLexer) scanStatement(t sqlAtom) {
	if t.keyword("do") {
		l.routineOptions(l.top(), true)
		return
	}
	if t.keyword("create") {
		t = l.top()
		if t.keyword("or") {
			t = l.top()
			if !t.keyword("replace") {
				l.finish(t)
				return
			}
			t = l.top()
		}
		if t.keyword("function") || t.keyword("procedure") {
			for t = l.top(); !t.statementEnd() && !t.symbol('('); t = l.top() {
			}
			l.routineOptions(l.after(t), false)
			return
		}
	}
	l.finish(t)
}

func (l *sqlLexer) routineOptions(t sqlAtom, anonymous bool) {
	var body, language sqlAtom
	for !t.statementEnd() {
		switch {
		case t.keyword("language"):
			language = l.top()
			t = l.after(language)
		case anonymous && t.kind == sqlDollar:
			body = t
			t = l.top()
		case !anonymous && t.keyword("as"):
			body = l.top()
			t = l.after(body)
			if t.symbol(',') {
				body = sqlAtom{}
				t = l.after(l.top())
			}
		case !anonymous && t.keyword("set"):
			t = l.skipSetting()
		case !anonymous && (t.keyword("reset") || t.keyword("support") || t.keyword("returns")):
			name := l.top()
			if t.keyword("returns") && (name.keyword("setof") || name.keyword("table")) {
				name = l.top()
			}
			t = l.afterName(name)
		case !anonymous && t.keyword("transform"):
			t = l.top()
			for t.keyword("for") {
				t = l.afterName(l.after(l.top()))
				if !t.symbol(',') {
					break
				}
				t = l.top()
			}
		case !anonymous && (t.keyword("return") || t.keyword("begin")):
			l.finish(t)
			return
		default:
			l.scanDollar(t)
			t = l.top()
		}
	}
	if !language.nonSQLImplementation() {
		l.scanDollar(body)
	}
}

func (l *sqlLexer) afterName(t sqlAtom) sqlAtom {
	for t = l.after(t); t.symbol('.'); t = l.after(l.top()) {
	}
	return t
}

func (l *sqlLexer) skipSetting() sqlAtom {
	name := l.top()
	t := l.afterName(name)
	switch {
	case t.keyword("from"):
		return l.after(l.top())
	case t.keyword("to") || t.symbol('='):
		for {
			t = l.top()
			if t.symbol('+') || t.symbol('-') {
				t = l.top()
			}
			t = l.after(t)
			if !t.symbol(',') {
				return t
			}
		}
	case name.keyword("time") && t.keyword("zone"), name.keyword("session") && t.keyword("authorization"):
		return l.after(l.top())
	case name.keyword("catalog"), name.keyword("schema"), name.keyword("role"):
		return l.after(t)
	case name.keyword("names") && (t.kind == sqlQuoted || t.kind == sqlDollar || t.keyword("default")):
		return l.top()
	default:
		return t
	}
}

func sqlDollarTag(s string) string {
	if len(s) < 2 {
		return ""
	}
	if s[1] == '$' {
		return s[:2]
	}
	if !sqlWordStart(s[1]) {
		return ""
	}
	for i := 2; i < len(s); i++ {
		if s[i] == '$' {
			return s[:i+1]
		}
		if !sqlWordByte(s[i]) {
			break
		}
	}
	return ""
}

func sqlWordByte(c byte) bool {
	return sqlWordStart(c) || c >= '0' && c <= '9' || c == '$'
}

func sqlWordStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c >= 0x80
}

func sqlNumericLen(s, delimiter string) int {
	i := 1
	for i < len(s) {
		if delimiter != "" && strings.HasPrefix(s[i:], delimiter) {
			break
		}
		c := s[i]
		if sqlWordByte(c) || c == '.' || (c == '+' || c == '-') && (s[i-1] == 'e' || s[i-1] == 'E') {
			i++
			continue
		}
		break
	}
	return i
}

func sqlBlockLen(s string) int {
	depth := 1
	for i := 2; i+1 < len(s); {
		switch s[i : i+2] {
		case "/*":
			depth++
		case "*/":
			depth--
			if depth == 0 {
				return i + 2
			}
		default:
			i++
			continue
		}
		i += 2
	}
	return len(s)
}
