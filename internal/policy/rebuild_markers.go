package policy

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

var editMarker = lazyre.MustCompile(`\bgate:allow-[\w-]+`)

type MarkerEdit struct {
	Tokens    []string
	After     string
	Exact     bool
	Generated bool
}

func RebuildMarkerEdit(path string, raw []byte, after string, exact bool, generated func(string) bool) MarkerEdit {
	var event rebuildEvent
	if json.Unmarshal(raw, &event) != nil {
		return MarkerEdit{}
	}
	in := event.Input
	var result MarkerEdit
	add := func(text string) {
		result.Generated = result.Generated || generated(text)
		if !strings.Contains(text, "gate:allow-") {
			return
		}
		for _, token := range editMarker.FindAllString(text, -1) {
			if token != "gate:allow-skip" && !slices.Contains(result.Tokens, token) {
				result.Tokens = append(result.Tokens, token)
			}
		}
	}
	deletion := false
	switch event.Tool {
	case "Write", "write":
		if in.Content != nil {
			add(*in.Content)
		}
	case "NotebookEdit":
		if in.NewSource != nil {
			add(*in.NewSource)
		}
	case "Edit", "MultiEdit", "edit", "apply_patch":
		cwd := EffectiveCwd(event.Cwd, in.Cwd)
		patch := in.Patch
		if patch == "" {
			patch = in.AltPatch
		}
		if patch != "" {
			if sloppy, _ := visitSloppyEdits(patch, func(file, _, _, next string, _ bool) bool {
				if ompEditTargetPath(cwd, file) == path {
					add(next)
				}
				return true
			}); !sloppy {
				if text, magic := magicMarkerText(patch, path, cwd); magic {
					add(text)
				} else {
					rows := strings.Split(strings.TrimPrefix(patch, "\uFEFF"), "\n")
					visitRebuildSections(rows, false, func(section rebuildSection) {
						target := section.source
						if section.moveTo != "" {
							target = section.moveTo
						}
						if ompEditTargetPath(cwd, target) != path {
							return
						}
						if section.op == "hashline" {
							add(hashlineEditText(section.body))
						} else {
							add(insertedDiffText(section.body))
						}
					})
				}
			}
		}
		addReplacement := func(edit rebuildReplacement) {
			if edit.New != nil {
				add(*edit.New)
				deletion = deletion || edit.Old != nil && *edit.New == ""
			} else if edit.Diff != nil {
				if edit.Op == "create" {
					add(patchCreateText(*edit.Diff))
				} else {
					add(insertedDiffText(strings.Split(*edit.Diff, "\n")))
				}
			}
		}
		addReplacement(in.rebuildReplacement)
		for _, edit := range in.Edits {
			if edit.Rename == "" || ompEditTargetPath(cwd, edit.Rename) == path {
				addReplacement(edit)
			}
		}
	}
	claudeDeletion := deletion && (event.Tool == "Edit" || event.Tool == "MultiEdit")
	if !exact {
		_, rebuilt, placed := event.rebuild(path, rebuildMarkerOnly, &rebuildOrigin{})
		if placed && (!claudeDeletion || len(result.Tokens) == 0 || generated(rebuilt)) {
			after, exact = rebuilt, true
		}
	}
	result.After, result.Exact = after, exact
	return result
}
