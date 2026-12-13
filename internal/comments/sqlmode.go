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
	return a.kind == sqlEOF || a.symbol(';')
}

func (a sqlAtom) sqlLanguage() bool {
	if a.kind == sqlWord {
		return strings.EqualFold(a.text, "plpgsql") || strings.EqualFold(a.text, "sql")
	}
	return a.text == "plpgsql" || a.text == "sql"
}

type sqlLexer struct {
	source string
	base   int
	offset int
	entry  config.LangEntry
	out    *[]sourceToken
}

func lexSQLComments(source string, lines []string, entry config.LangEntry) []sourceToken {
	var tokens []sourceToken
	scanSQLComments(source, 0, entry, &tokens)
	orderSourceTokens(lines, tokens)
	return tokens
}

func scanSQLComments(source string, base int, entry config.LangEntry, out *[]sourceToken) {
	l := sqlLexer{source: source, base: base, entry: entry, out: out}
	for t := l.top(); t.kind != sqlEOF; t = l.top() {
		body := l.statementBody(t)
		if body.kind == sqlDollar && body.first != body.limit {
			scanSQLComments(source[body.first:body.limit], base+body.first, entry, out)
		}
	}
}

func (l *sqlLexer) next() sqlAtom {
	for l.offset < len(l.source) {
		tail := l.source[l.offset:]
		c := tail[0]
		switch {
		case isSpaceByte(c):
			l.offset++
			continue
		case l.comment(tail):
			continue
		case c == '$':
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
			return l.quoted(tail, false)
		case (c == 'E' || c == 'e') && len(tail) > 1 && tail[1] == '\'':
			l.offset++
			return l.quoted(tail[1:], true)
		case sqlWordStart(c):
			n := 1
			for n < len(tail) && sqlWordByte(tail[n]) {
				n++
			}
			l.offset += n
			return sqlAtom{kind: sqlWord, text: tail[:n]}
		case c >= '0' && c <= '9':
			n := sqlNumericLen(tail)
			l.offset += n
			return sqlAtom{kind: sqlSymbol, text: tail[:n]}
		}
		l.offset++
		return sqlAtom{kind: sqlSymbol, text: tail[:1]}
	}
	return sqlAtom{}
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
			n := strings.IndexAny(tail, "\r\n")
			if n < 0 {
				n = len(tail)
			}
			l.emit(n)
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
	a := l.next()
	if a.symbol('(') || a.symbol('[') {
		for depth := 1; depth > 0; {
			t := l.next()
			switch {
			case t.kind == sqlEOF:
				return t
			case t.symbol('(') || t.symbol('['):
				depth++
			case t.symbol(')') || t.symbol(']'):
				depth--
			}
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
	for !t.statementEnd() {
		t = l.top()
	}
}

func (l *sqlLexer) statementBody(t sqlAtom) sqlAtom {
	if t.keyword("do") {
		return l.routineOptions(l.top(), true)
	}
	if t.keyword("create") {
		t = l.top()
		if t.keyword("or") {
			t = l.top()
			if !t.keyword("replace") {
				l.finish(t)
				return sqlAtom{}
			}
			t = l.top()
		}
		if t.keyword("function") || t.keyword("procedure") {
			for t = l.top(); !t.statementEnd() && !t.symbol('('); t = l.top() {
			}
			return l.routineOptions(l.after(t), false)
		}
	}
	l.finish(t)
	return sqlAtom{}
}

func (l *sqlLexer) routineOptions(t sqlAtom, anonymous bool) sqlAtom {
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
			return sqlAtom{}
		default:
			t = l.top()
		}
	}
	if language.kind == sqlEOF || language.sqlLanguage() {
		return body
	}
	return sqlAtom{}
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

func sqlNumericLen(s string) int {
	i := 1
	for i < len(s) {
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
