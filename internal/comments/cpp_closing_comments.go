package comments

import (
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

var cppNamespaceClose = lazyre.MustCompile(`^};*$`)
var cppNamespaceBody = lazyre.MustCompile(`^(?:end (?:of )?)?(?:(anonymous )?namespace)(?:[ \t]+([\pL_][\pL\pN_]*(?:::[\pL_][\pL\pN_]*)*))?\.?$`)
var cppGuardName = lazyre.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (d directiveScan) cppClosingComment(span sourceComment, row int) bool {
	if row != 0 || len(span.lines) != 1 {
		return false
	}
	n := span.start
	line := span.lines[0]
	if n == d.cppGuardEnd && line.body == d.cppGuard {
		return true
	}
	if !span.closesNamespace || !cppNamespaceClose.MatchString(strings.TrimSpace(d.code[n-1])) {
		return false
	}
	parts := cppNamespaceBody.FindStringSubmatch(line.body)
	return parts != nil && parts[2] == span.namespace && (parts[1] == "" || span.namespace == "")
}

func cppPreprocessor(line string) (string, string) {
	line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "\ufeff"))
	prefix, ok := strings.CutPrefix(line, "#")
	if !ok {
		return "", ""
	}
	prefix = strings.TrimSpace(prefix)
	n := strings.IndexFunc(prefix, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_'
	})
	if n < 0 {
		return prefix, ""
	}
	return prefix[:n], strings.TrimSpace(prefix[n:])
}

func cppHeaderGuard(name string, code []string, first int) (string, int) {
	switch filepath.Ext(name) {
	case ".h", ".hh", ".hpp", ".hxx", ".h++", ".cuh":
	default:
		return "", 0
	}
	if first >= len(code) {
		return "", 0
	}
	if directive, args := cppPreprocessor(code[first]); directive == "pragma" && args == "once" {
		first++
		for first < len(code) && !hasNonSpace(code[first]) {
			first++
		}
		if first >= len(code) {
			return "", 0
		}
	}
	kind, guard := cppPreprocessor(code[first])
	if kind != "ifndef" || !cppGuardName.MatchString(guard) {
		return "", 0
	}
	next := first + 1
	for next < len(code) && !hasNonSpace(code[next]) {
		next++
	}
	if next >= len(code) {
		return "", 0
	}
	kind, args := cppPreprocessor(code[next])
	defined, _, _ := cutFirstWord(args)
	if kind != "define" || defined != guard {
		return "", 0
	}
	depth := 1
	for i := next + 1; i < len(code); i++ {
		switch kind, operands := cppPreprocessor(code[i]); kind {
		case "if", "ifdef", "ifndef":
			depth++
		case "endif":
			depth--
			if depth == 0 {
				if operands != "" {
					return "", 0
				}
				for _, tail := range code[i+1:] {
					if hasNonSpace(tail) {
						return "", 0
					}
				}
				return guard, i + 1
			}
		}
	}
	return "", 0
}
