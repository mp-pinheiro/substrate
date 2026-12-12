package authorpolicy

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/xshell"
)

func put(t *testing.T, root, name, value string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestLocalOwners(t *testing.T) {
	root := t.TempDir()
	put(t, root, "substrate.json", `{"codeowners_authors":true}`)
	put(t, root, ".substrate/VERSION", "0.4.7\n")
	if p, err := Load(root); p != nil || err != nil {
		t.Fatalf("0.x evaluated author policy: %v %v", p, err)
	}
	put(t, root, ".substrate/VERSION", "1.0.0\n")
	if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "missing CODEOWNERS") {
		t.Fatalf("missing CODEOWNERS: %v", err)
	}
	put(t, root, "CODEOWNERS", "* fallback@example.test\n")
	put(t, root, ".github/CODEOWNERS", "* @person @company/team\n")
	if _, err := Load(root); err == nil || !strings.Contains(err.Error(), ".github/CODEOWNERS") {
		t.Fatalf("handle-only policy should not fall back to lower-priority file: %v", err)
	}
	put(t, root, ".github/CODEOWNERS", "# * comment@example.test\nsrc/ Maintainer@Example.Test # trailing@example.test\ndocs/ 321+web@example.test @team/org\n")
	p, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, email := range []string{"maintainer@example.test", "321+web@example.test"} {
		if err := p.check(email, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, email := range []string{"comment@example.test", "trailing@example.test", "fallback@example.test", "123+person@users.noreply.github.com"} {
		if err := p.check(email, ""); err == nil || !strings.Contains(err.Error(), email) {
			t.Fatalf("unexpected owner %q: %v", email, err)
		}
	}
}

func TestCodeownersRejectsSymlinkParentAndLeaf(t *testing.T) {
	external := t.TempDir()
	put(t, external, "CODEOWNERS", "* outsider@example.test\n")
	for _, path := range []string{".github", "CODEOWNERS"} {
		t.Run(path, func(t *testing.T) {
			root := t.TempDir()
			put(t, root, ".substrate/VERSION", "1.0.0\n")
			put(t, root, "substrate.json", `{"codeowners_authors":true}`)
			target := external
			ownerPath := "CODEOWNERS"
			if path == ".github" {
				ownerPath = filepath.Join(path, ownerPath)
				put(t, root, "CODEOWNERS", "* owner@example.test\n")
			} else {
				target = filepath.Join(external, "CODEOWNERS")
			}
			if err := os.Symlink(target, filepath.Join(root, path)); err != nil {
				t.Fatal(err)
			}
			if p, err := Load(root); p != nil || err == nil || !strings.Contains(err.Error(), "read "+ownerPath+":") {
				t.Fatalf("symlink was read or silently skipped: %v %v", p, err)
			}
		})
	}
}

func TestOutgoingUsesRawAuthorAndExcludesRemoteBase(t *testing.T) {
	if !xshell.Have("git") {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	ctx := context.Background()
	git := func(args ...string) string {
		t.Helper()
		out, err := gitOutput(ctx, root, "", args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Author")
	t.Setenv("GIT_COMMITTER_NAME", "Committer")
	t.Setenv("GIT_COMMITTER_EMAIL", "owner@example.test")
	git("init", "-q", "-b", "main")
	commit := func(email string) string {
		t.Helper()
		t.Setenv("GIT_AUTHOR_EMAIL", email)
		git("commit", "-q", "--allow-empty", "-m", "change from "+email)
		return git("rev-parse", "HEAD")
	}
	legacy := commit("legacy@example.test")
	good := commit("owner@example.test")
	bad := commit("intruder@example.test")
	git("checkout", "-q", "--detach", good)
	put(t, root, ".mailmap", "Owner <owner@example.test> <intruder@example.test>\n")
	p := Policy{path: "CODEOWNERS", emails: map[string]struct{}{"owner@example.test": {}}}
	if err := p.checkUpdates(ctx, root, "", "", "", []update{{old: legacy, new: good}}); err != nil {
		t.Fatalf("judged remote base or committer instead of author: %v", err)
	}
	if err := p.checkUpdates(ctx, root, "", "", "", []update{{old: legacy, new: bad}}); err == nil || !strings.Contains(err.Error(), "intruder@example.test") {
		t.Fatalf("missed the raw author on a non-HEAD pushed revision: %v", err)
	}
	if err := p.checkUpdates(ctx, root, "", "", "", []update{{old: strings.Repeat("1", 40), new: good}}); err == nil {
		t.Fatal("unavailable remote base was silently ignored")
	}
}

func TestJJTransportAcceptsOnlyFullyLeasedUpdates(t *testing.T) {
	old := strings.Repeat("a", 40)
	newID := strings.Repeat("b", 40)
	args := []string{"-c", "core.fsmonitor=false", "--git-dir", "/object store", "-c", "submodule.recurse=false", "push", "--porcelain", "--no-verify", "--force-with-lease=refs/heads/main:" + old, "--", "origin", newID + ":refs/heads/main"}
	dir, remote, updates, err := jjUpdates(args)
	if err != nil || dir != "/object store" || remote != "origin" || len(updates) != 1 || updates[0] != (update{old: old, new: newID}) {
		t.Fatalf("did not determine the exact transported revision and base: %q %q %v %v", dir, remote, updates, err)
	}
	args[9] = "--progress"
	if _, _, _, err := jjUpdates(args); err == nil {
		t.Fatal("push without a lease was accepted")
	}
}
