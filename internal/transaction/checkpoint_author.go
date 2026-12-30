package transaction

import (
	"context"
	"errors"
	"fmt"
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
	if opts.stop.Err() != nil {
		return "", "", fmt.Errorf("checkpoint interrupted: %w", context.Cause(opts.stop))
	}
	if err := opts.lock.note(lockBaseNote, []byte(base)); err != nil {
		return "", "", err
	}
	if opts.authorPolicy == nil {
		return commitPathsFn(ctx, repo, opts, base, paths)
	}
	var restore func(context.Context, string) error
	if repo.Kind == vcs.KindJJ {
		op := jjOpID(ctx, repo)
		if op == "" {
			return "", "", &checkpointAuthorError{cause: fmt.Errorf("cannot save the Jujutsu operation for author rollback")}
		}
		restore = func(ctx context.Context, _ string) error {
			return opts.before.restore(ctx, func() error {
				res, err := xshell.RunIn(ctx, repo.Root, "jj", "op", "restore", op)
				if err := xshell.Check(res, err); err != nil {
					return fmt.Errorf("restore Jujutsu operation %s: %w", op, err)
				}
				return nil
			})
		}
	} else {
		restore = func(ctx context.Context, commit string) error {
			return opts.before.restore(ctx, func() error {
				parents, err := xshell.RunInC(ctx, repo.Root, "git", "rev-list", "-n1", "--parents", commit)
				if err := xshell.Check(parents, err); err != nil {
					return fmt.Errorf("inspect the checkpoint commit's parents: %w", err)
				}
				revisions := strings.Fields(string(parents.Stdout))
				args := []string{"update-ref", "HEAD", base, commit}
				if base == "" && len(revisions) == 1 {
					args = []string{"update-ref", "-d", "HEAD", commit}
				} else if len(revisions) < 2 || revisions[1] != base {
					return fmt.Errorf("checkpoint base %q is not the first parent of Git HEAD", base)
				}
				res, runErr := xshell.RunIn(ctx, repo.Root, "git", args...)
				if err := xshell.Check(res, runErr); err != nil {
					return fmt.Errorf("restore Git HEAD from %s to %s: %w", commit, base, err)
				}
				return nil
			})
		}
	}
	commit, out, err := commitPathsFn(ctx, repo, opts, base, paths)
	if err != nil {
		return commit, out, err
	}
	if err := opts.authorPolicy.CheckRecordedAuthor(ctx, repo, commit, opts.authorEmail); err != nil {
		return "", out, &checkpointAuthorError{cause: err, rollback: restore(context.WithoutCancel(ctx), commit)}
	}
	return commit, out, nil
}
