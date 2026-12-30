package maintenance

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRenderCandidateReportsRendererExit(t *testing.T) {
	kit := t.TempDir()
	if err := os.Mkdir(filepath.Join(kit, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	renderer := "#!/bin/sh\nprintf '[!] kit worktree has uncommitted vendor sources\\n'\nexit 2\n"
	if err := os.WriteFile(filepath.Join(kit, "bin", "substrate"), []byte(renderer), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SUBSTRATE_KIT_ROOT", kit)
	output := filepath.Join(t.TempDir(), "render.log")

	err := RenderCandidate(context.Background(), t.TempDir(), t.TempDir(), output, &Context{Operation: OpUpdate})
	if err == nil {
		t.Fatal("render succeeded, want the renderer's exit status")
	}
	if msg := err.Error(); strings.Contains(msg, "%!") || !strings.Contains(msg, "exited 2") {
		t.Fatalf("error = %q, want the renderer's exit status without format artifacts", msg)
	}
	log, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "uncommitted vendor sources") {
		t.Fatalf("render log = %q, want the renderer's refusal", log)
	}
}

func TestPreserveModesCopiesSourceModesOutsideGit(t *testing.T) {
	source := t.TempDir()
	candidate := t.TempDir()
	write := func(root, name string, mode os.FileMode) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	write(source, ".claude/settings.json", 0o444)
	write(candidate, ".claude/settings.json", 0o644)
	write(source, ".git/config", 0o600)
	write(candidate, ".git/config", 0o644)
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(source); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })

	if err := PreserveModes(candidate); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{".claude/settings.json": 0o444, ".git/config": 0o644} {
		info, err := os.Stat(filepath.Join(candidate, name))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Fatalf("%s mode = %o, want %o", name, got, want)
		}
	}
}

func TestCandidateChangesSkipsIgnoredToolOutput(t *testing.T) {
	candidate := t.TempDir()
	write := func(rel string) {
		t.Helper()
		path := filepath.Join(candidate, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(".turbo/\n.omp/\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore")
	seed := exec.Command("sh", "-c", "git init -q && git add -A && git -c user.name=t -c user.email=t@localhost commit -qm base")
	seed.Dir = candidate
	if out, err := seed.CombinedOutput(); err != nil {
		t.Fatalf("seed candidate: %v\n%s", err, out)
	}
	manifest := []string{".omp/agents", ".substrate", "absent"}
	write(".omp/agents/enemy.md")
	write(".substrate/VERSION")
	write(".turbo/cache/entry.json")

	changed, _, err := CandidateChanges(context.Background(), candidate, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".omp/agents/enemy.md", ".substrate/VERSION"}; !slices.Equal(changed, want) {
		t.Fatalf("changed = %v, want %v", changed, want)
	}
	write("stray.txt")
	if _, _, err := CandidateChanges(context.Background(), candidate, manifest); err == nil {
		t.Fatal("a tracked path outside the manifest was accepted")
	}
}
