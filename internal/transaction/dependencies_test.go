package transaction

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	for _, modules := range []string{filepath.Join(source, "node_modules"), sourceModules, filepath.Join(source, "absent", "node_modules")} {
		if err := os.MkdirAll(modules, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(candidate, "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{filepath.Join(sourceModules, "marker"), filepath.Join(source, "agents")} {
		if err := os.WriteFile(file, []byte("ready"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	links, err := ProvisionCandidateDependencies(source, candidate)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(candidate, "frontend", "node_modules")
	if want := []string{filepath.Join(candidate, "node_modules"), target}; !slices.Equal(links, want) {
		t.Fatalf("links = %v, want %v", links, want)
	}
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

func TestProvisionCandidateDependenciesResolvesSiblingsInTheCandidate(t *testing.T) {
	t.Parallel()

	source, candidate, outside := t.TempDir(), t.TempDir(), t.TempDir()
	layout := exec.Command("sh", "-ec", `
put() { text=$1; shift; for file; do mkdir -p "$(dirname "$file")"; printf %s "$text" > "$file"; done; }
link() { mkdir -p "$(dirname "$2")"; ln -s "$1" "$2"; }
put outside "$3/index.ts"
cd "$2"
put candidate packages/app/index.ts packages/lib/index.ts packages/removed/index.ts
cd "$1"
put checkout packages/app/index.ts packages/lib/index.ts packages/fresh/index.ts
put checkout node_modules/react/index.js node_modules/.pnpm/zod@4/node_modules/zod/index.js
link ../../packages/lib node_modules/@x/lib
link ../../packages/fresh node_modules/@x/fresh
link ../../packages/removed node_modules/@x/removed
link ../@x/lib/index.ts node_modules/.bin/lib
link "$3" node_modules/outside
link ../../../lib packages/app/node_modules/@x/lib
link ../../../node_modules/.pnpm/zod@4/node_modules/zod packages/app/node_modules/zod
`, "layout", source, candidate, outside)
	if out, err := layout.CombinedOutput(); err != nil {
		t.Fatalf("create layout: %v\n%s", err, out)
	}

	links, err := ProvisionCandidateDependencies(source, candidate)
	if err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{
		"node_modules/@x/lib/index.ts":              "candidate",
		"node_modules/@x/fresh/index.ts":            "",
		"node_modules/@x/removed/index.ts":          "candidate",
		"node_modules/.bin/lib":                     "candidate",
		"node_modules/outside/index.ts":             "outside",
		"node_modules/react/index.js":               "checkout",
		"packages/app/node_modules/@x/lib/index.ts": "candidate",
		"packages/app/node_modules/zod/index.js":    "checkout",
	} {
		if got, _ := os.ReadFile(filepath.Join(candidate, file)); string(got) != want {
			t.Errorf("%s reads %q, want %q", file, got, want)
		}
	}

	if err := os.Mkdir(filepath.Join(candidate, "node_modules", ".cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := CleanupCandidateDependencies(links); err != nil {
		t.Fatal(err)
	}
	for _, modules := range []string{"node_modules", "packages/app/node_modules"} {
		if _, err := os.Lstat(filepath.Join(candidate, modules)); !os.IsNotExist(err) {
			t.Errorf("%s remained after cleanup: %v", modules, err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(source, "node_modules", "react", "index.js")); err != nil || string(got) != "checkout" {
		t.Fatalf("cleanup changed the checkout: %q, %v", got, err)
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
		if err := os.WriteFile(filepath.Join(root, "frontend", "package.json"), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return source, candidate
}
