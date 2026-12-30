package policy

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

type partKind int

const (
	partLiteral partKind = iota
	partVar
	partSubst
)

type wordPart struct {
	kind   partKind
	text   string
	quoted bool
}

type shWord struct {
	parts []wordPart
}

type shRedirect struct {
	op      string
	target  shWord
	body    string
	literal bool
}

type tokenKind int

const (
	tokWord tokenKind = iota
	tokOp
	tokRedirect
)

type shToken struct {
	kind  tokenKind
	word  shWord
	op    string
	redir shRedirect
}

type shLexer struct {
	src     string
	pos     int
	tokens  []shToken
	pending []int
	failed  bool
}

const shMetaChars = " \t\n;&|()<>"

func lexShell(src string) ([]shToken, bool) {
	lx := &shLexer{src: src}
	for lx.pos < len(lx.src) && !lx.failed {
		lx.next()
	}
	return lx.tokens, !lx.failed
}

func (lx *shLexer) peek(offset int) byte {
	if lx.pos+offset >= len(lx.src) {
		return 0
	}
	return lx.src[lx.pos+offset]
}

func (lx *shLexer) hasPrefix(s string) bool {
	return strings.HasPrefix(lx.src[lx.pos:], s)
}

func (lx *shLexer) emitOp(op string) {
	lx.tokens = append(lx.tokens, shToken{kind: tokOp, op: op})
	lx.pos += len(op)
}

func (lx *shLexer) next() {
	c := lx.src[lx.pos]
	switch {
	case c == ' ' || c == '\t':
		lx.pos++
	case c == '\\' && lx.peek(1) == '\n':
		lx.pos += 2
	case c == '\n':
		lx.emitOp("\n")
		lx.readHeredocs()
	case c == '#' && lx.atWordStart():
		for lx.pos < len(lx.src) && lx.src[lx.pos] != '\n' {
			lx.pos++
		}
	case lx.operator():
	case lx.redirect():
	default:
		lx.tokens = append(lx.tokens, shToken{kind: tokWord, word: lx.word()})
	}
}

func (lx *shLexer) atWordStart() bool {
	return lx.pos == 0 || strings.IndexByte(shMetaChars, lx.src[lx.pos-1]) >= 0
}

func (lx *shLexer) operator() bool {
	for _, op := range [...]string{";;&", ";;", ";&", "&&", "||", "|&"} {
		if lx.hasPrefix(op) {
			lx.emitOp(op)
			return true
		}
	}
	c := lx.src[lx.pos]
	if c == '&' && lx.peek(1) == '>' {
		return false
	}
	if c == ';' || c == '&' || c == '|' || c == '(' || c == ')' {
		lx.emitOp(string(c))
		return true
	}
	return false
}

func (lx *shLexer) redirect() bool {
	start := lx.pos
	i := lx.pos
	for i < len(lx.src) && lx.src[i] >= '0' && lx.src[i] <= '9' {
		i++
	}
	rest := lx.src[i:]
	if i > start && !lx.atWordStart() {
		return false
	}
	op := ""
	for _, candidate := range [...]string{"&>>", "&>", "<<<", "<<-", "<<", "<&", "<>", ">>", ">&", ">|", "<", ">"} {
		if strings.HasPrefix(rest, candidate) {
			op = candidate
			break
		}
	}
	if op == "" || ((op == "<" || op == ">") && strings.HasPrefix(rest[1:], "(")) {
		return false
	}
	lx.pos = i + len(op)
	for lx.pos < len(lx.src) && (lx.src[lx.pos] == ' ' || lx.src[lx.pos] == '\t') {
		lx.pos++
	}
	processSubst := lx.pos < len(lx.src) && (lx.src[lx.pos] == '<' || lx.src[lx.pos] == '>') && lx.peek(1) == '('
	if lx.pos >= len(lx.src) || (strings.IndexByte("\n;&|()<>", lx.src[lx.pos]) >= 0 && !processSubst) {
		lx.failed = true
		return true
	}
	redir := shRedirect{op: op, target: lx.word()}
	if op == "<<" || op == "<<-" {
		redir.literal = redir.target.hasQuoted()
		lx.pending = append(lx.pending, len(lx.tokens))
	}
	lx.tokens = append(lx.tokens, shToken{kind: tokRedirect, redir: redir})
	return true
}

func (lx *shLexer) readHeredocs() {
	for _, idx := range lx.pending {
		redir := &lx.tokens[idx].redir
		delimiter := redir.target.literalText()
		var body strings.Builder
		for lx.pos < len(lx.src) {
			end := strings.IndexByte(lx.src[lx.pos:], '\n')
			line := lx.src[lx.pos:]
			if end >= 0 {
				line = lx.src[lx.pos : lx.pos+end]
				lx.pos += end + 1
			} else {
				lx.pos = len(lx.src)
			}
			probe := line
			if redir.op == "<<-" {
				probe = strings.TrimLeft(line, "\t")
			}
			if probe == delimiter {
				break
			}
			body.WriteString(line)
			body.WriteByte('\n')
		}
		redir.body = body.String()
	}
	lx.pending = nil
}

func (w shWord) hasQuoted() bool {
	for _, p := range w.parts {
		if p.quoted {
			return true
		}
	}
	return false
}

func (w shWord) literalText() string {
	var b strings.Builder
	for _, p := range w.parts {
		if p.kind == partLiteral {
			b.WriteString(p.text)
		}
	}
	return b.String()
}

func (w shWord) plain() (string, bool) {
	if len(w.parts) != 1 || w.parts[0].kind != partLiteral || w.parts[0].quoted {
		return "", false
	}
	return w.parts[0].text, true
}

func (w shWord) literal() (string, bool) {
	if len(w.parts) == 0 {
		return "", false
	}
	var b strings.Builder
	for _, p := range w.parts {
		if p.kind != partLiteral {
			return "", false
		}
		b.WriteString(p.text)
	}
	return b.String(), true
}

func (w shWord) soleExpansion() *wordPart {
	var sole *wordPart
	for i, p := range w.parts {
		switch {
		case p.kind == partLiteral && p.text == "":
		case p.kind == partLiteral || sole != nil:
			return nil
		default:
			sole = &w.parts[i]
		}
	}
	return sole
}

func (w *shWord) add(kind partKind, text string, quoted bool) {
	if kind == partLiteral && text == "" && !quoted {
		return
	}
	if n := len(w.parts); kind == partLiteral && n > 0 && w.parts[n-1].kind == partLiteral && w.parts[n-1].quoted == quoted {
		w.parts[n-1].text += text
		return
	}
	w.parts = append(w.parts, wordPart{kind: kind, text: text, quoted: quoted})
}

func (lx *shLexer) word() shWord {
	var w shWord
	for lx.pos < len(lx.src) && !lx.failed {
		c := lx.src[lx.pos]
		switch {
		case (c == '<' || c == '>') && lx.peek(1) == '(':
			lx.pos++
			w.add(partSubst, lx.balanced('(', ')'), false)
		case strings.IndexByte(shMetaChars, c) >= 0:
			return w
		case c == '\\':
			lx.escape(&w)
		case c == '\'':
			lx.pos++
			w.add(partLiteral, lx.until('\''), true)
		case c == '"':
			lx.pos++
			lx.doubleQuoted(&w)
		case c == '`':
			lx.pos++
			w.add(partSubst, strings.ReplaceAll(lx.until('`'), "\\`", "`"), false)
		case c == '$':
			lx.dollar(&w, false)
		default:
			w.add(partLiteral, lx.src[lx.pos:lx.pos+1], false)
			lx.pos++
		}
	}
	return w
}

func (lx *shLexer) escape(w *shWord) {
	if lx.pos+1 >= len(lx.src) {
		lx.pos++
		return
	}
	if lx.src[lx.pos+1] != '\n' {
		w.add(partLiteral, lx.src[lx.pos+1:lx.pos+2], true)
	}
	lx.pos += 2
}

func (lx *shLexer) until(end byte) string {
	start := lx.pos
	for lx.pos < len(lx.src) {
		if lx.src[lx.pos] == '\\' && end == '`' {
			lx.pos += 2
			continue
		}
		if lx.src[lx.pos] == end {
			text := lx.src[start:lx.pos]
			lx.pos++
			return text
		}
		lx.pos++
	}
	lx.failed = true
	return ""
}

func (lx *shLexer) doubleQuoted(w *shWord) {
	w.add(partLiteral, "", true)
	for lx.pos < len(lx.src) && !lx.failed {
		c := lx.src[lx.pos]
		switch {
		case c == '"':
			lx.pos++
			return
		case c == '\\' && lx.pos+1 < len(lx.src) && strings.IndexByte("$`\"\\\n", lx.src[lx.pos+1]) >= 0:
			if lx.src[lx.pos+1] != '\n' {
				w.add(partLiteral, lx.src[lx.pos+1:lx.pos+2], true)
			}
			lx.pos += 2
		case c == '`':
			lx.pos++
			w.add(partSubst, strings.ReplaceAll(lx.until('`'), "\\`", "`"), true)
		case c == '$':
			lx.dollar(w, true)
		default:
			w.add(partLiteral, lx.src[lx.pos:lx.pos+1], true)
			lx.pos++
		}
	}
	lx.failed = true
}

func (lx *shLexer) dollar(w *shWord, quoted bool) {
	next := lx.peek(1)
	switch {
	case next == '(' && lx.peek(2) == '(':
		lx.pos++
		lx.balanced('(', ')')
		w.add(partVar, "", quoted)
	case next == '(':
		lx.pos++
		w.add(partSubst, lx.balanced('(', ')'), quoted)
	case next == '{':
		lx.pos++
		inner := lx.balanced('{', '}')
		if !isShellName(inner) {
			inner = ""
		}
		w.add(partVar, inner, quoted)
	case next == '\'' && !quoted:
		lx.pos += 2
		w.add(partLiteral, ansiCString(lx.untilUnescapedQuote()), true)
	case next == '"' && !quoted:
		lx.pos++
		w.add(partVar, "", quoted)
	case isNameStart(next):
		end := lx.pos + 1
		for end < len(lx.src) && isNameChar(lx.src[end]) {
			end++
		}
		w.add(partVar, lx.src[lx.pos+1:end], quoted)
		lx.pos = end
	case next != 0 && strings.IndexByte("@*#?$!-0123456789", next) >= 0:
		lx.pos += 2
		w.add(partVar, "", quoted)
	default:
		lx.pos++
		w.add(partLiteral, "$", quoted)
	}
}

func (lx *shLexer) untilUnescapedQuote() string {
	start := lx.pos
	for lx.pos < len(lx.src) {
		switch lx.src[lx.pos] {
		case '\\':
			lx.pos += 2
		case '\'':
			text := lx.src[start:lx.pos]
			lx.pos++
			return text
		default:
			lx.pos++
		}
	}
	lx.failed = true
	return ""
}

func (lx *shLexer) balanced(open, closer byte) string {
	lx.pos++
	start := lx.pos
	depth := 1
	for lx.pos < len(lx.src) {
		c := lx.src[lx.pos]
		switch c {
		case '\\':
			lx.pos += 2
			continue
		case '\'':
			lx.pos++
			lx.until('\'')
			continue
		case '"':
			lx.pos++
			var scratch shWord
			lx.doubleQuoted(&scratch)
			continue
		case '`':
			lx.pos++
			lx.until('`')
			continue
		case open:
			depth++
		case closer:
			depth--
			if depth == 0 {
				text := lx.src[start:lx.pos]
				lx.pos++
				return text
			}
		}
		if lx.failed {
			return ""
		}
		lx.pos++
	}
	lx.failed = true
	return ""
}

var ansiEscapes = map[byte]byte{
	'a': '\a', 'b': '\b', 'e': 0x1b, 'E': 0x1b, 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', 'v': '\v',
	'\\': '\\', '\'': '\'', '"': '"', '?': '?',
}

func ansiCString(raw string) string {
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' || i+1 >= len(raw) {
			if raw[i] == 0 {
				break
			}
			b.WriteByte(raw[i])
			continue
		}
		i++
		c := raw[i]
		if e, ok := ansiEscapes[c]; ok {
			b.WriteByte(e)
			continue
		}
		var n uint64
		switch {
		case c >= '0' && c <= '7':
			var width int
			n, width = ansiDigits(raw[i:], 8, 3)
			i += width - 1
		case c == 'x' && i+1 < len(raw) && raw[i+1] == '{':
			i += 2
			for ; i < len(raw) && isHexDigit(raw[i]); i++ {
				d, _ := strconv.ParseUint(raw[i:i+1], 16, 8)
				n = (n*16 + d) & 0xff
			}
			if i >= len(raw) || raw[i] != '}' {
				i--
			}
		case c == 'x' || c == 'u' || c == 'U':
			var width int
			n, width = ansiDigits(raw[i+1:], 16, map[byte]int{'x': 2, 'u': 4, 'U': 8}[c])
			i += width
			switch {
			case width == 0:
				b.WriteString(raw[i-1 : i+1])
				continue
			case c != 'x' && n != 0:
				b.WriteString(string(utf8.AppendRune(nil, rune(n))))
				continue
			}
		case c == 'c' && i+1 < len(raw):
			i++
			n = uint64(raw[i] & 0x1f)
		default:
			b.WriteByte('\\')
			b.WriteByte(c)
			continue
		}
		if n == 0 {
			break
		}
		b.WriteByte(byte(n))
	}
	return b.String()
}

func isHexDigit(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func ansiDigits(s string, base, limit int) (uint64, int) {
	width := 0
	for width < limit && width < len(s) {
		if _, err := strconv.ParseUint(s[width:width+1], base, 8); err != nil {
			break
		}
		width++
	}
	if width == 0 {
		return 0, 0
	}
	n, _ := strconv.ParseUint(s[:width], base, 32)
	return n, width
}

func isNameStart(c byte) bool {
	return c == '_' || isLetter(c)
}

func isNameChar(c byte) bool {
	return isNameStart(c) || (c >= '0' && c <= '9')
}

func isShellName(s string) bool {
	if s == "" || !isNameStart(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isNameChar(s[i]) {
			return false
		}
	}
	return true
}
