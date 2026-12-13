package policy

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type rebuildReplacement struct {
	Old    *string `json:"old_string"`
	New    *string `json:"new_string"`
	All    bool    `json:"replace_all"`
	Op     string  `json:"op"`
	Diff   *string `json:"diff"`
	Rename string  `json:"rename"`
}

type rebuildFile struct {
	text   string
	exists bool
}

type rebuildEvent struct {
	Tool     string `json:"tool_name"`
	Cwd      string `json:"cwd"`
	Resolved bool   `json:"substrate_resolved_target"`
	Input    struct {
		rebuildReplacement
		Cwd             string               `json:"cwd"`
		Path            string               `json:"path"`
		FilePath        string               `json:"file_path"`
		Content         *string              `json:"content"`
		Edits           []rebuildReplacement `json:"edits"`
		Patch           string               `json:"input"`
		AltPatch        string               `json:"_input"`
		NewSource       *string              `json:"new_source"`
		HashlineDisplay bool                 `json:"hashline_display"`
	} `json:"tool_input"`
}

func RebuildEdit(path string, raw []byte) (before, after, renameSource string, certain bool) {
	var origin rebuildOrigin
	before, after, certain = rebuildEdit(path, raw, false, &origin)
	return before, after, origin.path, certain
}

func rebuildEdit(path string, raw []byte, preview bool, origin *rebuildOrigin) (before, after string, certain bool) {
	var event rebuildEvent
	if json.Unmarshal(raw, &event) != nil {
		return "", "", false
	}
	in := event.Input
	write := event.Tool == "Write" || event.Tool == "write"
	switch event.Tool {
	case "Write", "write", "Edit", "edit", "MultiEdit":
	case "apply_patch":
		if preview {
			return "", "", false
		}
	default:
		return "", "", false
	}
	cwd := event.Cwd
	if !preview {
		cwd = EffectiveCwd(cwd, in.Cwd)
		if absolute := WriteTargetPath(cwd, path); absolute != "" {
			path = absolute
		}
	}
	file, readable := readRebuildFile(path)
	before = file.text
	if !readable || !preview && !file.rebuildable() {
		return before, before, false
	}
	declared := in.FilePath
	ompOperand := (event.Tool == "write" || event.Tool == "edit") && in.Path != ""
	if ompOperand {
		declared = in.Path
	}
	source := resolveRebuildPath(cwd, declared)
	if !preview {
		if ompOperand && !event.Resolved {
			source = ompEditTargetPath(cwd, declared)
		} else {
			source = WriteTargetPath(cwd, declared)
		}
	}
	if write {
		if in.Content == nil || !preview && source != "" && source != path {
			return before, before, false
		}
		if !preview && event.Tool == "write" && in.HashlineDisplay {
			after, certain := rebuildOMPWrite(*in.Content)
			return before, after, certain
		}
		return before, *in.Content, true
	}

	patch := in.Patch
	if patch == "" {
		patch = in.AltPatch
	}
	edits := in.Edits
	if in.Old != nil && in.New != nil {
		if !preview && len(edits) != 0 {
			return before, before, false
		}
		edits = []rebuildReplacement{in.rebuildReplacement}
	}
	if patch != "" {
		if !preview && len(edits) != 0 {
			return before, before, false
		}
		if !preview && event.Tool == "edit" {
			if changed, sloppy, ok := rebuildSloppy(path, cwd, before, patch); sloppy {
				return before, changed, ok
			}
		}
	} else if len(edits) == 0 || event.Tool == "apply_patch" {
		return before, before, false
	}
	target := file
	var move string
	if !preview {
		for _, edit := range edits {
			if edit.Rename == "" {
				continue
			}
			dest := ompEditTargetPath(cwd, edit.Rename)
			if dest == "" || move != "" && dest != move {
				return before, before, false
			}
			move = dest
		}
		if move == "" {
			if patch == "" && source != "" && source != path {
				return before, before, false
			}
		} else {
			if source == "" || source == move || path != move && path != source {
				return before, before, false
			}
			if path == move {
				if file.exists {
					return before, before, false
				}
				target, readable = readRebuildFile(source)
				if !readable || !target.exists || !target.rebuildable() {
					return before, before, false
				}
				origin.path, before = source, target.text
			}
		}
	}
	for _, edit := range edits {
		var ok bool
		target, ok = rebuildOneEdit(target, edit, event.Tool != "edit", preview)
		if !preview && !ok {
			return before, before, false
		}
	}
	if patch != "" {
		after, certain = rebuildPatch(path, cwd, target, patch, preview, origin)
		if origin != nil && origin.path != "" {
			before = origin.text
		}
		return before, after, certain
	}
	if move != "" && path != move {
		return before, "", true
	}
	return before, target.text, true
}

func readRebuildFile(path string) (rebuildFile, bool) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return rebuildFile{}, true
	}
	if err != nil || !info.Mode().IsRegular() {
		return rebuildFile{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return rebuildFile{}, false
	}
	return rebuildFile{text: string(data), exists: true}, true
}

func (f rebuildFile) rebuildable() bool {
	return !strings.Contains(f.text, "\r\n") && !strings.HasPrefix(f.text, "\uFEFF") && utf8.ValidString(f.text)
}

func rebuildOneEdit(file rebuildFile, edit rebuildReplacement, claude, preview bool) (rebuildFile, bool) {
	if edit.Old != nil && edit.New != nil {
		old, next := *edit.Old, *edit.New
		if !preview && claude && next == "" {
			return file, false
		}
		if old == "" {
			if file.text != "" || !preview && !claude {
				return file, false
			}
			return rebuildFile{text: next, exists: true}, true
		}
		if preview && !strings.Contains(file.text, old) && strings.Contains(file.text, "\r\n") && strings.Contains(old, "\n") {
			normalized := strings.ReplaceAll(file.text, "\r\n", "\n")
			old = strings.ReplaceAll(old, "\r\n", "\n")
			if strings.Contains(normalized, old) {
				file.text = normalized
				next = strings.ReplaceAll(next, "\r\n", "\n")
			}
		}
		pos := strings.Index(file.text, old)
		if pos < 0 || !preview && !edit.All && strings.Contains(file.text[pos+len(old):], old) {
			return file, false
		}
		n := 1
		if edit.All {
			n = -1
		}
		file.text = strings.Replace(file.text, old, next, n)
		return file, true
	}
	if !preview && (claude || edit.Old != nil || edit.New != nil) {
		return file, false
	}
	if edit.Op == "delete" {
		return rebuildFile{}, file.exists
	}
	diff := ""
	if edit.Diff != nil {
		diff = *edit.Diff
	}
	if edit.Op == "create" {
		if !preview {
			if edit.Diff == nil {
				return file, false
			}
			diff = patchCreateText(diff)
		}
		return rebuildFile{text: diff, exists: true}, true
	}
	if !preview && (!file.exists || edit.Op != "" && edit.Op != "update") || diff == "" {
		return file, false
	}
	text, ok := rebuildLineDiff(file.text, diff, false, preview)
	file.text = text
	return file, ok
}

func patchCreateText(diff string) string {
	diff = strings.ReplaceAll(diff, "\r\n", "\n")
	rows := strings.Split(diff, "\n")
	prefixed := true
	for _, row := range rows {
		if row != "" && !strings.HasPrefix(row, "+") {
			prefixed = false
			break
		}
	}
	if prefixed {
		for i, row := range rows {
			if text, ok := strings.CutPrefix(row, "+"); ok {
				rows[i] = strings.TrimPrefix(text, " ")
			}
		}
		diff = strings.Join(rows, "\n")
	}
	if !strings.HasSuffix(diff, "\n") {
		diff += "\n"
	}
	return diff
}

var editMarker = regexp.MustCompile(`\bgate:allow-[\w-]+`)

type MarkerEditText struct {
	Before, After, Op                  string
	Whole, Precise, IsInstruction, All bool
}

func MarkerInstructionTokens(text string) []string {
	var out []string
	for _, token := range editMarker.FindAllString(text, -1) {
		if token != "gate:allow-skip" && !slices.Contains(out, token) {
			out = append(out, token)
		}
	}
	return out
}

func UncertainMarkerEdits(path string, raw []byte, before string) []MarkerEditText {
	var event rebuildEvent
	if json.Unmarshal(raw, &event) != nil {
		return nil
	}
	var out []MarkerEditText
	add := func(edit MarkerEditText) {
		if strings.Contains(edit.After, "gate:allow-") {
			out = append(out, edit)
		}
	}
	in := event.Input
	deletes := func(edit rebuildReplacement) bool { return edit.New != nil && *edit.New == "" }
	project := deletes(in.rebuildReplacement) || slices.ContainsFunc(in.Edits, deletes)
	projected := rebuildFile{text: before}
	replace := func(edit rebuildReplacement) {
		if edit.Old == nil || edit.New == nil {
			return
		}
		if *edit.New != "" {
			add(MarkerEditText{Before: *edit.Old, After: *edit.New, Op: "replace", All: edit.All})
		}
		if project {
			projected, project = rebuildOneEdit(projected, edit, false, false)
		}
	}
	switch event.Tool {
	case "Write", "write":
		if in.Content != nil && strings.Contains(*in.Content, "gate:allow-") {
			out = append(out, MarkerEditText{Before: before, After: *in.Content, Whole: true})
		}
	case "NotebookEdit":
		if in.NewSource != nil {
			add(MarkerEditText{After: *in.NewSource})
		}
	case "Edit", "MultiEdit", "edit", "apply_patch":
		cwd := EffectiveCwd(event.Cwd, in.Cwd)
		patch := in.Patch
		if patch == "" {
			patch = in.AltPatch
		}
		if patch != "" && strings.Contains(patch, "gate:allow-") {
			if sloppy, _ := visitSloppyEdits(patch, func(file, op, old, next string, _ bool) bool {
				if ompEditTargetPath(cwd, file) == path {
					add(MarkerEditText{Before: old, After: next, Op: op})
				}
				return true
			}); sloppy {
				break
			}
			if text, magic := magicMarkerText(patch, path, cwd); magic {
				if text != "" {
					out = append(out, MarkerEditText{After: text, IsInstruction: true})
				}
				break
			}
			rows := strings.Split(strings.TrimPrefix(patch, "\uFEFF"), "\n")
			visitRebuildSections(rows, false, func(section rebuildSection) {
				if section.moveTo != "" && ompEditTargetPath(cwd, section.moveTo) != path ||
					section.moveTo == "" && ompEditTargetPath(cwd, section.source) != path {
					return
				}
				if section.op == "hashline" {
					add(MarkerEditText{After: hashlineEditText(section.body)})
				} else {
					old, next := editDiffText(section.body)
					add(MarkerEditText{Before: old, After: next})
				}
			})
		}
		replace(in.rebuildReplacement)
		for _, edit := range in.Edits {
			if edit.Rename != "" && ompEditTargetPath(cwd, edit.Rename) != path {
				continue
			}
			if edit.New != nil && edit.Old != nil {
				replace(edit)
			} else if edit.Diff != nil && strings.Contains(*edit.Diff, "gate:allow-") {
				if edit.Op == "create" {
					add(MarkerEditText{After: patchCreateText(*edit.Diff)})
				} else {
					old, next := editDiffText(strings.Split(*edit.Diff, "\n"))
					add(MarkerEditText{Before: old, After: next})
				}
			}
		}
		if project && strings.Contains(projected.text, "gate:allow-") {
			out = append(out, MarkerEditText{Before: before, After: projected.text, Whole: true, Precise: true})
		}
	}
	return out
}

func editDiffText(rows []string) (string, string) {
	var old, next strings.Builder
	for _, row := range rows {
		if len(row) < 2 || strings.HasPrefix(row, "+++ ") || strings.HasPrefix(row, "--- ") {
			continue
		}
		switch row[0] {
		case '+':
			next.WriteString(row[1:])
			next.WriteByte('\n')
		case '-':
			old.WriteString(row[1:])
			old.WriteByte('\n')
		}
	}
	return old.String(), next.String()
}

var (
	bareHashlineRange   = regexp.MustCompile(`^[1-9][0-9]*[\s.=\-…]+[1-9][0-9]*\s*:$`)
	hashlineSnapshotRow = regexp.MustCompile(`^[1-9][0-9]*[:|]`)
	hashlineBullet      = regexp.MustCompile(`^-\x20\S`)
)

func hashlineEditText(rows []string) string {
	var text, bullets strings.Builder
	body, explicit, explicitBullet, nonBulletMinus := false, false, false, false
	flush := func() {
		if !nonBulletMinus && (!explicit || explicitBullet) {
			text.WriteString(bullets.String())
		}
		bullets.Reset()
		explicit, explicitBullet, nonBulletMinus = false, false, false
	}
	for _, row := range rows {
		line := strings.TrimSpace(row)
		switch {
		case strings.HasPrefix(line, "PUT "), strings.HasPrefix(line, "CUT "), strings.HasPrefix(line, "MV "), line == "REM", bareHashlineRange.MatchString(line):
			flush()
			body = strings.HasPrefix(line, "PUT ") && strings.HasSuffix(line, ":") || bareHashlineRange.MatchString(line)
		case strings.HasPrefix(row, "+"):
			explicit = true
			explicitBullet = explicitBullet || hashlineBullet.MatchString(strings.TrimLeftFunc(row[1:], unicode.IsSpace))
			text.WriteString(row[1:])
			text.WriteByte('\n')
		case body && strings.HasPrefix(line, "-"):
			if hashlineBullet.MatchString(line) {
				bullets.WriteString(row)
				bullets.WriteByte('\n')
			} else {
				nonBulletMinus = true
			}
		case body || hashlineSnapshotRow.MatchString(line):
			text.WriteString(row)
			text.WriteByte('\n')
		}
	}
	flush()
	return text.String()
}

var (
	ompNumberedRow  = regexp.MustCompile(`^(?:>>>(?:\s|\x{0085})*|>>(?:\s|\x{0085})*)?(?:[+*-](?:\s|\x{0085})*)?([0-9]+)[:|]`)
	ompStrictHeader = regexp.MustCompile(`^\[[^#\r\n]+#[0-9A-Fa-f]{4}\]$`)
	ompLooseHeader  = regexp.MustCompile(`^\[[^#\r\n]+#[^ \t\r\n]*\]$`)
	ompElidedRange  = regexp.MustCompile(`^[1-9][0-9]*\s*-\s*[1-9][0-9]*:.*(?:…|\.\.\.)`)
)

func rebuildOMPWrite(text string) (string, bool) {
	rows := strings.Split(text, "\n")
	if stripped, ok := stripOMPNumberedRows(rows); ok {
		for _, row := range rows {
			if ompLooseHeader.MatchString(strings.TrimSpace(row)) {
				return stripped, true
			}
		}
		return text, false
	}
	for i, row := range rows {
		row = strings.TrimSpace(row)
		if row == "" {
			continue
		}
		if ompLooseHeader.MatchString(row) {
			rows = slices.Delete(rows, i, i+1)
			if stripped, ok := stripOMPNumberedRows(rows); ok {
				return stripped, true
			}
		}
		break
	}
	return text, true
}

func stripOMPNumberedRows(rows []string) (string, bool) {
	var previous uint64
	var consecutive, hasNumbers bool
	var out strings.Builder
	wroteRow := false
	for _, row := range rows {
		trimmed := strings.TrimLeftFunc(row, unicode.IsSpace)
		switch {
		case ompStrictHeader.MatchString(strings.TrimRightFunc(trimmed, unicode.IsSpace)), ompReadMetadata(trimmed):
			consecutive = false
			continue
		case row == "":
			consecutive = false
		default:
			match := ompNumberedRow.FindStringSubmatchIndex(trimmed)
			if match == nil {
				return "", false
			}
			n, err := strconv.ParseUint(trimmed[match[2]:match[3]], 10, 64)
			if err != nil || consecutive && (previous == ^uint64(0) || n != previous+1) {
				return "", false
			}
			previous, consecutive, hasNumbers = n, true, true
			row = trimmed[match[1]:]
			for {
				head := ompNumberedRow.FindStringIndex(strings.TrimLeftFunc(row, unicode.IsSpace))
				if head == nil {
					break
				}
				row = strings.TrimLeftFunc(row, unicode.IsSpace)[head[1]:]
			}
		}
		if wroteRow {
			out.WriteByte('\n')
		}
		out.WriteString(row)
		wroteRow = true
	}
	return out.String(), hasNumbers
}

func ompReadMetadata(row string) bool {
	row = strings.TrimRightFunc(row, unicode.IsSpace)
	if row == "…" || row == "..." || ompElidedRange.MatchString(row) {
		return true
	}
	body, ok := strings.CutPrefix(row, "[")
	if !ok || !strings.HasSuffix(body, "]") {
		return false
	}
	body = strings.TrimSuffix(body, "]")
	if strings.HasPrefix(body, "Showing ") &&
		(strings.Contains(body, " line") || strings.Contains(body, "lines ") || strings.Contains(body, "bytes ")) &&
		(strings.Contains(body, " of ") || strings.Contains(body, " elided")) {
		return true
	}
	if strings.Contains(body, " in ") && strings.Contains(body, ". Use ") && strings.HasSuffix(body, " to continue") {
		count, _, found := strings.Cut(body, " more line")
		_, err := strconv.ParseUint(count, 10, 64)
		if strings.HasPrefix(body, "More lines in ") || found && err == nil {
			return true
		}
	}
	return (strings.HasPrefix(body, "…") || strings.HasPrefix(body, "...")) &&
		strings.Contains(body, "ln elided;") && strings.Contains(body, "re-read needed ranges") ||
		strings.HasPrefix(body, "Line ") && strings.Contains(body, " exceeds ") && strings.Contains(body, " limit.")
}

func visitSloppyEdits(patch string, visit func(file, op, old, next string, deletion bool) bool) (bool, bool) {
	patch = strings.TrimLeftFunc(strings.ReplaceAll(patch, "\r\n", "\n"), unicode.IsSpace)
	first, _, _ := strings.Cut(patch, "\n")
	if first != "@@:begin" && !strings.HasPrefix(first, "@@:open ") {
		return false, false
	}
	rows := strings.Split(strings.TrimSuffix(patch, "\n"), "\n")
	var file, op string
	find, body := -1, -1
	flush := func(end int) bool {
		if find < 0 && body < 0 {
			return true
		}
		if file == "" || body <= find+1 || (op == "before" || op == "after") && body == end {
			return false
		}
		old, next := sloppyText(rows[find : body-1]), sloppyText(rows[body:end])
		return visit(file, op, old, next, body == end)
	}
	for i, row := range rows {
		switch {
		case i == 0 && row == "@@:begin":
		case strings.HasPrefix(row, "@@:open "):
			if !flush(i) {
				return true, false
			}
			file = strings.TrimSpace(row[8:])
			if strings.HasPrefix(file, `"`) {
				var path string
				if json.Unmarshal([]byte(file), &path) != nil {
					return true, false
				}
				file = path
			}
			find, body = -1, -1
		case row == "@@:find":
			if !flush(i) {
				return true, false
			}
			find, body = i+1, -1
		case row == "@@:rep", row == "@@:repn", row == "@@:before", row == "@@:after":
			if find < 0 || body >= 0 {
				return true, false
			}
			op, body = row[3:], i+1
		case row == "@@:end":
			return true, flush(i)
		case row == "*** End Patch" && i == len(rows)-1:
			return true, flush(i)
		case find < 0 && strings.TrimSpace(row) != "":
			return true, false
		}
	}
	return true, flush(len(rows))
}

func sloppyText(rows []string) string {
	var out strings.Builder
	for i, row := range rows {
		if i > 0 {
			out.WriteByte('\n')
		}
		if strings.HasPrefix(row, "\\") {
			control := strings.TrimLeft(row, "\\")
			switch control {
			case "@@:find", "@@:rep", "@@:repn", "@@:before", "@@:after", "@@:begin", "@@:end", "*** End Patch":
				row = row[1:]
			default:
				if strings.HasPrefix(control, "@@:open ") {
					row = row[1:]
				}
			}
		}
		out.WriteString(row)
	}
	return out.String()
}

func rebuildSloppy(path, cwd, before, patch string) (string, bool, bool) {
	type placement struct {
		start, end int
		text       string
	}
	var edits []placement
	sloppy, valid := visitSloppyEdits(patch, func(file, op, old, next string, deletion bool) bool {
		if ompEditTargetPath(cwd, file) != path {
			return true
		}
		start := sloppyExactStart(before, old, op == "repn")
		if start < 0 || strings.Contains(old, "…") || strings.Contains(next, "…") {
			return false
		}
		end := start + len(old)
		lineStart := strings.LastIndexByte(before[:start], '\n') + 1
		lineEnd := len(before)
		if offset := strings.IndexByte(before[end:], '\n'); offset >= 0 {
			lineEnd = end + offset
		}
		indented := func(text string) bool { return len(text) > 0 && (text[0] == ' ' || text[0] == '\t') }
		switch op {
		case "before":
			start, end, next = lineStart, lineStart, next+"\n"
		case "after":
			if end > 0 && before[end-1] == '\n' {
				lineEnd = end - 1
			}
			start, end, next = lineEnd, lineEnd, "\n"+next
		default:
			if deletion && strings.Trim(before[lineStart:start], " \t") == "" && strings.Trim(before[end:lineEnd], " \t") == "" {
				start, end = lineStart, min(lineEnd+1, len(before))
			} else if !deletion && indented(next) && !indented(old) && strings.Trim(before[lineStart:start], " \t") == "" {
				start = lineStart
			}
		}
		edits = append(edits, placement{start, end, next})
		return true
	})
	if !valid || len(edits) == 0 {
		return before, sloppy, false
	}
	slices.SortFunc(edits, func(a, b placement) int { return a.start - b.start })
	var after strings.Builder
	end, previous := 0, -1
	for _, edit := range edits {
		if edit.start < end || edit.start == previous {
			return before, true, false
		}
		after.WriteString(before[end:edit.start])
		after.WriteString(edit.text)
		end, previous = edit.end, edit.start
	}
	after.WriteString(before[end:])
	return after.String(), true, true
}

func sloppyExactStart(content, old string, wholeWord bool) int {
	if strings.TrimSpace(old) == "" {
		found := -1
		for start := 0; start < len(content); {
			end := start + len(old)
			if strings.HasPrefix(content[start:], old) && (end == len(content) || content[end] == '\n') {
				if found >= 0 {
					return -1
				}
				found = start
			}
			next := strings.IndexByte(content[start:], '\n')
			if next < 0 {
				break
			}
			start += next + 1
		}
		return found
	}
	start := strings.Index(content, old)
	if start < 0 || strings.Contains(content[start+1:], old) {
		return -1
	}
	if wholeWord {
		word := func(ch rune) bool { return unicode.IsLetter(ch) || unicode.IsNumber(ch) || ch == '_' || ch == '$' }
		trimmed := strings.TrimSpace(old)
		first, _ := utf8.DecodeRuneInString(trimmed)
		if (unicode.IsLetter(first) || first == '_' || first == '$') && strings.IndexFunc(trimmed, func(ch rune) bool { return !word(ch) }) < 0 {
			left := start + strings.Index(old, trimmed)
			prev, _ := utf8.DecodeLastRuneInString(content[:left])
			next, _ := utf8.DecodeRuneInString(content[left+len(trimmed):])
			if word(prev) || word(next) {
				return -1
			}
		}
	}
	return start
}
