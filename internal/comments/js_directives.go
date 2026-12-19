package comments

import (
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

const (
	webpackQuoted = `(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*')`
	webpackRe     = `/(?:\\.|[^/\\])+/[a-z]*`
)

var webpackOption = lazyre.MustCompile(`^[ \t]*webpack(ChunkName|Mode|Prefetch|Preload|FetchPriority|Ignore|Include|Exclude|Exports):[ \t]*(` + webpackQuoted +
	`|true|false|[0-9]+|` + webpackRe + `|\[[ \t]*(?:` + webpackQuoted + `(?:[ \t]*,[ \t]*` + webpackQuoted + `)*[ \t]*,?[ \t]*)?\])`)

const eslintEnvironmentName = `(?:` + lintName + `|"` + lintName + `"|'` + lintName + `')`

var eslintEnvironmentList = lazyre.MustCompile(`^eslint-env[[:space:]]+` + eslintEnvironmentName +
	`(?:[[:space:]]*,[[:space:]]*` + eslintEnvironmentName + `)*[[:space:]]*,?[[:space:]]*$`)

func eslintEnvBlock(span sourceComment) bool {
	if !span.block || span.starDocBlock() {
		return false
	}
	if len(span.lines) == 1 {
		text := strings.TrimSuffix(strings.TrimPrefix(span.lines[0].raw, "/*"), "*/")
		return eslintEnvironmentList.MatchString(strings.TrimSpace(text))
	}
	var env strings.Builder
	for i, line := range span.lines {
		text := line.raw
		if i == 0 {
			text = strings.TrimPrefix(text, "/*")
		}
		if i == len(span.lines)-1 {
			text = strings.TrimSuffix(text, "*/")
		}
		text = strings.TrimSpace(text)
		if env.Len() == 0 {
			if text == "" {
				continue
			}
			if !strings.HasPrefix(text, "eslint-env") {
				return false
			}
		} else {
			env.WriteByte(' ')
		}
		env.WriteString(text)
	}
	return eslintEnvironmentList.MatchString(env.String())
}

func (d directiveScan) javascript() bool {
	return d.lang == "javascript" || d.lang == "typescript" || d.lang == "tsx"
}

func jsSourceExtension(ext string) bool {
	switch ext {
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		return true
	}
	return false
}


func webpackMagicComment(text string) bool {
	for text != "" {
		m := webpackOption.FindStringSubmatch(text)
		if m == nil {
			return false
		}
		value := m[2]
		quoted := value[0] == '\'' || value[0] == '"'
		switch m[1] {
		case "ChunkName":
			if !quoted {
				return false
			}
		case "Mode":
			if !quoted || !hasAnyValue(value[1:len(value)-1], "lazy", "lazy-once", "eager", "weak") {
				return false
			}
		case "FetchPriority":
			if !quoted || !hasAnyValue(value[1:len(value)-1], "high", "low", "auto") {
				return false
			}
		case "Prefetch", "Preload":
			if value != "true" && value != "false" && (value[0] < '0' || value[0] > '9') {
				return false
			}
		case "Ignore":
			if value != "true" && value != "false" {
				return false
			}
		case "Include", "Exclude":
			if value[0] != '/' {
				return false
			}
		case "Exports":
			if !quoted && value[0] != '[' {
				return false
			}
		}
		text = strings.TrimSpace(text[len(m[0]):])
		if text == "" {
			return true
		}
		after, ok := strings.CutPrefix(text, ",")
		if !ok {
			return false
		}
		text = strings.TrimSpace(after)
	}
	return true
}

func hasAnyValue(value string, options ...string) bool {
	for _, option := range options {
		if value == option {
			return true
		}
	}
	return false
}

func (d directiveScan) isFirstDocblock(span sourceComment, allowShebang bool) bool {
	if !span.block || hasNonSpace(strings.TrimPrefix(span.before, "\ufeff")) {
		return false
	}
	for i, line := range d.lines[:span.start-1] {
		if allowShebang && i == 0 && shebang.MatchString(strings.TrimSuffix(line, "\r")) {
			continue
		}
		if hasNonSpace(strings.TrimPrefix(line, "\ufeff")) {
			return false
		}
	}
	return true
}
