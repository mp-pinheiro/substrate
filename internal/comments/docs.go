package comments

import (
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type DocSpan struct {
	Start, End int
	Text       string
	Decl       string
}

var (
	docDeclPrefix = regexp.MustCompile(`^(?:(?:export|default|declare|async|abstract|public|protected|private|static|readonly|override|accessor|final|local)[ \t]+)*` +
		`(?:func(?:[ \t]*\([^)]*\))?|function\*?|def|class|interface|enum|namespace|struct|type|const|let|var)[ \t]+([\pL_$][\pL\pN_$]*)`)
	docMethodName = regexp.MustCompile(`^(?:(?:async|public|private|protected|static|readonly|abstract|override|accessor|get|set)[ \t]+)*` +
		`(?:[*#])?([\pL_$][\pL\pN_$]*)(?:<[^>]*>)?[ \t]*(?:\(|[?!]?[ \t]*[:=])`)
	cxxDocName = regexp.MustCompile(`^(?:[\pL_][\pL\pN_:<>]*[ \t*&]+)+([\pL_~][\pL\pN_]*)[ \t]*(?:\(|[;=])`)
	firstSentenceEnd = regexp.MustCompile(`[.!?](?:[[:space:]]|$)`)
)

func (c sourceComment) docSpan(name, lang string, code []string) DocSpan {
	doc := DocSpan{Start: c.start, End: c.end(), Decl: c.decl}
	if c.pythonDoc {
		doc.Text = pythonDocText(c.literal, c.joined)
		if doc.Decl == "" {
			base := filepath.Base(name)
			doc.Decl = strings.TrimSuffix(base, filepath.Ext(base))
		}
		return doc
	}

	var text strings.Builder
	for i, line := range c.lines {
		if i != 0 {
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

func pythonDocText(literal string, joined bool) string {
	var out strings.Builder
	for literal != "" {
		at := strings.IndexAny(literal, `"'`)
		if at == -1 {
			break
		}
		quote := literal[at : at+1]
		if len(literal) >= at+3 && literal[at+1] == quote[0] && literal[at+2] == quote[0] {
			quote = literal[at : at+3]
		}
		body := literal[at+len(quote):]
		if !joined {
			return dedentDoc(strings.TrimSuffix(body, quote))
		}
		end := len(body)
		for i := 0; i < len(body); i++ {
			if body[i] == '\\' {
				i++
			} else if strings.HasPrefix(body[i:], quote) {
				end = i
				break
			}
		}
		out.WriteString(body[:end])
		if end == len(body) {
			break
		}
		literal = body[end+len(quote):]
	}
	return dedentDoc(out.String())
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
