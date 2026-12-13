package policy

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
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

func RebuildEdit(path string, raw []byte) (before, after string, certain bool) {
	return rebuildEdit(path, raw, false)
}

func rebuildEdit(path string, raw []byte, preview bool) (before, after string, certain bool) {
	var event struct {
		Tool  string `json:"tool_name"`
		Cwd   string `json:"cwd"`
		Input struct {
			rebuildReplacement
			Cwd      string               `json:"cwd"`
			Path     string               `json:"path"`
			FilePath string               `json:"file_path"`
			Content  *string              `json:"content"`
			Edits    []rebuildReplacement `json:"edits"`
			Patch    string               `json:"input"`
			AltPatch string               `json:"_input"`
		} `json:"tool_input"`
	}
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
		if absolute := resolveRebuildPath(cwd, path); absolute != "" {
			path = absolute
		}
	}
	file, readable := readRebuildFile(path)
	before = file.text
	if !readable || !preview && !file.rebuildable() {
		return before, before, false
	}
	declared := in.FilePath
	if (event.Tool == "write" || event.Tool == "edit") && in.Path != "" {
		declared = in.Path
	}
	source := resolveRebuildPath(cwd, declared)
	if write {
		if in.Content == nil || !preview && source != "" && source != path {
			return before, before, false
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
			dest := resolveRebuildPath(cwd, edit.Rename)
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
		after, certain = rebuildPatch(path, cwd, target, patch, preview)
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
