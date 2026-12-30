package upgrade

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=substrate", "-c", "user.email=substrate@localhost"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func kitClone(t *testing.T) (string, func(version, stamp, builder string)) {
	t.Helper()
	origin := t.TempDir()
	git(t, origin, "init", "-q", "-b", "main")
	release := func(version, stamp, builder string) {
		write(t, filepath.Join(origin, "VERSION"), stamp+"\n", 0o644)
		write(t, filepath.Join(origin, ".gitignore"), "build/\n", 0o644)
		write(t, filepath.Join(origin, "core", "build-engine.sh"), builder, 0o755)
		git(t, origin, "add", "-A")
		git(t, origin, "commit", "-q", "--allow-empty", "-m", version)
		git(t, origin, "tag", "v"+version)
	}
	release("1.0.0", "1.0.0", goodBuild)
	clone := filepath.Join(t.TempDir(), "kit")
	git(t, origin, "clone", "-q", origin, clone)
	git(t, clone, "switch", "-q", "--detach", "v1.0.0")
	write(t, filepath.Join(clone, "build", "substrate-engine"), "engine 1.0.0", 0o755)
	return clone, release
}

const goodBuild = "#!/bin/sh\nprintf 'engine %s from %s' \"$1\" \"$(cat VERSION)\" > \"$2\"\n"

func TestCheckoutMovesToTheReleaseAndRebuilds(t *testing.T) {
	for _, branch := range []bool{false, true} {
		clone, release := kitClone(t)
		if branch {
			git(t, clone, "switch", "-q", "main")
		}
		release("1.1.0", "1.1.0", goodBuild)
		git(t, clone, "tag", "v1.1.0")
		if err := checkout(clone).install(context.Background(), "1.1.0"); err != nil {
			t.Fatalf("on a branch %v: %v", branch, err)
		}
		if head, want := git(t, clone, "rev-parse", "HEAD"), git(t, clone, "rev-parse", "origin/main"); head != want {
			t.Errorf("on a branch %v: HEAD %s, want %s", branch, head, want)
		}
		if onMain := git(t, clone, "rev-parse", "--abbrev-ref", "HEAD") == "main"; onMain != branch {
			t.Errorf("the checkout changed between a branch and a detached HEAD")
		}
		if got := read(t, filepath.Join(clone, "build", "substrate-engine")); got != "engine 1.1.0 from 1.1.0" {
			t.Errorf("engine is %q", got)
		}
		if left, err := filepath.Glob(filepath.Join(clone, "build", "*")); err != nil || len(left) != 1 {
			t.Errorf("build holds %v, %v", left, err)
		}
		if trees := git(t, clone, "worktree", "list"); strings.Contains(trees, "\n") {
			t.Errorf("a scratch worktree is left: %s", trees)
		}
	}
}

func TestCheckoutRefusalsChangeNothing(t *testing.T) {
	cases := map[string]struct {
		want    string
		prepare func(t *testing.T, clone string, release func(version, stamp, builder string))
	}{
		"local changes": {"local changes", func(t *testing.T, clone string, release func(string, string, string)) {
			release("1.1.0", "1.1.0", goodBuild)
			write(t, filepath.Join(clone, "VERSION"), "mine\n", 0o644)
		}},
		"local commits": {"has commits that v1.1.0 lacks", func(t *testing.T, clone string, release func(string, string, string)) {
			release("1.1.0", "1.1.0", goodBuild)
			git(t, clone, "commit", "-q", "--allow-empty", "-m", "mine")
		}},
		"jj checkout": {"jj checkout", func(t *testing.T, clone string, _ func(string, string, string)) {
			if err := os.Mkdir(filepath.Join(clone, ".jj"), 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		"unpublished version": {"fetch v1.1.0", func(*testing.T, string, func(string, string, string)) {}},
		"tag only in the clone": {"fetch v1.1.0", func(t *testing.T, clone string, _ func(string, string, string)) {
			write(t, filepath.Join(clone, "VERSION"), "1.1.0\n", 0o644)
			git(t, clone, "commit", "-q", "-a", "-m", "local release")
			git(t, clone, "tag", "v1.1.0")
			git(t, clone, "switch", "-q", "--detach", "v1.0.0")
		}},
		"tag off the trunk": {"is not on origin/main", func(t *testing.T, clone string, release func(string, string, string)) {
			release("1.1.0", "1.1.0", goodBuild)
			git(t, git(t, clone, "remote", "get-url", "origin"), "reset", "-q", "--hard", "HEAD^")
		}},
		"nightly tag": {"stable releases", func(_ *testing.T, _ string, release func(string, string, string)) {
			release("1.1.0", "1.0.0", goodBuild)
		}},
		"failed build": {"no compiler", func(_ *testing.T, _ string, release func(string, string, string)) {
			release("1.1.0", "1.1.0", "#!/bin/sh\necho no compiler >&2\nexit 1\n")
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			clone, release := kitClone(t)
			c.prepare(t, clone, release)
			head := git(t, clone, "rev-parse", "HEAD")
			err := checkout(clone).install(context.Background(), "1.1.0")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("install = %v, want %q", err, c.want)
			}
			if git(t, clone, "rev-parse", "HEAD") != head || read(t, filepath.Join(clone, "build", "substrate-engine")) != "engine 1.0.0" {
				t.Error("a refused upgrade moved the checkout or its engine")
			}
		})
	}
}
