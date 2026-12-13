package transaction

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/gate"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/receipt"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

func checkpointRevision(ctx context.Context, repo *vcs.Repo) (string, error) {
	if kitver.Major(repo.Root) < 1 {
		return CurrentGateRevision(ctx, repo)
	}
	if repo.Kind == vcs.KindJJ {
		parents, err := gate.JJWorkingParents(ctx, repo.Root)
		if err != nil {
			return "", fmt.Errorf("resolve checkpoint first parent: %w", err)
		}
		if len(parents) == 0 || strings.Trim(parents[0], "0") == "" {
			return "", nil
		}
		return parents[0], nil
	}
	res, err := xshell.RunInC(ctx, repo.Root, "git", "rev-parse", "--quiet", "--verify", "HEAD")
	if err == nil && res.Code == 1 {
		return "", nil
	}
	if err := xshell.Check(res, err); err != nil {
		return "", fmt.Errorf("resolve checkpoint first parent: %w", err)
	}
	return strings.TrimSpace(string(res.Stdout)), nil
}

func validateCheckpointScope(ctx context.Context, repo *vcs.Repo, leftover []string) error {
	if slices.Contains(leftover, "substrate-baseline.json") {
		return errors.New("substrate-baseline.json carries changes outside agent ownership — resolve it before a path-scoped checkpoint")
	}
	if kitver.Major(repo.Root) < 1 {
		return nil
	}
	merging := false
	if repo.Kind == vcs.KindJJ {
		parents, err := gate.JJWorkingParents(ctx, repo.Root)
		if err != nil {
			return fmt.Errorf("resolve working-copy parents: %w", err)
		}
		merging = len(parents) > 1
	} else {
		merging = gitMerging(ctx, repo.Root)
	}
	if merging {
		return errors.New("a merge checkpoint needs all pending paths; resolve or set aside unowned changes first")
	}
	return nil
}

func writeCheckpointReceipt(ctx context.Context, repo *vcs.Repo, root, commit, publicationBookmark string, opts checkpointOpts) (string, error) {
	accepted := strings.Join(opts.accept, ",")
	if kitver.Major(root) >= 1 {
		id, err := receipt.WriteWithBaseTree(ctx, root, "checkpoint", commit, string(repo.Kind), opts.session, accepted, publicationBookmark, opts.comparisonTree)
		if err != nil {
			return "", fmt.Errorf("write the gate receipt: %w", err)
		}
		return id, nil
	}
	id, err := receipt.WriteWithPublicationBookmark(ctx, root, "checkpoint", commit, string(repo.Kind), opts.session, accepted, publicationBookmark)
	if err != nil {
		return "", fmt.Errorf("%w", err)
	}
	return id, nil
}

func gitMerging(ctx context.Context, root string) bool {
	res, err := xshell.RunInC(ctx, root, "git", "rev-parse", "--quiet", "--verify", "MERGE_HEAD")
	return err == nil && res.Code == 0
}

func gitCheckpointCommitArgs(ctx context.Context, root, message string, paths []string) ([]string, bool) {
	if kitver.Major(root) >= 1 && gitMerging(ctx, root) {
		return []string{"commit", "-m", message}, true
	}
	return append([]string{"--literal-pathspecs", "commit", "--only", "-m", message, "--"}, paths...), false
}

func resetCheckpointIndex(ctx context.Context, root string, paths []string, merging bool) {
	if !merging {
		_, _ = xshell.RunIn(ctx, root, "git", append([]string{"--literal-pathspecs", "reset", "--quiet", "--"}, paths...)...)
	}
}
