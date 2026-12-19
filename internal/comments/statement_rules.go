package comments

import (
	"strings"
	"unicode"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

var (
	incrementOp = lazyre.MustCompile(`\+\+|\+=[ \t]*1[ \t)\]}]*$`)
	decrementOp = lazyre.MustCompile(`--|-=[ \t]*1[ \t)\]}]*$`)
	assignOp    = lazyre.MustCompile(`(?:^|[^=!<>])=(?:[^=>]|$)|^(?:(?:export|default|async|declare|public|private|static|typedef)[ \t]+)*(?:const|let|var|local|val|func|def|function|class|struct|type|enum|interface|namespace|using)\b`)
	appendOp    = lazyre.MustCompile(`\bappend[ \t]*\(|\.[ \t]*(?:push|append|add)[ \t]*\(|\+=`)
	returnOp    = lazyre.MustCompile(`^return\b`)
	importOp    = lazyre.MustCompile(`^(?:import|from[ \t]+\S+[ \t]+import)\b`)
	shellSource = lazyre.MustCompile(`^(?:\.|source)[ \t]`)
	callOp      = lazyre.MustCompile(`([\pL_$][\pL\pN_$]*)[ \t]*\(`)
	namedDecl   = lazyre.MustCompile(`^(?:(?:export|default|async|declare|local|pub|public|private|static)[ \t]+)*(?:func|function|def|class|interface|struct|type|enum)\b`)
	shellCall   = lazyre.MustCompile(`^[\pL_][\pL\pN_.-]*(?:[ \t]|$)`)
	braceValue  = lazyre.MustCompile(`^(?:(?:export|declare)[ \t]+)*(?:const|let|var|local|return)$`)
)

func restatesTemplate(op, object string, comment sourceComment, code []string, python, shell bool) bool {
	first := comment.after
	next := comment.end()
	if !hasNonSpace(first) {
		for next < len(code) && !hasNonSpace(code[next]) {
			next++
		}
		if next == len(code) {
			return false
		}
		first = code[next]
		next++
		if python && comment.lines[0].full && indentation(first) != indentation(comment.before) {
			return false
		}
	}
	first = strings.TrimSpace(first)
	if strings.HasPrefix(first, "}") || strings.HasPrefix(first, ")") || strings.HasPrefix(first, "]") {
		return false
	}
	statement := logicalStatement(first, code[next:], op == "import", shell)
	if !doesOperation(op, statement, shell) {
		return false
	}
	identifiers := statementIdentifiers(statement)
	objects := identifierWords(object, true)
	for _, word := range objects {
		found := false
		for _, id := range identifiers {
			if strings.TrimSuffix(word, "s") == strings.TrimSuffix(id, "s") {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return len(objects) > 0
}

func statementIdentifiers(statement string) []string {
	var identifiers []string
	for _, token := range strings.FieldsFunc(statement, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '$'
	}) {
		if strings.TrimLeftFunc(token, unicode.IsDigit) != token {
			continue
		}
		switch token {
		case "const", "let", "var", "func", "def", "function", "class", "struct", "enum", "interface",
			"import", "from", "as", "export", "declare", "return", "if", "else", "while", "for", "in", "and", "or", "not",
			"true", "false", "nil", "null", "this", "True", "False", "None":
			continue
		}
		identifiers = append(identifiers, identifierWords(token, true)...)
	}
	return identifiers
}

func indentation(line string) int {
	width := 0
	for i := range line {
		switch line[i] {
		case ' ':
			width++
		case '\t':
			width += 8 - width%8
		default:
			return width
		}
	}
	return width
}

func doesOperation(op, statement string, shell bool) bool {
	switch op {
	case "increment":
		return incrementOp.MatchString(statement)
	case "decrement":
		return decrementOp.MatchString(statement)
	case "assign":
		return assignOp.MatchString(statement)
	case "append":
		return appendOp.MatchString(statement)
	case "return":
		return returnOp.MatchString(statement)
	case "import":
		return importOp.MatchString(statement) || shell && shellSource.MatchString(statement)
	case "call":
		return callsFunction(statement, shell)
	}
	return false
}

func callsFunction(code string, shell bool) bool {
	if namedDecl.MatchString(code) {
		return false
	}
	for _, m := range callOp.FindAllStringSubmatchIndex(code, -1) {
		switch code[m[2]:m[3]] {
		case "if", "for", "while", "switch", "select", "else", "return", "throw", "catch", "with", "case", "match":
			continue
		}
		return true
	}
	if !shell || assignOp.MatchString(code) || !shellCall.MatchString(code) {
		return false
	}
	first, _ := nextWord(code)
	switch first {
	case "if", "then", "elif", "else", "fi", "for", "while", "until", "do", "done", "case", "esac", "in":
		return false
	}
	return true
}

func logicalStatement(first string, following []string, includeLiterals, shell bool) string {
	var out strings.Builder
	depth := 0
	line := first
	for {
		start := 0
		for i := 0; i < len(line); i++ {
			switch line[i] {
			case '\'', '"', '`':
				end := skipQuote(line, i)
				if !includeLiterals {
					out.WriteString(line[start:i])
					out.WriteString(`""`)
					start = end
				}
				i = end - 1
			case '(', '[':
				depth++
			case ')', ']':
				depth--
			case '{':
				prefix := strings.TrimSpace(line[:i])
				if depth > 0 || includeLiterals || strings.HasSuffix(prefix, "=") || braceValue.MatchString(prefix) {
					depth++
				} else {
					return finishStatement(&out, line[start:i])
				}
			case '}':
				depth--
			case ';', '|', '&':
				if depth <= 0 && (line[i] == ';' || shell && (line[i] == '|' || i+1 < len(line) && line[i+1] == '&')) {
					return finishStatement(&out, line[start:i])
				}
			}
		}
		trimmed := strings.TrimRightFunc(line, unicode.IsSpace)
		if len(following) == 0 || depth <= 0 && !strings.HasSuffix(trimmed, `\`) && !strings.HasSuffix(trimmed, "=") {
			return finishStatement(&out, line[start:])
		}
		out.WriteString(line[start:])
		out.WriteByte(' ')
		line, following = following[0], following[1:]
	}
}

func finishStatement(out *strings.Builder, tail string) string {
	if out.Len() == 0 {
		return strings.TrimSpace(tail)
	}
	out.WriteString(tail)
	return strings.TrimSpace(out.String())
}
