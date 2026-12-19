package comments

import (
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

const luaVersion = `(?:[<>][ \t]*)?(?:5\.[1-4]|JIT)`

var (
	luaLSVersion    = lazyre.MustCompile(`^` + luaVersion + `(?:[ \t]*,[ \t]*` + luaVersion + `)*$`)
	luaOperatorName = lazyre.MustCompile(`^` + identifier)
)

func luaLSOperator(text string) bool {
	name := luaOperatorName.FindString(text)
	if name == "" {
		return false
	}
	text = strings.TrimSpace(text[len(name):])
	if strings.HasPrefix(text, "(") {
		end := matchingTypeDelimiter(text, '(', ')')
		if end < 1 {
			return false
		}
		param := strings.TrimSpace(text[1:end])
		if param != "" && !typeExpression(param, true) {
			return false
		}
		text = strings.TrimSpace(text[end+1:])
	}
	result, ok := strings.CutPrefix(text, ":")
	return ok && typeExpression(strings.TrimSpace(result), true)
}
