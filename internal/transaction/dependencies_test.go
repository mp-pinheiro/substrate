package transaction

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/vcs"
)

func TestCheckpointCandidateLinksSourceDependencies(t *testing.T) {
	repo, _ := dependencyRoots(t)
	if err := os.MkdirAll(filepath.Join(repo, ".substrate"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".substrate", "VERSION"), []byte("0.4.7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commit := exec.Command("sh", "-c", "git init -q && git add -A && git -c user.name=t -c user.email=t@localhost commit -qm base")
	commit.Dir = repo
	if out, err := commit.CombinedOutput(); err != nil {
		t.Fatalf("seed repository: %v\n%s", err, out)
	}
	sourceModules := filepath.Join(repo, "frontend", "node_modules")
	if err := os.Mkdir(sourceModules, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceModules, "marker"), []byte("ready"), 0o644); err != nil {
		t.Fatal(err)
	}

	candidate, err := NewCandidate(context.Background(), &vcs.Repo{Root: repo, Kind: vcs.KindGit}, "HEAD", nil)
	if err != nil {
		t.Fatal(err)
	}
	marker, err := os.ReadFile(filepath.Join(candidate.Dir, "frontend", "node_modules", "marker"))
	candidate.Cleanup()
	if err != nil || string(marker) != "ready" {
		t.Fatalf("candidate frontend/node_modules: %q, %v", marker, err)
	}
	if _, err := os.Stat(filepath.Join(sourceModules, "marker")); err != nil {
		t.Fatalf("cleanup removed the source dependencies: %v", err)
	}
}

func TestProvisionCandidateDependencies(t *testing.T) {
	t.Parallel()

	source, candidate := dependencyRoots(t)
	sourceModules := filepath.Join(source, "frontend", "node_modules")
	if err := os.Mkdir(sourceModules, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceModules, "marker"), []byte("ready"), 0o644); err != nil {
		t.Fatal(err)
	}

	links, err := ProvisionCandidateDependencies(source, candidate)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 {
		t.Fatalf("links = %v, want one", links)
	}
	target := filepath.Join(candidate, "frontend", "node_modules")
	info, err := os.Lstat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%s is not a symlink", target)
	}
	marker, err := os.ReadFile(filepath.Join(target, "marker"))
	if err != nil {
		t.Fatal(err)
	}
	if string(marker) != "ready" {
		t.Fatalf("marker = %q", marker)
	}
	if err := CleanupCandidateDependencies(links); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("candidate dependency remained after cleanup: %v", err)
	}
}

func TestProvisionCandidateDependenciesPreservesExistingDirectory(t *testing.T) {
	t.Parallel()

	source, candidate := dependencyRoots(t)
	for _, root := range []string{source, candidate} {
		if err := os.Mkdir(filepath.Join(root, "frontend", "node_modules"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	links, err := ProvisionCandidateDependencies(source, candidate)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 0 {
		t.Fatalf("links = %v, want none", links)
	}
	info, err := os.Lstat(filepath.Join(candidate, "frontend", "node_modules"))
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() {
		t.Fatal("existing candidate dependency directory changed")
	}
}

func dependencyRoots(t *testing.T) (string, string) {
	t.Helper()
	source, candidate := t.TempDir(), t.TempDir()
	for _, root := range []string{source, candidate} {
		if err := os.MkdirAll(filepath.Join(root, "frontend"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "frontend", "bun.lock"), []byte("lock"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return source, candidate
}
