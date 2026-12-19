package comments

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

var (
	codeTagIdentifier = lazyre.MustCompile(`^[\pL_][\pL\p{Nd}_.-]*`)
	codeTagInteger    = lazyre.MustCompile(`^[+-]?(?:0(?:x[0-9a-fA-F]+|o[0-7]+|b[01]+)|[0-9]+)`)
)

func validationGenTag(name string) bool {
	switch name {
	case "alpha", "beta", "customUnique", "customValidation", "dependentForbidden", "dependentRequired", "discriminator", "eachKey", "eachVal",
		"enum", "enumExclude", "eq", "forbidden", "format", "ifDisabled", "ifEnabled", "ifMode", "immutable", "item", "listMapKey", "listType",
		"maxBytes", "maxItems", "maxLength", "maxProperties", "maximum", "member", "minItems", "minLength", "minProperties", "minimum", "modeDiscriminator",
		"monotonic", "neq", "opaqueType", "optional", "required", "subfield", "unionDiscriminator", "unionMember", "unique", "update",
		"validateError", "validateFalse", "validateTrue", "validateTrueAlpha", "validateTrueBeta", "zeroOrOneOfMember":
		return true
	}
	return false
}

func validationGenMarker(rest string) bool {
	for {
		if args, ok := strings.CutPrefix(rest, "("); ok {
			var parsed bool
			if rest, parsed = codeTagArgs(args); !parsed {
				return false
			}
		}
		if rest == "" {
			return true
		}
		value, ok := strings.CutPrefix(rest, "=")
		if !ok {
			return false
		}
		if nested, ok := strings.CutPrefix(value, "+k8s:"); ok {
			name := codeTagIdentifier.FindString(nested)
			if !validationGenTag(name) {
				return false
			}
			rest = nested[len(name):]
			continue
		}
		remainder, ok := codeTagScalar(value)
		return ok && remainder == ""
	}
}

func codeTagArgs(rest string) (string, bool) {
	var named, positional bool
	for {
		if tail, closed := strings.CutPrefix(rest, ")"); closed {
			return tail, true
		}
		key := codeTagIdentifier.FindString(rest)
		if value, keyed := strings.CutPrefix(rest[len(key):], ":"); key != "" && keyed {
			if positional {
				return "", false
			}
			named, rest = true, strings.TrimLeftFunc(value, unicode.IsSpace)
		} else {
			if named || positional {
				return "", false
			}
			positional = true
		}
		tail, ok := codeTagScalar(rest)
		if !ok {
			return "", false
		}
		if next, comma := strings.CutPrefix(tail, ","); comma {
			rest = strings.TrimLeftFunc(next, unicode.IsSpace)
			continue
		}
		return strings.CutPrefix(tail, ")")
	}
}

func codeTagScalar(text string) (string, bool) {
	if text == "" {
		return "", false
	}
	switch quote := text[0]; quote {
	case '"', '`':
		for i := 1; i < len(text); i++ {
			switch text[i] {
			case quote:
				return text[i+1:], true
			case '\\':
				i++
				if i == len(text) || text[i] != quote && text[i] != '\\' {
					return "", false
				}
			}
		}
		return "", false
	case '+', '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		number := codeTagInteger.FindString(text)
		if _, err := strconv.ParseInt(number, 0, 64); err != nil {
			return "", false
		}
		return text[len(number):], true
	default:
		value := codeTagIdentifier.FindString(text)
		return text[len(value):], value != ""
	}
}
