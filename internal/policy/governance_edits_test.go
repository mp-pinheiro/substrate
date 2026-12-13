package policy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGovernancePatchSelectsTarget(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "notes")
	mainFile := filepath.Join(root, "AGENTS.md")
	nestedFile := filepath.Join(nested, "AGENTS.md")
	const before = "Intro\n"
	const mainPatch = "[AGENTS.md#A1B2]  \nPUT >$:\n+<!-- Main review -->\n"
	const nestedPatch = "[\"notes/AGENTS.md\"#C3D4]\nPUT >$:\n+<!-- Nested review -->\n"
	const mainAfter = before + "<!-- Main review -->\n"
	const nestedAfter = before + "<!-- Nested review -->\n"
	for _, tt := range []struct {
		name, target, cwd, patch, want string
	}{
		{"top-level target", mainFile, root, mainPatch + nestedPatch, mainAfter},
		{"nested exact match beats earlier suffix", nestedFile, root, mainPatch + nestedPatch, nestedAfter},
		{"relative name uses supplied cwd", nestedFile, nested, mainPatch + nestedPatch, mainAfter},
		{"parent path uses supplied cwd", mainFile, nested, "[../AGENTS.md#A1B2]\nPUT >$:\n+<!-- Main review -->\n", mainAfter},
		{"absolute target beats suffix without cwd", nestedFile, "", mainPatch + "[" + nestedFile + "#C3D4]\nPUT >$:\n+<!-- Nested review -->\n", nestedAfter},
		{"single matching suffix without cwd", nestedFile, "", mainPatch, mainAfter},
		{"ambiguous suffix without cwd", nestedFile, "", mainPatch + nestedPatch, before},
		{"non-target", filepath.Join(root, "CLAUDE.md"), root, mainPatch + nestedPatch, before},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, _ := rebuildPatch(tt.target, tt.cwd, rebuildFile{text: before, exists: true}, tt.patch, true, nil); got != tt.want {
				t.Fatalf("prospective content = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGovernancePatchForms(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "draft.md")
	const original = "Draft\n<!-- Carried note -->\n"
	if err := os.WriteFile(source, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	const hashMove = "[draft.md#A1B2]\nPUT <1:\n+<!-- Added in transfer -->\nMV \"review copy/AGENTS.md\"\n"
	const applyMove = "*** Update File: draft.md\n*** Move to: review copy/AGENTS.md\n@@\n Draft\n+<!-- Added in transfer -->\n"
	for _, tt := range []struct {
		name, target, before, patch, want string
	}{
		{"hashline remove", "draft.md", original, "[draft.md#A1B2]\nREM\n", ""},
		{"hashline move source", "draft.md", original, hashMove, ""},
		{"hashline move destination", "review copy/AGENTS.md", "Old destination\n", hashMove, "<!-- Added in transfer -->\n" + original},
		{"apply-patch add", "AGENTS.md", "", "*** Add File: AGENTS.md\n+<!-- New note -->\n", "<!-- New note -->"},
		{"apply-patch update", "draft.md", original, "*** Update File: draft.md\n@@\n Draft\n+<!-- New note -->\n", "Draft\n<!-- New note -->\n<!-- Carried note -->\n"},
		{"apply-patch delete", "draft.md", original, "*** Delete File: draft.md\n", ""},
		{"apply-patch move source", "draft.md", original, applyMove, ""},
		{"apply-patch move destination", "review copy/AGENTS.md", "Old destination\n", applyMove, "Draft\n<!-- Added in transfer -->\n<!-- Carried note -->\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, _ := rebuildPatch(filepath.Join(root, tt.target), root, rebuildFile{text: tt.before, exists: tt.before != ""}, tt.patch, true, nil); got != tt.want {
				t.Fatalf("prospective content = %q, want %q", got, tt.want)
			}
		})
	}
}
