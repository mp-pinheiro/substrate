package policy

import (
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

const (
	codeName     = 'n'
	codeString   = 's'
	codeTemplate = 't'
	codeRegex    = 'r'
)

var (
	codeScripts   = wordSet(`node nodejs bun deno`)
	codeHashNotes = wordSet(`python ruby perl php awk`)
	codeSlashRe   = wordSet(`node nodejs bun deno ruby perl awk`)
	codeBeforeRe  = wordSet(`return typeof case in of delete void do else if unless while until and or not when then split grep map`)
	codePerlQuote = wordSet(`s tr y m qr q qq qw`)
	codeHeredocs  = wordSet(`ruby perl php`)
	reCodeSigil   = lazyre.MustCompile(`\{?\$\{?([A-Za-z_][A-Za-z0-9_]*)\}?`)
	reCodeHeredoc = lazyre.MustCompile(`^<<<?[~-]?(["']?)([A-Za-z_][A-Za-z0-9_]*)["']?`)
)

type codeToken struct {
	text string
	kind byte
	span int
}

type codeLexer struct {
	code    string
	lang    string
	pos     int
	heredoc int
	tokens  []codeToken
	stack   []int
}

func scanInlineCode(code, lang string) []codeToken {
	lx := codeLexer{code: code, lang: lang}
	for lx.pos < len(code) && lx.next() {
	}
	return lx.tokens
}

func (lx *codeLexer) add(kind byte, text string) bool {
	lx.tokens = append(lx.tokens, codeToken{kind: kind, text: text})
	return true
}

func (lx *codeLexer) next() bool {
	start := lx.pos
	ch := lx.code[start]
	lx.pos++
	switch {
	case ch == ' ' || ch == '\t' || ch == '\r':
		return true
	case ch == '\\' && lx.sees("\n"):
		lx.pos++
		return true
	case ch == '\n':
		return lx.newline()
	case ch == '<' && lx.sees("<") && codeHeredocs()[lx.lang] && lx.readHeredoc():
		return true
	case lx.comment(ch):
		return lx.pos < len(lx.code)
	case ch == '/' && codeSlashRe()[lx.lang] && lx.expectsValue():
		if end := codeRegexEnd(lx.code, lx.pos); end > 0 {
			lx.pos = end
			return lx.add(codeRegex, "")
		}
	case ch == '\'' || ch == '"' || ch == '`':
		return lx.quoted(ch, "")
	case ch == '$' && lx.lang == "perl" && lx.pos < len(lx.code) && strings.IndexByte("/\"'`#", lx.code[lx.pos]) >= 0:
		lx.pos++
		return lx.add(codeName, "$")
	case ch == '%' && lx.lang == "ruby" && lx.expectsValue() && lx.rubyQuote():
		return true
	case isNameStart(ch):
		for lx.pos < len(lx.code) && isNameChar(lx.code[lx.pos]) {
			lx.pos++
		}
		return lx.name(start, lx.code[start:lx.pos])
	case ch == '(' || ch == '[' || ch == '{':
		lx.stack = append(lx.stack, len(lx.tokens))
	case ch == ')' || ch == ']' || ch == '}':
		return lx.closes(ch)
	}
	return lx.add(ch, "")
}

func (lx *codeLexer) newline() bool {
	lx.pos = max(lx.pos, lx.heredoc)
	lx.heredoc = 0
	if n := len(lx.stack); n > 0 && (lx.lang == "python" || lx.tokens[lx.stack[n-1]].kind != '{') {
		return true
	}
	from := lx.pos
	for lx.pos < len(lx.code) && (lx.code[lx.pos] == ' ' || lx.code[lx.pos] == '\t') {
		lx.pos++
	}
	return lx.add('\n', lx.code[from:lx.pos])
}

func (lx *codeLexer) readHeredoc() bool {
	match := reCodeHeredoc.FindStringSubmatch(lx.code[lx.pos-1:])
	if match == nil {
		return false
	}
	from := lx.heredoc
	if from == 0 {
		end := strings.IndexByte(lx.code[lx.pos:], '\n')
		if end < 0 {
			return false
		}
		from = lx.pos + end + 1
	}
	for line := from; line < len(lx.code); {
		text, _, more := strings.Cut(lx.code[line:], "\n")
		rest, ok := strings.CutPrefix(strings.Trim(text, " \t\r"), match[2])
		if ok && (rest == "" || lx.lang == "php" && strings.IndexByte(";,)]", rest[0]) >= 0) {
			lx.pos += len(match[0]) - 1
			lx.heredoc = line + strings.Index(text, match[2]) + len(match[2])
			quote := byte('"')
			if match[1] == "'" {
				quote = '\''
			}
			return lx.text(quote, "", lx.code[from:line])
		}
		if !more {
			break
		}
		line += len(text) + 1
	}
	return false
}

func (lx *codeLexer) sees(prefix string) bool {
	return strings.HasPrefix(lx.code[lx.pos:], prefix)
}

func (lx *codeLexer) comment(ch byte) bool {
	slashes := codeScripts()[lx.lang] || lx.lang == "php"
	end := "\n"
	switch {
	case ch == '#' && codeHashNotes()[lx.lang]:
	case ch == '/' && lx.sees("/") && slashes:
	case ch == '-' && lx.sees("-") && lx.lang == "lua":
	case ch == '/' && lx.sees("*") && slashes:
		end = "*/"
		lx.pos++
	default:
		return false
	}
	at := strings.Index(lx.code[lx.pos:], end)
	switch {
	case at < 0:
		lx.pos = len(lx.code)
	case end == "\n":
		lx.pos += at
	default:
		lx.pos += at + len(end)
	}
	return true
}

func (lx *codeLexer) expectsValue() bool {
	if len(lx.tokens) == 0 {
		return true
	}
	last := lx.tokens[len(lx.tokens)-1]
	switch last.kind {
	case codeName:
		argument := lx.lang == "ruby" && lx.pos > 1 && lx.code[lx.pos-2] == ' ' && !lx.sees(" ") && !lx.sees("=")
		return argument || codeBeforeRe()[last.text]
	case ')':
		open := len(lx.tokens) - 1 + last.span
		return last.span < 0 && open > 0 && codeConditions()[lx.tokens[open-1].text]
	case codeString, codeTemplate, codeRegex, '`', ']':
		return false
	case '}':
		return lx.lang == "awk"
	}
	return last.kind < '0' || last.kind > '9'
}

func codeRegexEnd(code string, at int) int {
	class := false
	for ; at < len(code); at++ {
		switch code[at] {
		case '\\':
			at++
		case '\n':
			return 0
		case '[':
			class = true
		case ']':
			class = false
		case '/':
			if !class {
				return codeFlagsEnd(code, at+1)
			}
		}
	}
	return 0
}

func codeFlagsEnd(code string, at int) int {
	for at < len(code) && isLetter(code[at]) {
		at++
	}
	return at
}

func (lx *codeLexer) quoted(ch byte, prefix string) bool {
	delimiter := lx.code[lx.pos-1 : lx.pos]
	if lx.lang == "python" && lx.sees(delimiter+delimiter) {
		lx.pos += 2
		delimiter = lx.code[lx.pos-3 : lx.pos]
	}
	from := lx.pos
	end := codeQuoteEnd(lx.code, from, delimiter, ch == '`' && codeScripts()[lx.lang])
	if end < 0 {
		lx.pos = len(lx.code)
		return false
	}
	lx.pos = end + len(delimiter)
	return lx.text(ch, prefix, lx.code[from:end])
}

func codeQuoteEnd(code string, at int, delimiter string, nested bool) int {
	for at < len(code) {
		switch {
		case code[at] == '\\':
			at++
		case strings.HasPrefix(code[at:], delimiter):
			return at
		case nested && strings.HasPrefix(code[at:], "${"):
			if at = codeExpressionEnd(code, at+2); at < 0 {
				return -1
			}
		}
		at++
	}
	return -1
}

func codeExpressionEnd(code string, at int) int {
	for depth := 1; at < len(code); at++ {
		switch code[at] {
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				return at
			}
		case '\'', '"', '`':
			if at = codeQuoteEnd(code, at+1, code[at:at+1], code[at] == '`'); at < 0 {
				return -1
			}
		case '/':
			before := strings.TrimRight(code[max(0, at-8):at], " \t")
			if end := codeRegexEnd(code, at+1); end > 0 && before != "" && strings.IndexByte("(,=:[!&|?{;", before[len(before)-1]) >= 0 {
				at = end - 1
			}
		}
	}
	return -1
}

func (lx *codeLexer) text(ch byte, prefix, value string) bool {
	if strings.Contains(value, `\`) && !strings.ContainsAny(prefix, "rR") {
		value = ansiCString(value)
	}
	interpolates := false
	switch lx.lang {
	case "python":
		interpolates = strings.ContainsAny(prefix, "fF") && strings.Contains(value, "{")
	case "ruby":
		if ch == '`' {
			return lx.add(ch, value)
		}
		interpolates = ch == '"' && strings.Contains(value, "#{")
	case "perl", "php":
		if ch == '`' {
			return lx.add(ch, value)
		}
		if ch == '"' && strings.Contains(value, "$") {
			value, interpolates = reCodeSigil.ReplaceAllString(value, "{$1}"), true
		}
	default:
		interpolates = ch == '`' && strings.Contains(value, "${")
	}
	if interpolates {
		return lx.add(codeTemplate, value)
	}
	return lx.add(codeString, value)
}

func (lx *codeLexer) name(start int, word string) bool {
	next := byte(0)
	if lx.pos < len(lx.code) {
		next = lx.code[lx.pos]
	}
	switch {
	case lx.lang == "python" && (next == '\'' || next == '"') && len(word) < 3 && strings.Trim(word, "bBfFrRuU") == "":
		lx.pos++
		return lx.quoted(next, word)
	case lx.lang == "perl" && codePerlQuote()[word] && strings.IndexByte("/#{([<|!~%:@^\"'", next) >= 0 &&
		(start == 0 || strings.IndexByte("$@%&>", lx.code[start-1]) < 0) && lx.perlQuote(word):
		return true
	}
	return lx.add(codeName, word)
}

func codeDelimited(code string, at int) (string, int) {
	open, depth := code[at], 1
	closer := open
	if i := strings.IndexByte("([{<", open); i >= 0 {
		closer = ")]}>"[i]
	}
	for i := at + 1; i < len(code); i++ {
		switch code[i] {
		case '\\':
			i++
		case closer:
			if depth--; depth == 0 {
				return code[at+1 : i], i
			}
		case open:
			depth++
		}
	}
	return "", -1
}

func (lx *codeLexer) perlQuote(word string) bool {
	value, end := codeDelimited(lx.code, lx.pos)
	if end < 0 {
		return false
	}
	if word == "s" || word == "tr" || word == "y" {
		second := end
		if lx.code[lx.pos] != lx.code[end] {
			for second = end + 1; second < len(lx.code) && strings.IndexByte(" \t\r\n", lx.code[second]) >= 0; second++ {
			}
		}
		if second >= len(lx.code) {
			return false
		}
		if _, end = codeDelimited(lx.code, second); end < 0 {
			return false
		}
	}
	lx.pos = end + 1
	switch word {
	case "q", "qw":
		return lx.text('\'', "", value)
	case "qq":
		return lx.text('"', "", value)
	}
	lx.pos = codeFlagsEnd(lx.code, lx.pos)
	return lx.add(codeRegex, "")
}

func (lx *codeLexer) rubyQuote() bool {
	at := lx.pos
	kind := byte('Q')
	if at < len(lx.code) && strings.IndexByte("rqQwWiI", lx.code[at]) >= 0 {
		kind = lx.code[at]
		at++
	}
	if at >= len(lx.code) || strings.IndexByte("([{<|!/", lx.code[at]) < 0 {
		return false
	}
	value, end := codeDelimited(lx.code, at)
	if end < 0 {
		return false
	}
	lx.pos = end + 1
	switch kind {
	case 'r':
		lx.pos = codeFlagsEnd(lx.code, lx.pos)
		return lx.add(codeRegex, "")
	case 'Q':
		return lx.text('"', "", value)
	}
	return lx.text('\'', "", value)
}

func (lx *codeLexer) closes(ch byte) bool {
	if n := len(lx.stack); n > 0 {
		open := lx.stack[n-1]
		lx.stack = lx.stack[:n-1]
		if strings.IndexByte("([{", lx.tokens[open].kind) == strings.IndexByte(")]}", ch) {
			lx.tokens[open].span = len(lx.tokens) - open
			lx.tokens = append(lx.tokens, codeToken{kind: ch, span: open - len(lx.tokens)})
			return true
		}
	}
	return lx.add(ch, "")
}
