package transaction

import (
	"context"
	"fmt"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

func commitPathsFn(ctx context.Context, repo *vcs.Repo, opts checkpointOpts, base string, paths []string) (commit, out string, err error) {
	if repo.Kind == vcs.KindJJ {
		commit, out, err = commitJJ(ctx, repo, opts.message, paths)
	} else {
		commit, out, err = commitGit(ctx, repo.Root, opts, paths)
	}
	if err != nil && opts.stop.stopped(err) {
		if landed, lookupErr := checkpointRevision(ctx, repo); lookupErr == nil && landed != base {
			return landed, out, nil
		}
	}
	return commit, out, err
}

func commitJJ(ctx context.Context, repo *vcs.Repo, message string, paths []string) (string, string, error) {
	args := append([]string{"commit", "--message", message, "--"}, vcs.JJFilePatterns(paths)...)
	res, runErr := xshell.RunIn(ctx, repo.Root, "jj", args...)
	output := string(res.Stdout)
	if err := xshell.ExitErr(res, runErr); err != nil {
		return "", output + string(res.Stderr), fmt.Errorf("jj commit rejected the transaction: %w", err)
	}
	revRes, revErr := xshell.RunIn(ctx, repo.Root, "jj", "log", "-r", "@-", "--no-graph", "-T", "commit_id")
	if err := xshell.Check(revRes, revErr); err != nil {
		return "", output, &checkpointCommitLookupError{cause: fmt.Errorf("cannot resolve commit id: %w", err)}
	}
	return strings.TrimSpace(string(revRes.Stdout)), output, nil
}

func commitGit(ctx context.Context, repoRoot string, opts checkpointOpts, paths []string) (string, string, error) {
	if opts.before != nil {
		undo, out, err := stageCheckpointIndex(opts.stop, repoRoot, paths)
		if err != nil {
			return "", out, err
		}
		opts.before.index = undo
	} else {
		addArgs := append([]string{"--literal-pathspecs", "add", "--"}, paths...)
		addRes, addErr := xshell.RunIn(ctx, repoRoot, "git", addArgs...)
		if addErr != nil || addRes.Code != 0 {
			return "", string(addRes.Stderr), fmt.Errorf("git could not stage the owned paths")
		}
	}
	commitArgs, merging := gitCheckpointCommitArgs(ctx, repoRoot, opts.message, paths)
	commitRes, commitErr := xshell.RunIn(ctx, repoRoot, "git", commitArgs...)
	output := string(commitRes.Stdout)
	if err := xshell.ExitErr(commitRes, commitErr); err != nil {
		if opts.before == nil && kitver.Major(repoRoot) < 1 {
			resetCheckpointIndex(ctx, repoRoot, paths, merging)
		}
		return "", output + string(commitRes.Stderr), fmt.Errorf("git commit rejected the transaction: %w", err)
	}
	revRes, revErr := xshell.RunIn(ctx, repoRoot, "git", "rev-parse", "HEAD")
	if err := xshell.Check(revRes, revErr); err != nil {
		return "", output, &checkpointCommitLookupError{cause: fmt.Errorf("cannot resolve commit hash: %w", err)}
	}
	return strings.TrimSpace(string(revRes.Stdout)), output, nil
}
