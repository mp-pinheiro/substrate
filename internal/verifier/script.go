package verifier

import (
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

const allowSkipMarker = "gate:allow-skip"

var allowSkip = lazyre.MustCompile(`\b` + allowSkipMarker + `\b(?:$|[^-])`)

func markAllowed(allowed map[int]bool, line int, comment string) {
	for _, text := range strings.Split(comment, "\n") {
		if allowSkip.MatchString(text) {
			allowed[line] = true
		}
		line++
	}
}

type part struct {
	text string
	line int
}

func scanScript(path, data string, python bool) ([]Location, map[int]bool) {
	parts, allowed := scriptParts(data, python)
	var out []Location
	for i, first := range parts {
		if i != 0 && parts[i-1].text == "." {
			continue
		}
		var marker string
		switch {
		case python:
			marker = pythonMarker(parts[i:])
		default:
			marker = jsMarker(parts[i:])
		}
		if marker != "" {
			out = append(out, Location{path, first.line, marker, allowed[first.line]})
		}
	}
	return out, allowed
}

func partText(parts []part, i int) string {
	if i >= len(parts) {
		return ""
	}
	return parts[i].text
}

func pythonMarker(parts []part) string {
	first, member := parts[0].text, partText(parts, 2)
	if partText(parts, 1) != "." {
		return ""
	}
	switch {
	case first == "pytest" && member == "mark" && partText(parts, 3) == ".":
		switch name := partText(parts, 4); name {
		case "skip", "skipif", "xfail":
			return "pytest.mark." + name
		}
	case first == "pytest" && (member == "skip" || member == "xfail" || member == "importorskip"):
		if partText(parts, 3) == "(" {
			return "pytest." + member
		}
	case first == "unittest":
		switch member {
		case "skip", "skipIf", "skipUnless", "expectedFailure":
			return "unittest." + member
		}
	case first == "self" && member == "skipTest" && partText(parts, 3) == "(":
		return "self.skipTest"
	}
	return ""
}

func jsMarker(parts []part) string {
	first := parts[0].text
	switch first {
	case "fit", "fdescribe", "xit", "xdescribe", "xtest":
		if partText(parts, 1) == "(" {
			return first
		}
	case "it", "test", "describe", "suite":
		for i := 1; partText(parts, i) == "."; i += 2 {
			switch name := partText(parts, i+1); name {
			case "skip", "skipIf", "runIf", "only", "focus", "fails", "failing", "todo", "concurrent", "sequential", "each":
				if name == "concurrent" || name == "sequential" || name == "each" {
					continue
				}
				if next := partText(parts, i+2); next == "(" || next == "." || next == "`" {
					return first + "." + name
				}
			}
		}
	}
	return ""
}

func scriptParts(data string, python bool) ([]part, map[int]bool) {
	var parts []part
	allowed := make(map[int]bool)
	for i, line := 0, 1; i < len(data); {
		start, startLine := i, line
		c := data[i]
		i++
		switch {
		case c == '\n':
			line++
			continue
		case c == ' ' || c == '\r' || c == '\t' || c == '\f':
			continue
		case python && c == '#' || !python && strings.HasPrefix(data[start:], "//"):
			if end := strings.IndexByte(data[i:], '\n'); end >= 0 {
				i += end
			} else {
				i = len(data)
			}
			markAllowed(allowed, line, data[start:i])
			continue
		case !python && strings.HasPrefix(data[start:], "/*"):
			i++
			if end := strings.Index(data[i:], "*/"); end >= 0 {
				i += end + 2
			} else {
				i = len(data)
			}
			markAllowed(allowed, line, data[start:i])
			line += strings.Count(data[start:i], "\n")
			continue
		case c == '"' || c == '\'' || !python && c == '`':
			delim := data[start:i]
			if python && len(data)-start >= 3 && data[start+1] == c && data[start+2] == c {
				i += 2
				delim = data[start:i]
			}
			i = quotedEnd(data, i, delim, false)
			line += strings.Count(data[start:i], "\n")
			parts = append(parts, part{string(c), startLine})
			continue
		case !python && c == '/' && startsRegex(parts):
			i = quotedEnd(data, i, "/", true)
			parts = append(parts, part{"/literal/", startLine})
			continue
		case identByte(c):
			for i < len(data) && identByte(data[i]) {
				i++
			}
		}
		parts = append(parts, part{data[start:i], startLine})
	}
	return parts, allowed
}

func identByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '$' || c >= 128
}

func startsRegex(parts []part) bool {
	if len(parts) == 0 {
		return true
	}
	switch parts[len(parts)-1].text {
	case "=", "(", "[", ",", ":", ";", "{", "!", "&", "|", "?", "return", "case", ">":
		return true
	}
	return false
}

func quotedEnd(data string, i int, delim string, regex bool) int {
	class := false
	for i < len(data) {
		if (regex || len(delim) == 1 && delim != "`") && data[i] == '\n' {
			return i
		}
		if data[i] == '\\' && i+1 < len(data) {
			i += 2
			continue
		}
		if !class && strings.HasPrefix(data[i:], delim) {
			return i + len(delim)
		}
		if regex {
			switch data[i] {
			case ']':
				class = false
			case '[':
				class = true
			}
		}
		i++
	}
	return i
}
