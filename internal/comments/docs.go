package comments

import (
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

type DocSpan struct {
	Start, End int
	TextLine   int
	Text       string
	Decl       string
}

var (
	docDeclPrefix = lazyre.MustCompile(`^(?:(?:export|default|declare|async|abstract|public|protected|private|static|readonly|override|accessor|final|local)[ \t]+)*` +
		`(?:func(?:[ \t]*\([^)]*\))?|function\*?|def|class|interface|enum|namespace|struct|type|const|let|var)[ \t]+([\pL_$][\pL\pN_$]*)`)
	docMethodName = lazyre.MustCompile(`^(?:(?:async|public|private|protected|static|readonly|abstract|override|accessor|get|set)[ \t]+)*` +
		`(?:[*#])?([\pL_$][\pL\pN_$]*)(?:<[^>]*>)?[ \t]*(?:\(|[?!]?[ \t]*[:=])`)
	cxxDocName = lazyre.MustCompile(`^(?:[\pL_][\pL\pN_:<>]*[ \t*&]+)+([\pL_~][\pL\pN_]*)[ \t]*(?:\(|[;=])`)
	firstSentenceEnd = lazyre.MustCompile(`[.!?](?:[[:space:]]|$)`)
)

func (c sourceComment) docSpan(name, lang string, code []string) DocSpan {
	doc := DocSpan{Start: c.start, End: c.end(), TextLine: c.start, Decl: c.decl}
	if c.pythonDoc {
		var offset int
		doc.Text, offset = pythonDocText(c.literal, c.joined)
		doc.TextLine += offset
		if doc.Decl == "" {
			base := filepath.Base(name)
			doc.Decl = strings.TrimSuffix(base, filepath.Ext(base))
		}
		return doc
	}

	var text strings.Builder
	for i, line := range c.lines {
		if text.Len() == 0 {
			if line.body == "" {
				continue
			}
			doc.TextLine = c.start + i
		} else {
			text.WriteByte('\n')
		}
		text.WriteString(line.body)
	}
	doc.Text = strings.TrimSpace(text.String())
	next := strings.TrimSpace(c.after)
	for i := doc.End; i < len(code) && (next == "" || strings.HasPrefix(next, "@")); i++ {
		next = strings.TrimSpace(code[i])
	}
	if m := docDeclPrefix.FindStringSubmatch(next); m != nil {
		doc.Decl = m[1]
	} else if m := docMethodName.FindStringSubmatch(next); m != nil {
		doc.Decl = m[1]
	} else if lang == "cpp" || lang == "c" {
		if m := cxxDocName.FindStringSubmatch(next); m != nil {
			doc.Decl = m[1]
		}
	}
	return doc
}

func pythonDocText(literal string, joined bool) (string, int) {
	var out strings.Builder
	row, firstText := 0, -1
	for literal != "" {
		start, chunk, rest := pythonLiteralBody(literal, joined)
		if start < 0 {
			break
		}
		if firstText < 0 {
			if trimmed := strings.TrimLeftFunc(chunk, unicode.IsSpace); trimmed != "" {
				firstText = row + strings.Count(literal[:start], "\n") + strings.Count(chunk[:len(chunk)-len(trimmed)], "\n")
			}
		}
		if !joined {
			return dedentDoc(chunk), max(0, firstText)
		}
		out.WriteString(chunk)
		if firstText < 0 {
			row += strings.Count(literal[:len(literal)-len(rest)], "\n")
		}
		literal = rest
	}
	return dedentDoc(out.String()), max(0, firstText)
}

func pythonLiteralBody(literal string, joined bool) (start int, body, rest string) {
	at := pythonQuoteIndex(literal)
	if at < 0 {
		return -1, "", ""
	}
	quote := literal[at : at+1]
	if len(literal) >= at+3 && literal[at+1] == quote[0] && literal[at+2] == quote[0] {
		quote = literal[at : at+3]
	}
	start = at + len(quote)
	body = literal[start:]
	if !joined {
		return start, strings.TrimSuffix(body, quote), ""
	}
	for i := 0; i < len(body); i++ {
		if body[i] == '\\' {
			i++
		} else if strings.HasPrefix(body[i:], quote) {
			return start, body[:i], body[i+len(quote):]
		}
	}
	return start, body, ""
}

func setStringCommentLines(lines []commentLine, literal string, python, joined bool) {
	if !python {
		appendStringCommentText(lines, literal[1:len(literal)-1])
	} else {
		remaining := lines
		for literal != "" {
			start, body, rest := pythonLiteralBody(literal, joined)
			if start < 0 {
				break
			}
			remaining = remaining[strings.Count(literal[:start], "\n"):]
			remaining = remaining[appendStringCommentText(remaining, body):]
			literal = rest
		}
	}
	for i := range lines {
		lines[i].body = strings.TrimSpace(lines[i].body)
		lines[i].raw = lines[i].body
	}
}

func appendStringCommentText(lines []commentLine, text string) int {
	for i := 0; ; i++ {
		body, rest, more := strings.Cut(text, "\n")
		lines[i].body += body
		if !more {
			return i
		}
		text = rest
	}
}

func pythonQuoteIndex(text string) int {
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\'', '"':
			return i
		case '#':
			n := strings.IndexByte(text[i:], '\n')
			if n < 0 {
				return -1
			}
			i += n
		}
	}
	return -1
}

func dedentDoc(text string) string {
	first, tail, multi := strings.Cut(text, "\n")
	if !multi {
		return strings.TrimSpace(first)
	}
	indent := len(tail)
	for rest := tail; rest != ""; {
		var line string
		line, rest, _ = strings.Cut(rest, "\n")
		if trimmed := trimLeadingSpace(line); trimmed != "" {
			indent = min(indent, len(line)-len(trimmed))
		}
	}
	if indent == 0 {
		return strings.TrimSpace(text)
	}
	var out strings.Builder
	out.WriteString(strings.TrimSpace(first))
	for {
		line, rest, more := strings.Cut(tail, "\n")
		out.WriteByte('\n')
		out.WriteString(line[min(indent, len(line)):])
		if !more {
			return strings.TrimSpace(out.String())
		}
		tail = rest
	}
}

func docRestatesName(doc DocSpan) bool {
	if doc.Decl == "" {
		return false
	}
	first := doc.Text
	if end := firstSentenceEnd.FindStringIndex(first); end != nil {
		first = first[:end[0]]
	}
	name := identifierWords(doc.Decl, false)
	matched := false
	for _, word := range identifierWords(first, false) {
		switch word {
		case "the", "a", "an", "this", "given", "specified", "function", "method", "class", "value", "object", "returns", "gets", "sets":
			continue
		}
		found := false
		for _, part := range name {
			if word == part {
				found = true
				break
			}
		}
		if !found {
			return false
		}
		matched = true
	}
	return matched
}

func identifierWords(text string, splitDigits bool) []string {
	var words []string
	start := 0
	var previous rune
	for i, r := range text {
		if !unicode.IsLetter(r) && (splitDigits || !unicode.IsDigit(r)) {
			if i > start {
				words = append(words, strings.ToLower(text[start:i]))
			}
			start = i + utf8.RuneLen(r)
		} else if i > start && unicode.IsUpper(r) {
			next, _ := utf8.DecodeRuneInString(text[i+utf8.RuneLen(r):])
			if unicode.IsLower(previous) || unicode.IsUpper(previous) && unicode.IsLower(next) {
				words = append(words, strings.ToLower(text[start:i]))
				start = i
			}
		}
		previous = r
	}
	if len(text) > start {
		words = append(words, strings.ToLower(text[start:]))
	}
	return words
}
