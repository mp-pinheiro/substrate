package gate

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpgradePreviewDebt(t *testing.T) {
	root, vendor := t.TempDir(), t.TempDir()
	initInventoryRepo(t, root)
	installed := filepath.Join(root, ".substrate")
	t.Setenv("REPO_ROOT", root)
	t.Setenv("SUBSTRATE_DIR", installed)
	writeInventoryFixture(t, filepath.Join(installed, "VERSION"), "0.4.7\n")
	writeInventoryFixture(t, filepath.Join(vendor, "VERSION"), "1.0.0\n")
	writeInventoryFixture(t, filepath.Join(vendor, "langmap.json"), `{".yml":{"mode":"line","markers":["#"],"profile":"base"}}`)
	writeInventoryFixture(t, filepath.Join(vendor, "profiles", "base", "profile.json"), `{"name":"base"}`)
	writeInventoryFixture(t, filepath.Join(root, "substrate.json"), `{"profiles":["base"],"inventory":"git","prose":{"include":["docs/**/*.md"]},"unscanned":["ignored.yml"]}`)
	marker := "#"
	old := marker + " Get the value.\nvalue: 1\n"
	added := marker + " Added the new counter.\ncounter: 1\n"
	document := "The record ends with turn0search2.\n\nThe parser stopped \u2014 see the log.\n"
	writeInventoryFixture(t, filepath.Join(root, "changed.yml"), old+added)
	writeInventoryFixture(t, filepath.Join(root, "old.yml"), old)
	writeInventoryFixture(t, filepath.Join(root, "ignored.yml"), added)
	writeInventoryFixture(t, filepath.Join(root, "docs", "guide.md"), document)
	writeInventoryFixture(t, filepath.Join(root, "outside.md"), document)
	inventoryGit(t, root, "add", "changed.yml", "old.yml", "ignored.yml", "docs/guide.md", "outside.md")

	var out strings.Builder
	if err := UpgradePreview(context.Background(), vendor, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, section := range []string{
		"\nComments newly flagged by 1.x rules:\n  changed.yml: 1\n\n",
		"\nProse findings in governed Markdown:\n  docs/guide.md: 2\n\n",
	} {
		if !strings.Contains(text, section) {
			t.Fatalf("preview missing section %q:\n%s", section, text)
		}
	}
}
