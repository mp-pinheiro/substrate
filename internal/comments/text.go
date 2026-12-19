package comments

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

func isSpaceByte(b byte) bool {
	switch b {
	case ' ', '\t', '\n', '\v', '\f', '\r':
		return true
	}
	return false
}

func trimLeadingSpace(s string) string {
	i := 0
	for i < len(s) && isSpaceByte(s[i]) {
		i++
	}
	return s[i:]
}

func hasNonSpace(s string) bool {
	for i := range s {
		if !isSpaceByte(s[i]) {
			return true
		}
	}
	return false
}
func hasAlnum(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func normalizeCommentText(text string) string {
	text = strings.TrimSpace(text)
	space := false
	for _, ch := range text {
		if !unicode.IsSpace(ch) {
			space = false
			continue
		}
		if ch != ' ' || space {
			return strings.Join(strings.Fields(text), " ")
		}
		space = true
	}
	return text
}

func scriptMetadataEnd(lines []string) (int, []int) {
	var body strings.Builder
	for i, line := range lines[1:] {
		line = strings.TrimSuffix(line, "\r")
		if line == "# ///" {
			text := body.String()
			p := scriptTOML(text)
			trivia := scriptTrivia{size: len(text)}
			if i == 0 || !p.script(&trivia) {
				return 0, nil
			}
			row, from := 1, 0
			for i, offset := range trivia.comments {
				row += strings.Count(text[from:offset], "\n")
				from = offset
				trivia.comments[i] = row
			}
			return i + 1, trivia.comments
		}
		if line != "#" {
			content, ok := strings.CutPrefix(line, "# ")
			if !ok || strings.HasPrefix(content, "/// ") {
				return 0, nil
			}
			body.WriteString(content)
		}
		body.WriteByte('\n')
	}
	return 0, nil
}

type scriptTOML string

const tomlDigits = `[0-9](?:_?[0-9])*`
const tomlDecimal = `(?:0|[1-9](?:_?[0-9])*)`

var tomlAtom = lazyre.MustCompile(`^(?:true|false|[-+]?(?:inf|nan|` + tomlDecimal + `(?:\.` + tomlDigits + `)?(?:[eE][-+]?` + tomlDigits + `)?)` +
	`|0x[0-9a-fA-F](?:_?[0-9a-fA-F])*|0o[0-7](?:_?[0-7])*|0b[01](?:_?[01])*` +
	`|[0-9]{4}-[0-9]{2}-[0-9]{2}(?:[Tt ][0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]+)?(?:[Zz]|[-+][0-9]{2}:[0-9]{2})?)?` +
	`|[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]+)?)$`)

func tomlUnicodeEscape(hex string) bool {
	value, err := strconv.ParseUint(hex, 16, 32)
	return err == nil && utf8.ValidRune(rune(value))
}

type scriptTrivia struct {
	size     int
	comments []int
}

func (p *scriptTOML) script(trivia *scriptTrivia) bool {
	inTool := false
	var seenDependencies, seenVersion bool
	for p.layout(trivia); *p != ""; p.layout(trivia) {
		if p.take("[") {
			array := p.take("[")
			key := p.key()
			if !key.valid || key.root != "tool" || !p.take("]") || array && !p.take("]") {
				return false
			}
			inTool = true
		} else {
			key := p.key()
			if !key.valid || !p.take("=") {
				return false
			}
			p.space()
			switch {
			case inTool || key.root == "tool" && key.dotted:
				if !p.value(0, trivia) {
					return false
				}
			case key.root == "dependencies" && !key.dotted:
				if seenDependencies || !p.take("[") || !p.array(true, 0, trivia) {
					return false
				}
				seenDependencies = true
			case key.root == "requires-python" && !key.dotted:
				if seenVersion || !p.quoted(true) {
					return false
				}
				seenVersion = true
			case key.root == "tool":
				if !strings.HasPrefix(string(*p), "{") || !p.value(0, trivia) {
					return false
				}
			default:
				return false
			}
		}
		p.space()
		if *p != "" && (*p)[0] != '\n' && (*p)[0] != '#' {
			return false
		}
	}
	return true
}

func pByte(p *scriptTOML) byte { return (*p)[0] }

func (p *scriptTOML) space() {
	*p = scriptTOML(strings.TrimLeft(string(*p), " \t"))
}

func (p *scriptTOML) layout(trivia *scriptTrivia) {
	for {
		p.space()
		if *p == "" {
			return
		}
		switch pByte(p) {
		case '\n':
			*p = (*p)[1:]
		case '#':
			comment, rest, _ := strings.Cut(string(*p), "\n")
			if hasNonSpace(comment[1:]) {
				trivia.comments = append(trivia.comments, trivia.size-len(*p))
			}
			*p = scriptTOML(rest)
		default:
			return
		}
	}
}

func (p *scriptTOML) take(token string) bool {
	p.space()
	if tail, ok := strings.CutPrefix(string(*p), token); ok {
		*p = scriptTOML(tail)
		return true
	}
	return false
}

type scriptKey struct {
	root          string
	dotted, valid bool
}

func (p *scriptTOML) key() scriptKey {
	var key scriptKey
	for {
		p.space()
		old := *p
		if *p != "" && (pByte(p) == '"' || pByte(p) == '\'') {
			if !p.quoted(false) {
				return scriptKey{}
			}
		} else {
			for *p != "" && (isWordByte(pByte(p)) || pByte(p) == '-') {
				*p = (*p)[1:]
			}
		}
		if old == *p {
			return scriptKey{}
		}
		if !key.dotted {
			key.root = strings.Trim(string(old[:len(old)-len(*p)]), "'\"")
		}
		if !p.take(".") {
			key.valid = true
			return key
		}
		key.dotted = true
	}
}

func (p *scriptTOML) quoted(multiline bool) bool {
	if *p == "" || pByte(p) != '"' && pByte(p) != '\'' {
		return false
	}
	q := pByte(p)
	n := 1
	if multiline && len(*p) >= 3 && (*p)[1] == q && (*p)[2] == q {
		n = 3
	}
	delim := (*p)[:n]
	s := (*p)[n:]
	for i := 0; i < len(s); i++ {
		if strings.HasPrefix(string(s[i:]), string(delim)) {
			i += n
			if n == 3 {
				for extra := 0; extra < 2 && i < len(s) && s[i] == q; extra++ {
					i++
				}
			}
			*p = s[i:]
			return true
		}
		switch s[i] {
		case '\\':
			if q != '"' {
				continue
			}
			i++
			if i == len(s) {
				return false
			}
			if n == 3 && (s[i] == '\n' || s[i] == ' ' || s[i] == '\t') {
				tail := strings.TrimLeft(string(s[i:]), " \t")
				if !strings.HasPrefix(tail, "\n") {
					return false
				}
				i = len(s) - len(strings.TrimLeft(tail, " \t\n")) - 1
			} else if s[i] == 'u' || s[i] == 'U' {
				digits := 4
				if s[i] == 'U' {
					digits = 8
				}
				if len(s)-i-1 < digits || !tomlUnicodeEscape(string(s[i+1:i+1+digits])) {
					return false
				}
				i += digits
			} else if !strings.ContainsRune(`"\bfnrt`, rune(s[i])) {
				return false
			}
		case '\n':
			if n == 1 {
				return false
			}
		default:
			if s[i] < ' ' && s[i] != '\t' || s[i] == 0x7f {
				return false
			}
		}
	}
	return false
}

func (p *scriptTOML) array(onlyStrings bool, depth int, trivia *scriptTrivia) bool {
	for {
		p.layout(trivia)
		if p.take("]") {
			return true
		}
		if onlyStrings {
			if !p.quoted(true) {
				return false
			}
		} else if !p.value(depth+1, trivia) {
			return false
		}
		p.layout(trivia)
		if p.take("]") {
			return true
		}
		if !p.take(",") {
			return false
		}
	}
}

func (p *scriptTOML) value(depth int, trivia *scriptTrivia) bool {
	p.space()
	switch {
	case *p == "" || depth > 256:
		return false
	case pByte(p) == '"' || pByte(p) == '\'':
		return p.quoted(true)
	case p.take("["):
		return p.array(false, depth, trivia)
	case p.take("{"):
		if p.take("}") {
			return true
		}
		for {
			if !p.key().valid || !p.take("=") || !p.value(depth+1, trivia) {
				return false
			}
			if p.take("}") {
				return true
			}
			if !p.take(",") {
				return false
			}
		}
	default:
		i := strings.IndexAny(string(*p), ",]}\n#")
		if i < 0 {
			i = len(*p)
		}
		if !tomlAtom.MatchString(strings.TrimSpace(string((*p)[:i]))) {
			return false
		}
		*p = (*p)[i:]
		return true
	}
}

func isWordByte(b byte) bool {
	return b == '_' || 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z' || '0' <= b && b <= '9'
}

func matchingTypeDelimiter(text string, open, close byte) int {
	depth := 0
	var quote byte
	for i := 0; i < len(text); i++ {
		ch := text[i]
		switch {
		case quote != 0:
			switch ch {
			case quote:
				quote = 0
			case '\\':
				i++
			}
		case ch == '\'' || ch == '"' || ch == '`':
			quote = ch
		case ch == open:
			depth++
		case ch == close:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func typeExpression(text string, lua bool) bool {
	return checkTypeExpression(text, lua, false)
}

func checkTypeExpression(text string, lua, js bool) bool {
	var closers []byte
	var prev byte
	atom := false
	for i := 0; i < len(text); i++ {
		ch := text[i]
		switch {
		case isSpaceByte(ch):
			continue
		case isWordByte(ch) || ch >= 0x80:
			start := i
			for i+1 < len(text) && (isWordByte(text[i+1]) || text[i+1] >= 0x80) {
				i++
			}
			if js {
				switch text[start : i+1] {
				case "keyof", "typeof", "readonly", "infer", "asserts", "new", "abstract":
					if atom {
						return false
					}
					prev = ch
					continue
				case "extends", "in", "as", "is":
					if !atom {
						return false
					}
					atom, prev = false, ch
					continue
				}
			}
			if atom {
				return false
			}
			atom = true
		case ch == '\'' || ch == '"' || (lua || js) && ch == '`':
			if atom {
				return false
			}
			q := ch
			i++
			for i < len(text) && text[i] != q {
				if text[i] == '\\' {
					i++
				}
				i++
			}
			if i >= len(text) {
				return false
			}
			atom = true
		case ch == '[' || ch == '(' || ch == '{' || (lua || js) && ch == '<':
			closers = append(closers, mapTypeCloser(ch))
			atom = false
		case ch == ']' || ch == ')' || ch == '}' || (lua || js) && ch == '>':
			if len(closers) == 0 || closers[len(closers)-1] != ch {
				return false
			}
			if !atom && (prev == 0 || !strings.ContainsRune("([{,;", rune(prev))) {
				return false
			}
			closers = closers[:len(closers)-1]
			atom = true
		case ch == '.' && strings.HasPrefix(text[i:], "..."):
			if atom {
				return false
			}
			i += 2
			atom = true
			if js && len(closers) != 0 && closers[len(closers)-1] == ')' {
				atom = false
			}
		case !lua && !js && ch == '-' && strings.HasPrefix(text[i:], "->"),
			js && ch == '=' && strings.HasPrefix(text[i:], "=>"):
			if !atom {
				return false
			}
			i++
			atom = false
		case ch == '|' || ch == ',' || ch == '.' || ch == ':' || ch == '=' || js && (ch == '&' || ch == ';'):
			if !atom && (!js || prev != 0 || ch != '|' && ch != '&') {
				return false
			}
			atom = false
		case ch == '+' || ch == '-':
			if atom || prev == '+' || prev == '-' {
				return false
			}
		case lua && ch == '?':
			if !atom {
				return false
			}
		case js && ch == '?':
			next := strings.TrimLeft(text[i+1:], " \t")
			if next == "" || strings.ContainsRune(",:>])}", rune(next[0])) {
				atom = true
			} else {
				atom = false
			}
		case js && ch == '!' && !atom:
		case !lua && ch == '*' && !atom:
			atom = js
		default:
			return false
		}
		prev = ch
	}
	return atom && len(closers) == 0
}

func mapTypeCloser(open byte) byte {
	switch open {
	case '[':
		return ']'
	case '(':
		return ')'
	case '{':
		return '}'
	default:
		return '>'
	}
}

func splitBashLines(content []byte) []string {
	return splitSourceLines(string(content))
}

func splitSourceLines(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, "\n")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}
