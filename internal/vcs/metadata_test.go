package vcs

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func writePointer(t *testing.T, root, target string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, ".jj"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".jj", "repo"), []byte(target), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestJJMetadataDirFollowsWorkspacePointers(t *testing.T) {
	base := t.TempDir()
	main := filepath.Join(base, "main")
	if err := os.MkdirAll(filepath.Join(main, ".jj", "repo"), 0o755); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(main, ".workspaces", "w2")
	sibling := filepath.Join(base, "w1")
	absolute := filepath.Join(base, "abs")
	writePointer(t, nested, "../../../.jj/repo")
	writePointer(t, sibling, "../../main/.jj/repo")
	writePointer(t, absolute, filepath.Join(main, ".jj", "repo"))
	want := filepath.Join(main, ".jj")
	for _, root := range []string{main, nested, sibling, absolute} {
		got, err := JJMetadataDir(root)
		if err != nil {
			t.Fatalf("JJMetadataDir(%s): %v", root, err)
		}
		if got != want {
			t.Errorf("JJMetadataDir(%s) = %s, want %s", root, got, want)
		}
	}
	broken := filepath.Join(base, "broken")
	writePointer(t, broken, "../../missing/.jj/repo")
	if got, err := JJMetadataDir(broken); err == nil {
		t.Errorf("JJMetadataDir(%s) = %s, want an error for a missing store", broken, got)
	}
}

func TestMetadataDirSharesNonColocatedWorkspaceStore(t *testing.T) {
	if _, err := exec.LookPath("jj"); err != nil {
		t.Skip("jj not on PATH")
	}
	base := t.TempDir()
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("jj", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("jj %v: %v\n%s", args, err, out)
		}
	}
	run(base, "git", "init", "--no-colocate", "main")
	main := filepath.Join(base, "main")
	if err := os.MkdirAll(filepath.Join(main, ".workspaces"), 0o755); err != nil {
		t.Fatal(err)
	}
	run(main, "workspace", "add", "--name", "w", filepath.Join(".workspaces", "w"))
	want := filepath.Join(main, ".jj")
	for _, root := range []string{main, filepath.Join(main, ".workspaces", "w")} {
		got, err := (&Repo{Root: root, Kind: KindJJ}).MetadataDir(context.Background())
		if err != nil {
			t.Fatalf("MetadataDir(%s): %v", root, err)
		}
		if got != want {
			t.Errorf("MetadataDir(%s) = %s, want %s", root, got, want)
		}
	}
}
