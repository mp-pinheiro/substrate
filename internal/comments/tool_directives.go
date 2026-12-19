package comments

import (
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

const (
	cppcheckSuppressionName = `cppcheck-suppress(?:-begin|-end|-file|-macro)?`
	cppcheckRule            = `[a-zA-Z_*?][a-zA-Z0-9_.*?-]*(?:[ \t]+symbolName=[a-zA-Z0-9_.*?:<>-]+)?`
	sqlRuleSelector         = `(?:[a-zA-Z0-9_.*?-]|\[!?[a-zA-Z0-9_.-]+\])+`
)

var (
	cppcheckControl    = lazyre.MustCompile(`^` + cppcheckSuppressionName + `(?:[ \t]+` + cppcheckRule + `(?:[ \t]*(?:;|//)[ \t]*(.*))?|[ \t]*\[[ \t]*` + cppcheckRule + `(?:[ \t]*,[ \t]*` + cppcheckRule + `)*[ \t]*\][ \t]*(.*))$`)
	renovateDatasource = lazyre.MustCompile(`^[a-zA-Z0-9._-]+$`)
	renovateYAMLVersion = lazyre.MustCompile(`^[ \t]*(?:[a-zA-Z0-9_]+_VERSION|version|appVersion)[ \t]*:[ \t]*(?:"[^"\n]+"|'[^'\n]+'|[^ \t"'{\[>|][^\s"']*)[ \t]*$`)
	sqlRuleList        = lazyre.MustCompile(`^` + sqlRuleSelector + `(?:[ \t]*,[ \t]*` + sqlRuleSelector + `)*$`)
)

func cppcheckSuppression(body string) (string, bool) {
	if strings.HasPrefix(body, "cppcheck-suppress") {
		if match := cppcheckControl.FindStringSubmatch(body); match != nil {
			return strings.TrimSpace(match[1] + match[2]), true
		}
	}
	return "", false
}

func cppcheckAt(span sourceComment, row int) bool {
	if _, ok := cppcheckSuppression(span.lines[row].body); !ok {
		return false
	}
	if !span.block {
		return strings.HasPrefix(span.lines[row].raw, "//")
	}
	if span.starDocBlock() || strings.HasPrefix(span.lines[row].raw, "*") {
		return false
	}
	for i, line := range span.lines[:row] {
		text := line.raw
		if i == 0 {
			text = strings.TrimPrefix(text, "/*")
		}
		if hasNonSpace(text) {
			return false
		}
	}
	return true
}

func (d directiveScan) renovateDirective(line commentLine, n int) bool {
	tail, ok := strings.CutPrefix(line.body, "renovate:")
	if !ok || !line.full || tail == "" || !isSpaceByte(tail[0]) {
		return false
	}
	covered := ""
	for i := n; i < len(d.lines); i++ {
		if hasNonSpace(d.lines[i]) {
			covered = strings.TrimSpace(d.code[i])
			break
		}
	}
	if !renovateYAMLVersion.MatchString(covered) {
		return false
	}
	fields := strings.Fields(tail)
	if len(fields) == 1 && strings.HasPrefix(covered, "appVersion") {
		image, ok := strings.CutPrefix(fields[0], "image=")
		return ok && image != ""
	}
	const (
		datasource = 1 << iota
		depName
		packageName
		versioning
		extractVersion
		registryURL
	)
	var seen uint8
	for _, field := range fields {
		key, value, ok := strings.Cut(field, "=")
		if !ok || value == "" {
			return false
		}
		var flag uint8
		switch key {
		case "datasource":
			if !renovateDatasource.MatchString(value) {
				return false
			}
			flag = datasource
		case "depName":
			flag = depName
		case "packageName", "lookupName":
			flag = packageName
		case "versioning":
			flag = versioning
		case "extractVersion":
			flag = extractVersion
		case "registryUrl":
			flag = registryURL
		default:
			return false
		}
		if seen&flag != 0 {
			return false
		}
		seen |= flag
	}
	return seen&datasource != 0 && seen&(depName|packageName) != 0
}

func sqlNoqaDirective(body string) bool {
	tail, ok := strings.CutPrefix(body, "noqa")
	if !ok {
		return false
	}
	if tail == "" {
		return true
	}
	tail, ok = strings.CutPrefix(tail, ":")
	if !ok {
		return false
	}
	tail = strings.TrimSpace(tail)
	if tail == "" {
		return true
	}
	if action, rules, ok := strings.Cut(tail, "="); ok {
		return (action == "disable" || action == "enable") && sqlRuleList.MatchString(strings.TrimSpace(rules))
	}
	return tail != "disable" && tail != "enable" && sqlRuleList.MatchString(tail)
}
