package maintenance

import (
	"context"
	"os"
	"path/filepath"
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
