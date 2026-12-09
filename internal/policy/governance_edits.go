package policy

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

type governanceReplacement struct {
	Old  *string `json:"old_string"`
	New  *string `json:"new_string"`
	All  bool    `json:"replace_all"`
	Op   string  `json:"op"`
	Diff string  `json:"diff"`
}

func governanceEditNotes(path string, raw []byte) string {
	var event struct {
		Tool  string `json:"tool_name"`
		Input struct {
			governanceReplacement
			Content  *string                 `json:"content"`
			Edits    []governanceReplacement `json:"edits"`
			Patch    string                  `json:"input"`
			AltPatch string                  `json:"_input"`
		} `json:"tool_input"`
	}
	if json.Unmarshal(raw, &event) != nil {
		return ""
	}
	in := event.Input
	switch event.Tool {
	case "Write", "write":
		if in.Content == nil {
			return ""
		}
		if before, ok := governanceFile(path); ok {
			return addedGovernanceContent(before, *in.Content)
		}
	case "Edit", "edit", "MultiEdit":
		edits := in.Edits
		if in.Old != nil && in.New != nil {
			edits = []governanceReplacement{in.governanceReplacement}
		}
		patch := in.Patch
		if patch == "" {
			patch = in.AltPatch
		}
		if len(edits) == 0 && patch == "" {
			return ""
		}
		before, ok := governanceFile(path)
		if !ok {
			return ""
		}
		after := before
		for _, edit := range edits {
			switch {
			case edit.Old != nil && edit.New != nil:
				n := 1
				if edit.All {
					n = -1
				}
				old, newText := *edit.Old, *edit.New
				if old == "" && after != "" {
					continue
				}
				if !strings.Contains(after, old) && strings.Contains(after, "\r\n") && strings.Contains(old, "\n") {
					normalized := strings.ReplaceAll(after, "\r\n", "\n")
					old = strings.ReplaceAll(old, "\r\n", "\n")
					if strings.Contains(normalized, old) {
						after = normalized
						newText = strings.ReplaceAll(newText, "\r\n", "\n")
					}
				}
				after = strings.Replace(after, old, newText, n)
			case edit.Op == "create":
				after = edit.Diff
			case edit.Op == "delete":
				after = ""
			case edit.Diff != "":
				after = governanceLineDiff(after, edit.Diff)
			}
		}
		if patch != "" {
			after = governancePatch(path, after, patch)
		}
		return addedGovernanceContent(before, after)
	}
	return ""
}

func governanceFile(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return "", errors.Is(err, os.ErrNotExist)
	}
	if !info.Mode().IsRegular() {
		return "", false
	}
	body, err := os.ReadFile(path)
	return string(body), err == nil
}

func governancePatch(path, before, patch string) string {
	lines := strings.Split(strings.ReplaceAll(patch, "\r\n", "\n"), "\n")
	for i, line := range lines {
		op, name := governancePatchHeader(line)
		if op == "" || !governanceSamePath(path, name) {
			continue
		}
		last := i + 1
		for last < len(lines) {
			if next, _ := governancePatchHeader(lines[last]); next != "" || lines[last] == "*** End Patch" {
				break
			}
			last++
		}
		body := lines[i+1 : last]
		switch op {
		case "hashline":
			return governanceHashline(before, body)
		case "add":
			var added []string
			for _, line := range body {
				if text, ok := strings.CutPrefix(line, "+"); ok {
					added = append(added, text)
				}
			}
			return strings.Join(added, "\n")
		case "update":
			return governanceLineDiff(before, strings.Join(body, "\n"))
		case "delete":
			return ""
		}
	}
	return before
}

var governanceHashlineHeader = regexp.MustCompile(`^\[(.*)#[0-9A-Fa-f]{4}\]$`)

func governancePatchHeader(line string) (string, string) {
	if match := governanceHashlineHeader.FindStringSubmatch(line); match != nil {
		return "hashline", match[1]
	}
	for _, entry := range [...]struct{ prefix, op string }{
		{"*** Add File: ", "add"}, {"*** Update File: ", "update"}, {"*** Delete File: ", "delete"},
	} {
		if name, ok := strings.CutPrefix(line, entry.prefix); ok {
			return entry.op, name
		}
	}
	return "", ""
}

func governanceSamePath(path, name string) bool {
	name = strings.TrimSpace(name)
	if n := len(name); n > 1 && (name[0] == '\'' || name[0] == '"') && name[n-1] == name[0] {
		name = name[1 : n-1]
	}
	name = filepath.Clean(name)
	return path == name || (!filepath.IsAbs(name) && strings.HasSuffix(path, "/"+name))
}

func governanceLineDiff(before, diff string) string {
	text := strings.Split(strings.ReplaceAll(before, "\r\n", "\n"), "\n")
	var old, newLines []string
	offset := 0
	apply := func() {
		if len(old) == 0 && len(newLines) == 0 {
			return
		}
		for i := offset; i+len(old) <= len(text); i++ {
			if slices.Equal(text[i:i+len(old)], old) {
				text = slices.Replace(text, i, i+len(old), newLines...)
				offset = i + len(newLines)
				break
			}
		}
		old, newLines = old[:0], newLines[:0]
	}
	for _, line := range strings.Split(strings.ReplaceAll(diff, "\r\n", "\n"), "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case '@':
			apply()
		case ' ':
			old = append(old, line[1:])
			newLines = append(newLines, line[1:])
		case '-':
			old = append(old, line[1:])
		case '+':
			newLines = append(newLines, line[1:])
		}
	}
	apply()
	return strings.Join(text, "\n")
}

type governanceLineEdit struct {
	start int
	end   int
	lines []string
}

var governanceHashlineOp = regexp.MustCompile(`^(PUT|CUT) ([<>]?)(\$|[0-9]+)(?:\.=(\d+)|(\*))?(?::|(?: @([\w-]+))?)$`)

func governanceHashline(before string, body []string) string {
	var original []string
	if before != "" {
		original = strings.Split(strings.TrimSuffix(strings.ReplaceAll(before, "\r\n", "\n"), "\n"), "\n")
	}
	var edits []governanceLineEdit
	var registers map[string][]string
	for i, line := range body {
		if line == "REM" {
			return ""
		}
		match := governanceHashlineOp.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		n, _ := strconv.Atoi(match[3])
		if match[3] == "$" {
			if match[1] != "PUT" || match[2] != ">" || match[4] != "" || match[5] != "" {
				continue
			}
			n = len(original)
		} else if n < 1 || n > len(original) {
			continue
		}
		start, end := n-1, n
		if match[4] != "" {
			end, _ = strconv.Atoi(match[4])
		} else if match[5] != "" {
			end = governanceHeadingEnd(original, start)
		}
		if end < n || end > len(original) {
			continue
		}
		switch match[2] {
		case "<":
			end = start
		case ">":
			start = end
		}
		var replacement []string
		if match[1] == "PUT" && strings.HasSuffix(line, ":") {
			for _, row := range body[i+1:] {
				text, ok := strings.CutPrefix(row, "+")
				if !ok {
					break
				}
				replacement = append(replacement, text)
			}
		} else if match[1] == "CUT" {
			if registers == nil {
				registers = make(map[string][]string)
			}
			registers[match[6]] = original[start:end]
		} else {
			replacement = registers[match[6]]
		}
		edits = append(edits, governanceLineEdit{start, end, replacement})
	}
	sort.SliceStable(edits, func(i, j int) bool {
		if edits[i].start == edits[j].start {
			return edits[i].end < edits[j].end
		}
		return edits[i].start < edits[j].start
	})
	offset := 0
	var out strings.Builder
	for _, edit := range edits {
		if edit.start < offset {
			continue
		}
		for _, lines := range [2][]string{original[offset:edit.start], edit.lines} {
			for _, line := range lines {
				out.WriteString(line)
				out.WriteByte('\n')
			}
		}
		offset = edit.end
	}
	for _, line := range original[offset:] {
		out.WriteString(line)
		out.WriteByte('\n')
	}
	return out.String()
}

func governanceHeadingEnd(lines []string, start int) int {
	headingLevel := func(line string) int {
		line = strings.TrimLeft(line, " ")
		level := len(line) - len(strings.TrimLeft(line, "#"))
		if level >= 1 && level <= 6 && (level == len(line) || line[level] == ' ' || line[level] == '\t') {
			return level
		}
		return 0
	}
	level := headingLevel(lines[start])
	if level == 0 {
		return start + 1
	}
	for n := start + 1; n < len(lines); n++ {
		if next := headingLevel(lines[n]); next != 0 && next <= level {
			return n
		}
	}
	return len(lines)
}
