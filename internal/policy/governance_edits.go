package policy

import (
	"encoding/binary"
	"math/bits"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

func governanceEditNotes(path string, raw []byte) string {
	before, after, _ := rebuildEdit(path, raw, rebuildPreview, nil)
	return addedGovernanceContent(before, after)
}

type rebuildSection struct {
	op, source, moveTo, tag string
	body                    []string
}

type rebuildOrigin struct {
	path, text string
}

func rebuildPatch(path, cwd string, file rebuildFile, patch string, preview bool, origin *rebuildOrigin) (string, bool) {
	patch = strings.ReplaceAll(patch, "\r\n", "\n")
	if !preview {
		patch = strings.Trim(patch, "\n")
		first, _, _ := strings.Cut(patch, "\n")
		last := patch[strings.LastIndexByte(patch, '\n')+1:]
		if kind, _, _ := rebuildPatchHeader(first); kind != "hashline" &&
			(strings.TrimSpace(first) != "*** Begin Patch" || strings.TrimSpace(last) != "*** End Patch") {
			return file.text, false
		}
	}
	section, destination, ok := selectRebuildSection(path, cwd, strings.Split(patch, "\n"), preview)
	if !ok {
		return file.text, false
	}
	target := file
	if section.moveTo != "" {
		if preview && !destination {
			return "", true
		}
		if destination {
			source := resolveRebuildPath(cwd, section.source)
			if !preview {
				source = ompEditTargetPath(cwd, section.source)
			}
			if source == "" || !preview && file.exists {
				return file.text, false
			}
			target, ok = readRebuildFile(source)
			if !ok || !preview && (!target.exists || !target.rebuildable()) {
				return file.text, false
			}
			if origin != nil {
				origin.path, origin.text = source, target.text
			}
		}
		if !preview {
			if section.op == "update" && !strings.HasPrefix(section.body[0], "*** Move to: ") {
				return file.text, false
			}
			prefix := "MV "
			if section.op == "update" {
				prefix = "*** Move to: "
			}
			for i, line := range section.body {
				if strings.HasPrefix(line, prefix) {
					section.body = slices.Delete(section.body, i, i+1)
					break
				}
			}
		}
	}
	var after string
	switch section.op {
	case "hashline":
		if !preview {
			tag, _ := strconv.ParseUint(section.tag, 16, 16)
			if section.tag == "" || !target.exists || uint16(tag) != hashlineSnapshotTag(target.text) {
				return file.text, false
			}
		}
		if len(section.body) == 0 && section.moveTo != "" && !preview {
			after, ok = target.text, true
		} else {
			after, ok = rebuildHashline(target.text, section.body, preview)
		}
	case "add":
		if !preview && target.exists {
			return file.text, false
		}
		var added []string
		for _, line := range section.body {
			if text, cut := strings.CutPrefix(line, "+"); cut {
				added = append(added, text)
			} else if !preview && strings.TrimSpace(line) != "" {
				return file.text, false
			}
		}
		after = strings.Join(added, "\n")
		if !preview {
			after = patchCreateText(after)
		}
	case "update":
		if !preview && !target.exists {
			return file.text, false
		}
		if len(section.body) == 0 && section.moveTo != "" && !preview {
			after, ok = target.text, true
		} else {
			after, ok = rebuildLineDiff(target.text, strings.Join(section.body, "\n"), true, preview)
		}
	case "delete":
		if !preview && (!target.exists || strings.TrimSpace(strings.Join(section.body, "\n")) != "") {
			return file.text, false
		}
	}
	if section.moveTo != "" && !destination && !preview {
		return "", ok
	}
	return after, ok
}

var magicFileHeader = regexp.MustCompile(`^# +(\S.*?)\s*$`)

func magicMarkerText(patch, path, cwd string) (string, bool) {
	first, _, _ := strings.Cut(strings.TrimLeftFunc(patch, unicode.IsSpace), "\n")
	if !magicFileHeader.MatchString(first) {
		return "", false
	}
	var out strings.Builder
	fenced, matching := false, false
	for patch != "" {
		var line string
		line, patch, _ = strings.Cut(patch, "\n")
		if !fenced {
			if header := magicFileHeader.FindStringSubmatch(line); header != nil {
				matching = ompEditTargetPath(cwd, header[1]) == path
				continue
			}
		}
		if strings.HasPrefix(strings.TrimLeftFunc(line, unicode.IsSpace), "```") {
			fenced = !fenced
		}
		if matching && strings.Contains(line, "gate:allow-") {
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	return out.String(), true
}

func selectRebuildSection(path, cwd string, lines []string, preview bool) (rebuildSection, bool, bool) {
	var selected rebuildSection
	var destination, unique bool
	best := noRebuildPathMatch
	found := visitRebuildSections(lines, preview, func(section rebuildSection) {
		for idx, name := range [2]string{section.source, section.moveTo} {
			rank := rebuildPathMatch(path, cwd, name, preview)
			switch {
			case rank > best:
				selected, destination, unique, best = section, idx == 1, true, rank
			case rank != noRebuildPathMatch && rank == best:
				unique = false
			}
		}
	})
	return selected, destination, unique && found
}

func visitRebuildSections(lines []string, preview bool, visit func(rebuildSection)) bool {
	for i := 0; i < len(lines); {
		op, name, tag := rebuildPatchHeader(lines[i])
		i++
		if op == "end" {
			break
		}
		if op == "" {
			continue
		}
		source := strings.TrimSpace(name)
		if preview {
			source = cleanRebuildPath(name)
		}
		section := rebuildSection{op: op, source: source, tag: tag}
		start := i
		movePrefix := ""
		switch op {
		case "hashline":
			movePrefix = "MV "
		case "update":
			movePrefix = "*** Move to: "
		}
		for ; i < len(lines); i++ {
			if next, _, _ := rebuildPatchHeader(lines[i]); next != "" {
				break
			}
			if movePrefix != "" {
				if dest, ok := strings.CutPrefix(strings.TrimSpace(lines[i]), movePrefix); ok {
					if !preview && section.moveTo != "" {
						return false
					}
					section.moveTo = strings.TrimSpace(dest)
					if preview || op == "hashline" {
						section.moveTo = cleanRebuildPath(dest)
					}
				}
			}
		}
		section.body = lines[start:i]
		visit(section)
	}
	return true
}

var (
	rebuildHashlineHeader = regexp.MustCompile(`^\[(?:(.+)#([0-9A-Fa-f]{4})|(.+))\]$`)
	rebuildApplyHeader    = regexp.MustCompile(`^\*\*\*[ \t]+(Add|Update|Delete)[ \t]+File:[ \t]*(.+)$`)
)

func rebuildPatchHeader(line string) (string, string, string) {
	line = strings.TrimSpace(line)
	if line == "*** End Patch" {
		return "end", "", ""
	}
	if match := rebuildHashlineHeader.FindStringSubmatch(line); match != nil {
		if match[1] == "" {
			return "hashline", match[3], ""
		}
		return "hashline", match[1], match[2]
	}
	if match := rebuildApplyHeader.FindStringSubmatch(line); match != nil {
		return strings.ToLower(match[1]), match[2], ""
	}
	return "", "", ""
}

func cleanRebuildPath(name string) string {
	name = strings.TrimSpace(name)
	if n := len(name); n > 1 && (name[0] == '\'' || name[0] == '"') && name[n-1] == name[0] {
		name = name[1 : n-1]
	}
	if name == "" {
		return ""
	}
	return filepath.Clean(name)
}

func resolveRebuildPath(cwd, name string) string {
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	if name != "" && filepath.IsAbs(cwd) {
		return filepath.Join(cwd, name)
	}
	return ""
}

func FileURLPath(name string) string {
	name = strings.TrimPrefix(name, "@")
	if len(name) < 7 || !strings.EqualFold(name[:7], "file://") {
		return ""
	}
	u, err := url.Parse(name)
	if err != nil || u.User != nil || u.Host != "" && !strings.EqualFold(u.Host, "localhost") ||
		!filepath.IsAbs(u.Path) || strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") {
		return ""
	}
	return u.Path
}

var windowsDrivePath = regexp.MustCompile(`^[A-Za-z]:[/\\]`)
var ompColonAlias = regexp.MustCompile(`^(?:[/\\~]|\.\.?[/\\]|[A-Za-z]:)`)

func WriteTargetPath(cwd, name string) string {
	if path := FileURLPath(name); path != "" {
		name = path
	}
	path, _ := readlinkF(resolveRebuildPath(cwd, name))
	return path
}

func ompEditTargetPath(cwd, name string) string {
	if path, ok := strings.CutPrefix(name, ":"); ok && ompColonAlias.MatchString(path) {
		name = path
	}
	if path, ok := strings.CutPrefix(name, "@"); ok && (strings.HasPrefix(path, "/") || strings.HasPrefix(path, "\\") ||
		path == "~" || strings.HasPrefix(path, "~/") || windowsDrivePath.MatchString(path)) {
		name = path
	}
	name = strings.Map(func(ch rune) rune {
		if ch == '\u00a0' || ch >= '\u2000' && ch <= '\u200a' || ch == '\u202f' || ch == '\u205f' || ch == '\u3000' {
			return ' '
		}
		return ch
	}, name)
	if strings.HasPrefix(name, "~") {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		if strings.HasPrefix(name, "~\\") {
			name = home + name[1:]
		} else {
			name = filepath.Join(home, name[1:])
		}
	}
	if os.Getenv("WSL_INTEROP") != "" || os.Getenv("WSL_DISTRO_NAME") != "" {
		drive := strings.TrimSpace(name)
		if windowsDrivePath.MatchString(drive) {
			tail := filepath.Clean("/" + strings.ReplaceAll(drive[3:], "\\", "/"))
			name = filepath.Join("/mnt", strings.ToLower(drive[:1]), tail)
		}
	}
	return WriteTargetPath(cwd, name)
}

const (
	noRebuildPathMatch = iota
	suffixRebuildPathMatch
	exactRebuildPathMatch
)

func rebuildPathMatch(path, cwd, name string, preview bool) int {
	switch {
	case name == "":
		return noRebuildPathMatch
	case !preview && ompEditTargetPath(cwd, name) == path, preview && resolveRebuildPath(cwd, name) == path:
		return exactRebuildPathMatch
	case preview && !filepath.IsAbs(name) && strings.HasSuffix(path, "/"+name):
		return suffixRebuildPathMatch
	default:
		return noRebuildPathMatch
	}
}

var (
	numberedPatchHunk = regexp.MustCompile(`^@@\s+-([0-9]+)(?:,[0-9]+)?\s+\+[0-9]+(?:,[0-9]+)?\s+@@(?:\s+(.*))?$`)
	lineHintPatchHunk = regexp.MustCompile(`^lines?\s+([0-9]+)(?:-[0-9]+)?(?:\s+@@)?$`)
)

func rebuildLineDiff(before, diff string, applyPatch, preview bool) (string, bool) {
	diff = strings.ReplaceAll(diff, "\r\n", "\n")
	source := strings.ReplaceAll(before, "\r\n", "\n")
	trailing := strings.HasSuffix(source, "\n")
	if !preview {
		source = strings.TrimSuffix(source, "\n")
		diff = strings.Trim(diff, "\n")
		if diff == "" {
			return before, false
		}
	}
	var text []string
	if preview || before != "" {
		text = strings.Split(source, "\n")
	}
	var old, newLines, anchors []string
	offset, delta, hint, applied := 0, 0, 0, 0
	eof := false
	apply := func() bool {
		if len(old) == 0 && len(newLines) == 0 {
			return true
		}
		at := offset
		if hint != 0 {
			if hint-1 > len(text)-delta {
				return false
			}
			at = max(at, hint-1+delta)
		}
		for _, anchor := range anchors {
			if at > len(text) {
				return false
			}
			i := slices.Index(text[at:], anchor)
			if i < 0 || !applyPatch && slices.Contains(text[at+i+1:], anchor) {
				return false
			}
			at += i + 1
		}
		end := len(text) - len(old)
		if !applyPatch && len(anchors) != 0 && len(old) != 0 && at > offset && old[0] == anchors[len(anchors)-1] {
			at--
		}
		if !preview && eof && len(old) != 0 {
			if end < at {
				return false
			}
			at = end
		}
		if !preview && len(old) == 0 && hint == 0 && len(anchors) == 0 {
			at = end
			if !applyPatch && end > 0 && text[end-1] == "" {
				at--
			}
			if at < offset {
				return false
			}
		}
		found := -1
		for i := at; i <= end; i++ {
			if slices.Equal(text[i:i+len(old)], old) {
				if found >= 0 {
					return false
				}
				found = i
				if preview || applyPatch || len(old) == 0 || hint != 0 && found == at {
					break
				}
			}
		}
		if found >= 0 {
			text = slices.Replace(text, found, found+len(old), newLines...)
			offset = found + len(newLines)
			delta += len(newLines) - len(old)
			applied++
		}
		old, newLines, anchors = old[:0], newLines[:0], anchors[:0]
		hint, eof = 0, false
		return preview || found >= 0
	}
	lines := strings.Split(diff, "\n")
	for i, line := range lines {
		if line == "" {
			if preview || i+1 < len(lines) && strings.HasPrefix(lines[i+1], "@@") {
				continue
			}
			line = " "
		}
		if !preview && (strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ") ||
			strings.HasPrefix(line, "diff --git ") || strings.HasPrefix(line, "index ")) {
			continue
		}
		switch line[0] {
		case '@':
			if !strings.HasPrefix(line, "@@") && !preview || !apply() {
				return before, false
			}
			if !preview {
				header := strings.TrimSpace(line[2:])
				if m := numberedPatchHunk.FindStringSubmatch(line); m != nil {
					hint, _ = strconv.Atoi(m[1])
					if hint < 1 {
						return before, false
					}
					if m[2] != "" {
						anchors = append(anchors, m[2])
					}
				} else if m := lineHintPatchHunk.FindStringSubmatch(header); m != nil {
					hint, _ = strconv.Atoi(m[1])
					if hint < 1 {
						return before, false
					}
				} else {
					switch header {
					case "", "@@":
					case "top of file", "start of file", "beginning of file":
						hint = 1
					default:
						anchors = append(anchors, header)
					}
				}
			}
		case ' ':
			old = append(old, line[1:])
			newLines = append(newLines, line[1:])
		case '-':
			old = append(old, line[1:])
		case '+':
			newLines = append(newLines, line[1:])
		default:
			if !preview {
				if strings.TrimRightFunc(line, unicode.IsSpace) != "*** End of File" {
					old = append(old, line)
					newLines = append(newLines, line)
					continue
				}
				if len(old) == 0 && len(newLines) == 0 {
					return before, false
				}
				eof = true
				if !apply() {
					return before, false
				}
			}
		}
	}
	if !apply() || !preview && applied == 0 {
		return before, false
	}
	after := strings.Join(text, "\n")
	if !preview && trailing && (len(text) != 0 || !applyPatch) {
		after += "\n"
	}
	return after, true
}

type rebuildLineEdit struct {
	start int
	end   int
	order int
	lines []string
}

var rebuildHashlineOp = regexp.MustCompile(`^(PUT|CUT) ([<>]?)(\$|[0-9]+)(?:\.=(\d+)|(\*))?(?::|(?: @([\w-]+))?)$`)

func rebuildHashline(before string, body []string, preview bool) (string, bool) {
	var original []string
	trailing := strings.HasSuffix(before, "\n")
	if before != "" {
		original = strings.Split(strings.TrimSuffix(strings.ReplaceAll(before, "\r\n", "\n"), "\n"), "\n")
	}
	var edits []rebuildLineEdit
	var registers map[string][]string
	var pendingAnonymous int
	for i := 0; i < len(body); i++ {
		line := body[i]
		if strings.TrimRightFunc(line, unicode.IsSpace) == "REM" {
			if !preview && strings.TrimSpace(strings.Join(body[i+1:], "\n")) != "" {
				return before, false
			}
			return "", true
		}
		if !preview {
			line = strings.TrimRightFunc(line, unicode.IsSpace)
			if line == "" {
				continue
			}
		}
		match := rebuildHashlineOp.FindStringSubmatch(line)
		if match == nil {
			if !preview {
				return before, false
			}
			continue
		}
		colon, gap := strings.HasSuffix(line, ":"), match[2] != ""
		if !preview && (match[5] != "" ||
			match[1] == "CUT" && (gap || colon || match[4] == "") ||
			match[1] == "PUT" && (gap == (match[4] != "") || !gap && !colon && match[6] == "")) {
			return before, false
		}
		n, _ := strconv.Atoi(match[3])
		start, end, order := n-1, n, 1
		switch {
		case match[3] == "$" && match[1] == "PUT" && match[2] == ">" && match[4] == "" && match[5] == "":
			start, end, order = len(original), len(original), 2
		case !preview && n == 1 && match[2] == "<" && len(original) == 0:
			start, end = 0, 0
		case n < 1 || n > len(original):
			if !preview {
				return before, false
			}
			continue
		default:
			if match[4] != "" {
				end, _ = strconv.Atoi(match[4])
			} else if match[5] != "" {
				end = governanceHeadingEnd(original, start)
			}
			if end < n || end > len(original) {
				if !preview {
					return before, false
				}
				continue
			}
			switch match[2] {
			case "<":
				end = start
			case ">":
				start, order = end, 0
			}
		}
		var replacement []string
		if match[1] == "PUT" && colon {
			for i+1 < len(body) {
				text, ok := strings.CutPrefix(body[i+1], "+")
				if !ok {
					break
				}
				replacement = append(replacement, text)
				i++
			}
			if !preview && len(replacement) == 0 {
				return before, false
			}
		} else if match[1] == "CUT" {
			if registers == nil {
				registers = make(map[string][]string)
			}
			registers[match[6]] = original[start:end]
			if match[6] == "" {
				pendingAnonymous++
			}
		} else {
			var found bool
			replacement, found = registers[match[6]]
			if !preview {
				if !found || match[6] == "" && pendingAnonymous > 1 {
					return before, false
				}
				if match[6] == "" {
					pendingAnonymous = 0
				}
			}
		}
		edits = append(edits, rebuildLineEdit{start, end, order, replacement})
	}
	if !preview && len(edits) == 0 {
		return before, false
	}
	sort.SliceStable(edits, func(i, j int) bool {
		a, b := edits[i], edits[j]
		if a.start != b.start {
			return a.start < b.start
		}
		if a.end != b.end {
			return a.end < b.end
		}
		return !preview && a.order < b.order
	})
	offset := 0
	var out strings.Builder
	var wroteLine bool
	writeLines := func(lines []string) {
		for _, line := range lines {
			if wroteLine {
				out.WriteByte('\n')
			}
			out.WriteString(line)
			wroteLine = true
		}
	}
	for _, edit := range edits {
		if edit.start < offset {
			if !preview {
				return before, false
			}
			continue
		}
		writeLines(original[offset:edit.start])
		writeLines(edit.lines)
		offset = edit.end
	}
	writeLines(original[offset:])
	if wroteLine && (trailing || preview) {
		out.WriteByte('\n')
	}
	return out.String(), true
}

func hashlineSnapshotTag(text string) uint16 {
	const (
		p1 uint32 = 2654435761
		p2 uint32 = 2246822519
		p3 uint32 = 3266489917
		p4 uint32 = 668265263
		p5 uint32 = 374761393
	)
	text = hashlineNormalizedText(text)
	input := text
	word := func(s string) uint32 {
		return binary.LittleEndian.Uint32([]byte(s[:4]))
	}
	h := p5
	if len(input) >= 16 {
		v1, v2, v3, v4 := p1, p2, uint32(0), uint32(0)
		v1 += p2
		v4 -= p1
		for len(input) >= 16 {
			v1 = bits.RotateLeft32(v1+word(input)*p2, 13) * p1
			v2 = bits.RotateLeft32(v2+word(input[4:])*p2, 13) * p1
			v3 = bits.RotateLeft32(v3+word(input[8:])*p2, 13) * p1
			v4 = bits.RotateLeft32(v4+word(input[12:])*p2, 13) * p1
			input = input[16:]
		}
		h = bits.RotateLeft32(v1, 1) + bits.RotateLeft32(v2, 7) + bits.RotateLeft32(v3, 12) + bits.RotateLeft32(v4, 18)
	}
	h += uint32(len(text))
	for len(input) >= 4 {
		h = bits.RotateLeft32(h+word(input)*p3, 17) * p4
		input = input[4:]
	}
	for i := range len(input) {
		h = bits.RotateLeft32(h+uint32(input[i])*p5, 11) * p1
	}
	h = (h ^ (h >> 15)) * p2
	h = (h ^ (h >> 13)) * p3
	return uint16(h ^ (h >> 16))
}

func hashlineNormalizedText(text string) string {
	var out strings.Builder
	start := 0
	for at := 0; at < len(text); {
		line, _, _ := strings.Cut(text[at:], "\n")
		last := len(strings.TrimRight(line, " \t\r"))
		if last < len(line) {
			out.WriteString(text[start : at+last])
			start = at + len(line)
		}
		at += len(line) + 1
	}
	if start == 0 {
		return text
	}
	out.WriteString(text[start:])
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
