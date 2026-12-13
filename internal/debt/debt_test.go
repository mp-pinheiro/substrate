package debt

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExplicitPathContainment(t *testing.T) {
	root := t.TempDir()
	vendor := filepath.Join(root, ".substrate")
	if err := os.Mkdir(vendor, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REPO_ROOT", root)
	t.Setenv("SUBSTRATE_DIR", vendor)
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(vendor, "VERSION"), "1.0.0\n")
	write(filepath.Join(vendor, "langmap.json"), `{".yml":{"mode":"line","markers":["#"],"profile":"base"}}`)
	write(filepath.Join(root, "substrate.json"), `{"profiles":["base"]}`)
	content := "#" + " Get the value.\nvalue: 1\n"
	inside := filepath.Join(root, "inside.yml")
	outside := filepath.Join(t.TempDir(), "outside.yml")
	write(inside, content)
	write(outside, content)

	link := filepath.Join(root, "linked.yml")
	if err := os.Symlink(inside, link); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := Run(context.Background(), &out, []string{"--summary", link}); err != nil {
		t.Fatal(err)
	}
	if want := "restates-code\tblock\t1\nlinked.yml\t1\n"; out.String() != want {
		t.Fatalf("internal link: got %q, want %q", out.String(), want)
	}

	escape := filepath.Join(root, "escape.yml")
	if err := os.Symlink(outside, escape); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	err := Run(context.Background(), &out, []string{"--summary", escape})
	if err == nil || !strings.Contains(err.Error(), "resolves outside the repository") || out.Len() != 0 {
		t.Fatalf("escaping link: got %q and %v", out.String(), err)
	}
}
