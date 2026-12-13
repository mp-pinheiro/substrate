package comments

import "strings"

func (d directiveScan) intentDirectiveTails(span sourceComment, exempt []bool) ([]bool, []string) {
	var tails []string
	for i, line := range span.lines {
		if exemptLine(exempt, i) {
			if d.goKind(span.start+i) == goCgoPreamble || scopedMarkerExempts(line) {
				continue
			}
			tail := d.directiveTail(line.body)
			if d.moduleDirectiveAt(span, i) == moduleRetract {
				tail = line.body
			}
			if tail != "" && !legacyRemovalNote(tail) {
				if tails == nil {
					tails = make([]string, len(span.lines))
				}
				exempt[i], tails[i] = false, tail
			}
		} else if legacyRemovalNote(line.body) {
			if exempt == nil {
				exempt = make([]bool, len(span.lines))
			}
			exempt[i] = true
		}
	}
	return exempt, tails
}

func legacyRemovalNote(text string) bool {
	return intentTodoRemoveRe.MatchString(text)
}

func (d directiveScan) directiveTail(body string) string {
	word, rest, _ := cutFirstWord(body)
	if word == "Deprecated:" && (d.lang == "go" || d.moduleLines != nil) || strings.HasPrefix(word, "revive:") && d.lang == "go" {
		return rest
	}
	if d.moduleLines != nil {
		if reason, ok := strings.CutPrefix(body, "indirect;"); ok {
			return strings.TrimSpace(reason)
		}
	}
	switch d.lang {
	case "go":
		if strings.HasPrefix(word, "nolint") {
			return separatorTail(rest, "//")
		}
		if word == "lint:ignore" || word == "lint:file-ignore" {
			_, reason, _ := cutFirstWord(rest)
			return reason
		}
		if word == "#nosec" || word == "gosec:disable" {
			return separatorTail(rest, "--")
		}
	case "bash":
		if word == "shellcheck" {
			return separatorTail(rest, "#")
		}
	case "python":
		if strings.HasPrefix(strings.ToLower(word), "pragma:") {
			return separatorTail(rest, "-")
		}
		if strings.HasPrefix(word, "pyre-ignore") || strings.HasPrefix(word, "pyre-fixme") {
			if _, reason, ok := strings.Cut(body, ":"); ok {
				return strings.TrimSpace(reason)
			}
			return separatorTail(rest, "#")
		}
		return pythonDetachedProse(body)
	case "typescript", "tsx", "javascript":
		if strings.HasPrefix(word, "oxlint-") {
			return separatorTail(rest, "-")
		}
		if strings.HasPrefix(word, "eslint") {
			return separatorTail(rest, "--")
		}
		if strings.HasPrefix(word, "biome-ignore") {
			return separatorTail(rest, ":")
		}
		for _, prefix := range []string{"@ts-ignore", "@ts-expect-error"} {
			if tail, ok := strings.CutPrefix(body, prefix); ok {
				return strings.TrimLeft(tail, ": \t")
			}
		}
	case "cpp", "c":
		if reason, ok := cppcheckSuppression(body); ok {
			return reason
		}
		if strings.HasPrefix(word, "NOLINT") || word == "clang-format" {
			return separatorTail(body, ":")
		}
		if cppFallthrough.MatchString(body) {
			for i, ch := range body {
				if ch == '-' && cppFallthrough.MatchString(strings.TrimSpace(body[:i])) {
					return strings.TrimSpace(body[i+1:])
				}
			}
		}
	case "hcl":
		if tail, ok := strings.CutPrefix(body, "checkov:skip="); ok {
			return separatorTail(tail, ":")
		}
	}
	return ""
}

func (d directiveScan) hasDetachedProse(body string) bool {
	switch d.lang {
	case "bash":
		word, rest, _ := cutFirstWord(body)
		return word == "shellcheck" && separatorTail(rest, "#") != ""
	case "python":
		return !strings.HasPrefix(body, "pylint:") && pythonDetachedProse(body) != ""
	}
	return false
}

func pythonDetachedProse(body string) string {
	for pythonHashControl(body) {
		tail := separatorTail(body, "#")
		if tail == "" {
			return ""
		}
		if !pythonControl.MatchString(tail) && !pythonTypeIgnore.MatchString(tail) {
			return tail
		}
		body = tail
	}
	return ""
}

func pythonHashControl(body string) bool {
	return strings.HasPrefix(strings.ToLower(body), "noqa") || strings.HasPrefix(body, "type:") ||
		strings.HasPrefix(body, "ruff:") || strings.HasPrefix(body, "flake8:") || strings.HasPrefix(body, "pylint:")
}

func separatorTail(text, separator string) string {
	var quote byte
	for i := 0; i < len(text); i++ {
		c := text[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			} else if c == '\\' && quote != '`' {
				i++
			}
			continue
		}
		if strings.HasPrefix(text[i:], separator) {
			tail := text[i+len(separator):]
			if separator == "-" || separator == "--" {
				tail = strings.TrimLeft(tail, "-")
				if (i > 0 && !isSpaceByte(text[i-1])) || tail == "" || !isSpaceByte(tail[0]) {
					continue
				}
			}
			return strings.TrimSpace(tail)
		}
		if c == '\'' || c == '"' || c == '`' {
			quote = c
		}
	}
	return ""
}