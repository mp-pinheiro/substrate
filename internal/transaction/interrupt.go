package transaction

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/logx"
	"github.com/mp-pinheiro/substrate/internal/recovery"
	"github.com/mp-pinheiro/substrate/internal/vcs"
)

const signalSettle = 200 * time.Millisecond

type stopSignal syscall.Signal

func (s stopSignal) Error() string {
	return fmt.Sprintf("stopped by signal %d (%s)", int(s), syscall.Signal(s))
}

type interruption struct {
	context.Context
	signals chan os.Signal
}

func watchInterruption(ctx context.Context, repoRoot string) interruption {
	if kitver.Major(repoRoot) < 1 {
		return interruption{Context: ctx}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	watch := interruption{Context: ctx, signals: make(chan os.Signal, 1)}
	candidates := [...]os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}
	if active := slices.DeleteFunc(candidates[:], signal.Ignored); len(active) > 0 {
		signal.Notify(watch.signals, active...)
	}
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	go func() {
		received := <-watch.signals
		cancel(stopSignal(received.(syscall.Signal)))
	}()
	return watch
}

func (w interruption) stopped(err error) bool {
	if w.signals == nil || err == nil {
		return w.Err() != nil
	}
	select {
	case <-w.Done():
		return true
	case <-time.After(signalSettle):
		return false
	}
}

func (w interruption) finish(code int) int {
	if w.signals == nil {
		return code
	}
	signal.Stop(w.signals)
	var received stopSignal
	if code != 0 && errors.As(context.Cause(w), &received) {
		terminateBySignal(syscall.Signal(received))
	}
	return code
}

func emitLockFailure(ctx context.Context, opts checkpointOpts, major int, err error) int {
	if opts.stop.Err() != nil {
		return emitInterrupted(ctx, opts)
	}
	if major < 1 {
		logx.Err().Line("checkpoint blocked: %v", err)
		return ExitPreflight
	}
	return emitCheckpointFailure(opts, recovery.Report{
		Status: "blocked", Code: "checkpoint.lock", Owner: "user", Retry: "terminal",
		Summary: "checkpoint blocked by the lock of another substrate transaction", Details: []string{err.Error()},
		Next: "resolve the reported lock, then rerun checkpoint",
	}, ExitPreflight)
}

func emitInterrupted(ctx context.Context, opts checkpointOpts) int {
	report := recovery.Report{
		Status: "blocked", Code: "checkpoint.interrupted", Owner: "user", Retry: "terminal",
		Summary: "checkpoint interrupted before it committed; the pending work is unchanged",
		Details: []string{context.Cause(opts.stop).Error()},
		Next:    "rerun checkpoint to commit the pending work",
	}
	if err := opts.before.restore(ctx, nil); err != nil {
		report.Status = "incomplete"
		report.Summary = "checkpoint interrupted before it committed and its rollback was incomplete"
		report.Details = append(report.Details, err.Error())
		report.Next = "inspect the baseline and staged changes before rerunning checkpoint"
	}
	return emitCheckpointFailure(opts, report, 1)
}

func emitUnverified(ctx context.Context, repo *vcs.Repo, repoRoot, metadataDir, commit string, opts checkpointOpts) int {
	if result := completeCheckpointSession(ctx, repo, repoRoot, metadataDir, commit, nil, opts); result != 0 {
		return result
	}
	return emitCheckpointFailure(opts, recovery.Report{
		Status: "incomplete", Code: "checkpoint.interrupted", Owner: "user", Retry: "terminal",
		Summary: "checkpoint committed, then was interrupted during its final verification",
		Details: []string{"commit: " + commit, context.Cause(opts.stop).Error()},
		Next:    "keep the commit; the next push runs the gate on it",
	}, 1)
}
