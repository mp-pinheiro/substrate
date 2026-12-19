package vcs

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/vcs/vcstest"
)

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	vcstest.Git(t, dir, args...)
}

func isolatedRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	gitIn(t, root, "init", "-q")
	return root
}

func gitResolves(dir string) bool {
	cmd := exec.Command("git", "rev-parse", "--verify", "--quiet", "HEAD")
	cmd.Dir = dir
	return cmd.Run() == nil
}

func TestUnbornGitHeadAgreesWithGit(t *testing.T) {
	t.Setenv("GIT_DIR", "")
	_ = os.Unsetenv("GIT_DIR")
	root := t.TempDir()
	repo := &Repo{Root: root, Kind: KindGit, gitChecked: true}
	gitIn(t, root, "init", "-q", "-b", "trunk")
	if !repo.UnbornGitHead() || gitResolves(root) {
		t.Fatal("fresh repository must be unborn")
	}
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "add", "a")
	gitIn(t, root, "commit", "-q", "-m", "first")
	if repo.UnbornGitHead() || !gitResolves(root) {
		t.Fatal("loose branch ref must be born")
	}
	gitIn(t, root, "pack-refs", "--all", "--prune")
	if repo.UnbornGitHead() || !gitResolves(root) {
		t.Fatal("packed branch ref must be born")
	}
	gitIn(t, root, "checkout", "-q", "--detach")
	if repo.UnbornGitHead() || !gitResolves(root) {
		t.Fatal("detached HEAD must not be reported unborn")
	}
	gitIn(t, root, "checkout", "-q", "--orphan", "fresh")
	if !repo.UnbornGitHead() || gitResolves(root) {
		t.Fatal("orphan branch must be unborn")
	}
}

func TestUnbornGitHeadDeclinesOddLayouts(t *testing.T) {
	root := t.TempDir()
	gitIn(t, root, "init", "-q")
	if (&Repo{Root: root, Kind: KindJJ}).UnbornGitHead() {
		t.Fatal("jj repositories are never answered here")
	}
	if (&Repo{Root: filepath.Join(root, "missing"), Kind: KindGit, gitChecked: true}).UnbornGitHead() {
		t.Fatal("a missing .git must defer to git")
	}
	t.Setenv("GIT_DIR", filepath.Join(root, ".git"))
	if (&Repo{Root: root, Kind: KindGit}).UnbornGitHead() {
		t.Fatal("GIT_DIR must defer to git")
	}
}

func TestGitUsableFollowsTheIgnoreCheckOutcome(t *testing.T) {
	root := isolatedRepo(t)
	repo := &Repo{Root: root, Kind: KindGit}
	if repo.GitUsable() || repo.UnbornGitHead() {
		t.Fatal("nothing is answered in process before git has accepted the repository")
	}
	repo.OutsideWorktreeScan(context.Background(), "src/a.ts")
	if !repo.GitUsable() || !repo.UnbornGitHead() {
		t.Fatal("a working git repository is answered in process after the ignore check exits 1")
	}
	t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1")
	refused := &Repo{Root: root, Kind: KindGit}
	refused.OutsideWorktreeScan(context.Background(), "src/a.ts")
	if refused.GitUsable() || refused.UnbornGitHead() {
		t.Fatal("a repository git refuses must never be answered in process")
	}
}

func TestGitUsableRequiresQuietStderr(t *testing.T) {
	root := isolatedRepo(t)
	wrapper := t.TempDir()
	script := "#!/bin/sh\necho 'git: wrapper warning' >&2\nexec /usr/bin/git \"$@\"\n"
	if err := os.WriteFile(filepath.Join(wrapper, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", wrapper+":"+os.Getenv("PATH"))
	repo := &Repo{Root: root, Kind: KindGit}
	repo.OutsideWorktreeScan(context.Background(), "src/a.ts")
	if repo.GitUsable() {
		t.Fatal("a git that complains on stderr must not be trusted for in-process reads")
	}
}
