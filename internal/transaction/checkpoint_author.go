package transaction

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/recovery"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type checkpointAuthorError struct {
	cause    error
	rollback error
}

func (e *checkpointAuthorError) Error() string { return e.cause.Error() }

func checkpointAuthorReport(err error) recovery.Report {
	return recovery.Report{
		Status: "blocked", Code: "checkpoint.author", Owner: "user", Retry: "terminal",
		Summary: "checkpoint blocked by CODEOWNERS author policy", Details: []string{err.Error()},
		Next: "check the author identity and CODEOWNERS policy before rerunning checkpoint",
	}
}

func handleCheckpointAuthorFailure(opts checkpointOpts, err error, restore func()) (int, bool) {
	var authorErr *checkpointAuthorError
	if !errors.As(err, &authorErr) {
		return 0, false
	}
	report := checkpointAuthorReport(err)
	if authorErr.rollback != nil {
		report.Status = "incomplete"
		report.Summary = "checkpoint could not roll back after an author check failed"
		report.Details = append(report.Details, authorErr.rollback.Error())
		report.Next = "inspect the local commit and working state before attempting another checkpoint"
	} else if restore != nil {
		restore()
	}
	return emitCheckpointFailure(opts, report, ExitPreflight), true
}

func commitWithAuthorPolicy(ctx context.Context, repo *vcs.Repo, opts checkpointOpts, base string, paths []string) (string, string, error) {
	if opts.authorPolicy == nil {
		return commitPathsFn(ctx, repo, repo.Root, opts.message, paths)
	}
	var restore func(context.Context, string) error
	if repo.Kind == vcs.KindJJ {
		op := jjOpID(ctx, repo)
		if op == "" {
			return "", "", &checkpointAuthorError{cause: fmt.Errorf("cannot save the Jujutsu operation for author rollback")}
		}
		restore = func(ctx context.Context, _ string) error {
			res, err := xshell.RunIn(ctx, repo.Root, "jj", "op", "restore", op)
			if err := xshell.Check(res, err); err != nil {
				return fmt.Errorf("restore Jujutsu operation %s: %w", op, err)
			}
			return nil
		}
	} else {
		var err error
		restore, err = gitAuthorRollback(ctx, repo.Root, base)
		if err != nil {
			return "", "", &checkpointAuthorError{cause: err}
		}
	}
	commit, out, err := commitPathsFn(ctx, repo, repo.Root, opts.message, paths)
	if err != nil {
		return commit, out, err
	}
	if err := opts.authorPolicy.CheckRecordedAuthor(ctx, repo, commit, opts.authorEmail); err != nil {
		return "", out, &checkpointAuthorError{cause: err, rollback: restore(context.WithoutCancel(ctx), commit)}
	}
	return commit, out, nil
}

func gitAuthorRollback(ctx context.Context, root, base string) (func(context.Context, string) error, error) {
	res, runErr := xshell.RunIn(ctx, root, "git", "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err := xshell.Check(res, runErr); err != nil {
		return nil, fmt.Errorf("could not locate the Git index for author rollback: %w", err)
	}
	path := strings.TrimSuffix(string(res.Stdout), "\n")
	index, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("could not save the Git index for author rollback: %w", err)
	}
	return func(ctx context.Context, commit string) (rollbackErr error) {
		lock := path + ".lock"
		staged, err := os.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			return fmt.Errorf("lock Git index for author rollback: %w", err)
		}
		ownsLock := true
		defer func() {
			if ownsLock {
				if err := os.Remove(lock); err != nil && !errors.Is(err, os.ErrNotExist) {
					rollbackErr = errors.Join(rollbackErr, fmt.Errorf("remove Git index rollback lock: %w", err))
				}
			}
		}()
		_, writeErr := staged.Write(index)
		if err := errors.Join(writeErr, staged.Close()); err != nil {
			return fmt.Errorf("write Git index rollback lock: %w", err)
		}
		res, runErr := xshell.RunIn(ctx, root, "git", "update-ref", "HEAD", base, commit)
		if err := xshell.Check(res, runErr); err != nil {
			return fmt.Errorf("restore Git HEAD from %s to %s: %w", commit, base, err)
		}
		if index == nil {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("restore absent Git index: %w", err)
			}
			return nil
		}
		if err := os.Rename(lock, path); err != nil {
			return fmt.Errorf("restore Git index: %w", err)
		}
		ownsLock = false
		return nil
	}, nil
}
