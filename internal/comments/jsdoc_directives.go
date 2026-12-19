package comments

import (
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

var jsParamPath = lazyre.MustCompile(`^` + jsName + `(?:\[\])?(?:\.` + jsName + `(?:\[\])?)*$`)

func jsDocTypeEnd(lines []commentLine, row int) int {
	first := lines[row].body
	if typeTag(first) {
		return row
	}
	tag, value, _ := cutFirstWord(first)
	if !jsDocBracedTag(tag) || !strings.HasPrefix(value, "{") {
		return -1
	}
	if end := matchingTypeDelimiter(value, '{', '}'); end >= 0 {
		if row+1 < len(lines) && typeTag(first+" "+lines[row+1].body) {
			return row + 1
		}
		return -1
	}
	var block strings.Builder
	block.WriteString(first)
	for _, line := range lines[row+1:] {
		if strings.HasPrefix(line.body, "@") {
			break
		}
		block.WriteByte('\n')
		block.WriteString(line.body)
	}
	text := block.String()
	start := len(first) - len(value)
	close := matchingTypeDelimiter(text[start:], '{', '}')
	if close < 0 {
		return -1
	}
	close += start
	_, rest, found := strings.Cut(text[close:], "\n")
	end := len(text)
	if found {
		end -= len(rest) + 1
	}
	last := row + strings.Count(text[:end], "\n")
	if typeTag(text[:end]) {
		return last
	}
	if last+1 < len(lines) && typeTag(text[:end]+" "+lines[last+1].body) {
		return last + 1
	}
	return -1
}

func jsDocBracedTag(tag string) bool {
	switch tag {
	case "@type", "@satisfies", "@typedef", "@param", "@arg", "@argument", "@return", "@returns", "@template":
		return true
	}
	return false
}

func typeTag(body string) bool {
	tag, value, ok := cutFirstWord(body)
	if !ok {
		return false
	}
	if tag == "@import" {
		return jsImportTag.MatchString(value)
	}
	if tag == "@template" && !strings.HasPrefix(value, "{") {
		return jsDocTemplateParams(value)
	}
	if !jsDocBracedTag(tag) || !strings.HasPrefix(value, "{") {
		return false
	}
	end := matchingTypeDelimiter(value, '{', '}')
	if end <= 1 {
		return false
	}
	typ := strings.TrimSpace(value[1:end])
	param := tag == "@param" || tag == "@arg" || tag == "@argument"
	if param {
		typ = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(typ, "..."), "="))
	}
	if !checkTypeExpression(typ, false, true) {
		return false
	}
	tail := strings.TrimSpace(value[end+1:])
	switch {
	case param:
		return jsDocParamName(tail)
	case tag == "@typedef":
		return jsTypedefName.MatchString(tail)
	case tag == "@template":
		return jsDocTemplateParams(tail)
	default:
		return tail == ""
	}
}

func jsDocParamName(text string) bool {
	if !strings.HasPrefix(text, "[") {
		return jsParamPath.MatchString(text)
	}
	end := matchingTypeDelimiter(text, '[', ']')
	if end < 1 || end != len(text)-1 {
		return false
	}
	name, value, defined := strings.Cut(text[1:end], "=")
	return jsParamPath.MatchString(strings.TrimSpace(name)) && (!defined || hasNonSpace(value))
}

func jsDocTemplateParams(text string) bool {
	for {
		if strings.HasPrefix(text, "[") {
			end := matchingTypeDelimiter(text, '[', ']')
			if end < 1 {
				return false
			}
			name, value, defined := strings.Cut(text[1:end], "=")
			if !defined || !jsTypedefName.MatchString(strings.TrimSpace(name)) || !checkTypeExpression(value, false, true) {
				return false
			}
			text = strings.TrimSpace(text[end+1:])
			if text == "" {
				return true
			}
			rest, ok := strings.CutPrefix(text, ",")
			if !ok {
				return false
			}
			text = strings.TrimSpace(rest)
		} else {
			name, rest, more := strings.Cut(text, ",")
			if !jsTypedefName.MatchString(strings.TrimSpace(name)) {
				return false
			}
			if !more {
				return true
			}
			text = strings.TrimSpace(rest)
		}
	}
}
