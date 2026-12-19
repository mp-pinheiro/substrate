package workspace

import (
	"context"
	"errors"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/vcs/vcstest"
)

func gitFixture(t *testing.T, branch string) repository {
	t.Helper()
	dir := t.TempDir()
	vcstest.Git(t, dir, "init", "-q", "-b", branch)
	vcstest.Git(t, dir, "commit", "-q", "--allow-empty", "-m", "seed")
	return repository{Repo: &vcs.Repo{Root: dir, Kind: vcs.KindGit}}
}

func recordDefault(t *testing.T, r repository, name string) {
	t.Helper()
	vcstest.Git(t, r.Root, "update-ref", "refs/remotes/origin/"+name, "HEAD")
	vcstest.Git(t, r.Root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/"+name)
}

func TestTrunkPrefersConventionalBranchesBeforeTheRecordedDefault(t *testing.T) {
	ctx := context.Background()
	r := gitFixture(t, "work")
	if _, err := r.trunk(ctx); !errors.Is(err, errNoTrunk) {
		t.Fatalf("unrecorded work: got %v, want errNoTrunk", err)
	}
	if name, err := DefaultBranch(ctx, r.Repo); err != nil || name != "main" {
		t.Fatalf("DefaultBranch without trunk = %q, %v; want main", name, err)
	}
	recordDefault(t, r, "work")
	target, err := r.trunk(ctx)
	if err != nil || target.name != "work" || !target.inferred || target.rev == "" {
		t.Fatalf("recorded work: got %+v, %v", target, err)
	}
	vcstest.Git(t, r.Root, "branch", "master")
	if target, err = r.trunk(ctx); err != nil || target.name != "master" || target.inferred {
		t.Fatalf("master beside recorded work: got %+v, %v", target, err)
	}
	vcstest.Git(t, r.Root, "branch", "main")
	if target, err = r.trunk(ctx); err != nil || target.name != "main" || target.inferred {
		t.Fatalf("main beside master and recorded work: got %+v, %v", target, err)
	}
}

func TestTrunkIgnoresRecordedDefaultWithoutLocalBranch(t *testing.T) {
	ctx := context.Background()
	r := gitFixture(t, "scratch")
	recordDefault(t, r, "work")
	if _, err := r.trunk(ctx); !errors.Is(err, errNoTrunk) {
		t.Fatalf("remote-only default: got %v, want errNoTrunk", err)
	}
	vcstest.Git(t, r.Root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/gone")
	if _, err := r.trunk(ctx); !errors.Is(err, errNoTrunk) {
		t.Fatalf("dangling default: got %v, want errNoTrunk", err)
	}
}
