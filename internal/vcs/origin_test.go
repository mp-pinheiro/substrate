package vcs

import (
	"context"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/vcs/vcstest"
)

func TestOriginDefaultRequiresExactVerifiedRemoteRef(t *testing.T) {
	dir := t.TempDir()
	vcstest.Git(t, dir, "init", "-q", "-b", "work")
	vcstest.Git(t, dir, "commit", "-q", "--allow-empty", "-m", "seed")
	repo := &Repo{Root: dir, Kind: KindGit}
	ctx := context.Background()
	if got, err := repo.OriginDefault(ctx); err != nil || got != "" {
		t.Fatalf("no origin/HEAD: got %q, %v", got, err)
	}
	vcstest.Git(t, dir, "update-ref", "refs/remotes/origin/work", "HEAD")
	vcstest.Git(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/work")
	if got, err := repo.OriginDefault(ctx); err != nil || got != "work" {
		t.Fatalf("recorded default: got %q, %v", got, err)
	}
	vcstest.Git(t, dir, "update-ref", "refs/remotes/origin/team/lead", "HEAD")
	vcstest.Git(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/team/lead")
	if got, err := repo.OriginDefault(ctx); err != nil || got != "team/lead" {
		t.Fatalf("nested default: got %q, %v", got, err)
	}
	vcstest.Git(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/gone")
	if got, err := repo.OriginDefault(ctx); err != nil || got != "" {
		t.Fatalf("dangling default: got %q, %v", got, err)
	}
	vcstest.Git(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/upstream/work")
	if got, err := repo.OriginDefault(ctx); err != nil || got != "" {
		t.Fatalf("foreign remote default: got %q, %v", got, err)
	}
}
