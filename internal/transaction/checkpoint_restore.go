package transaction

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mp-pinheiro/substrate/internal/logx"
	"github.com/mp-pinheiro/substrate/internal/recovery"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type checkpointFile struct {
	path    string
	data    []byte
	mode    fs.FileMode
	modTime time.Time
}

type checkpointSnapshot struct {
	baseline        checkpointFile
	index           *checkpointIndexUndo
	baselineChanged bool
	done            bool
}

func saveCheckpointFile(path string) (checkpointFile, error) {
	before := checkpointFile{path: path}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return before, nil
	}
	if err != nil {
		return before, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return before, fmt.Errorf("inspect %s: %w", path, err)
	}
	before.data, err = io.ReadAll(f)
	if err != nil {
		return before, fmt.Errorf("read %s: %w", path, err)
	}
	before.mode, before.modTime = info.Mode().Perm(), info.ModTime()
	return before, nil
}

func snapshotCheckpoint(baseline string) (*checkpointSnapshot, error) {
	ledger, err := saveCheckpointFile(baseline)
	if err != nil {
		return nil, err
	}
	if ledger.data == nil {
		return nil, fmt.Errorf("checkpoint baseline %s is missing", baseline)
	}
	return &checkpointSnapshot{baseline: ledger}, nil
}

func inspectDeadCheckpoint(ctx context.Context, dead deadLock) (string, []string) {
	if commit, made := dead.note(lockCommitNote); made {
		return fmt.Sprintf("it had committed %s but did not finish verifying it", commit), nil
	}
	original, saved := dead.note(lockBaselineNote)
	if !saved {
		return nothingChanged, nil
	}
	var leftovers []string
	if base, committing := dead.note(lockBaseNote); committing {
		revision, index, err := checkoutState(ctx, dead.root)
		if err != nil {
			return "", []string{fmt.Sprintf("it was committing on top of %s and the checkout cannot be read: %v", base, err)}
		}
		if revision != base {
			return "", []string{fmt.Sprintf("it was committing on top of %s and the checkout is now at %s", base, revision)}
		}
		leftovers = index
	}
	baseline := filepath.Join(dead.root, "substrate-baseline.json")
	if current, err := os.ReadFile(baseline); err != nil || string(current) != original {
		leftovers = append(leftovers, fmt.Sprintf("%s differs from the copy it saved in %s", baseline, filepath.Join(dead.path, lockBaselineNote)))
	}
	return nothingChanged, leftovers
}

func checkoutState(ctx context.Context, root string) (revision string, index []string, err error) {
	repo, err := DetectRepo(root)
	if err != nil {
		return "", nil, err
	}
	revision, err = checkpointRevision(ctx, repo)
	if err != nil || repo.Kind == vcs.KindJJ {
		return revision, nil, err
	}
	res, err := xshell.RunInC(ctx, root, "git", "diff", "--cached", "--name-only", "-z")
	if err := xshell.Check(res, err); err != nil {
		return "", nil, fmt.Errorf("list the staged paths: %w", err)
	}
	if staged := strings.FieldsFunc(string(res.Stdout), func(r rune) bool { return r == 0 }); len(staged) > 0 {
		index = append(index, "these paths are staged: "+checkpointIndexPaths(staged))
	}
	path, err := locateCheckpointIndex(ctx, root)
	if err != nil {
		return "", nil, err
	}
	if _, err := os.Lstat(path + ".lock"); err == nil {
		index = append(index, fmt.Sprintf("the Git index is locked by %s.lock", path))
	}
	return revision, index, nil
}

func (s *checkpointSnapshot) keep() {
	if s != nil {
		s.done = true
	}
}

func (s *checkpointSnapshot) abort(ctx context.Context) {
	if err := s.restore(ctx, nil); err != nil {
		logx.Err().Line("checkpoint rollback incomplete: %v", err)
	}
}

func (s *checkpointSnapshot) restore(ctx context.Context, rewind func() error) error {
	if s == nil || s.done {
		return nil
	}
	s.done = true
	restoreBaseline := s.baselineChanged
	if rewind != nil {
		restoreBaseline = false
		rewindCommit := rewind
		rewind = func() error {
			err := rewindCommit()
			restoreBaseline = err == nil && s.baselineChanged
			return err
		}
	}
	err := s.index.restore(context.WithoutCancel(ctx), rewind)
	if restoreBaseline {
		return errors.Join(err, s.baseline.restoreBaseline())
	}
	return err
}

func (before checkpointFile) unchanged() bool {
	after, err := saveCheckpointFile(before.path)
	return err == nil && after.mode == before.mode && after.modTime.Equal(before.modTime) &&
		(after.data == nil) == (before.data == nil) && bytes.Equal(after.data, before.data)
}

func writeCheckpointFile(f *os.File, before checkpointFile) error {
	_, writeErr := f.Write(before.data)
	modeErr := f.Chmod(before.mode)
	if err := errors.Join(writeErr, modeErr, f.Close()); err != nil {
		return err
	}
	if err := os.Chtimes(f.Name(), time.Time{}, before.modTime); err != nil {
		return fmt.Errorf("restore the snapshot timestamp: %w", err)
	}
	return nil
}

func (before checkpointFile) restoreBaseline() error {
	if before.unchanged() {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(before.path), "substrate-baseline.json.*")
	if err != nil {
		return fmt.Errorf("stage the original baseline: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := writeCheckpointFile(tmp, before); err != nil {
		return fmt.Errorf("write the original baseline: %w", err)
	}
	if err := os.Rename(tmp.Name(), before.path); err != nil {
		return fmt.Errorf("restore the original baseline: %w", err)
	}
	return nil
}

func legacyBaselineBackup(snapshot *checkpointSnapshot, path string) ([]byte, error) {
	if snapshot != nil {
		return snapshot.baseline.data, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read the original baseline: %w", err)
	}
	return data, nil
}

func restoreLegacyBaseline(path string, backup []byte) {
	staged, err := os.CreateTemp(filepath.Dir(path), "substrate-baseline.json.*")
	if err != nil {
		return
	}
	stagedPath := staged.Name()
	_ = staged.Close()
	_ = os.WriteFile(stagedPath, backup, 0644)
	_ = os.Rename(stagedPath, path)
}

type checkpointCommitLookupError struct{ cause error }

func (e *checkpointCommitLookupError) Error() string { return e.cause.Error() }
func (e *checkpointCommitLookupError) Unwrap() error { return e.cause }

func emitCommitFailure(ctx context.Context, opts checkpointOpts, err error, path string, backup []byte, baselineChanged bool) int {
	var legacyRestore func()
	if opts.before != nil {
		var lookup *checkpointCommitLookupError
		if errors.As(err, &lookup) {
			opts.before.keep()
			return emitCheckpointFailure(opts, recovery.Report{
				Status: "incomplete", Code: "checkpoint.incomplete", Owner: "user", Retry: "terminal",
				Summary: "checkpoint committed but could not resolve the new revision", Details: []string{err.Error()},
				Next: "preserve the local commit and inspect the repository before rerunning checkpoint",
			}, 1)
		}
		var authorErr *checkpointAuthorError
		if errors.As(err, &authorErr) {
			if authorErr.rollback == nil {
				authorErr.rollback = opts.before.restore(ctx, nil)
			}
		} else if opts.stop.stopped(err) {
			return emitInterrupted(ctx, opts)
		} else if rollbackErr := opts.before.restore(ctx, nil); rollbackErr != nil {
			return emitCheckpointFailure(opts, recovery.Report{
				Status: "incomplete", Code: "checkpoint.rollback", Owner: "user", Retry: "terminal",
				Summary: "checkpoint commit failed and rollback was incomplete", Details: []string{err.Error(), rollbackErr.Error()},
				Next: "inspect the baseline and staged changes before rerunning checkpoint",
			}, 1)
		}
	} else if baselineChanged && backup != nil {
		legacyRestore = func() { restoreLegacyBaseline(path, backup) }
	}
	if result, handled := handleCheckpointAuthorFailure(opts, err, legacyRestore); handled {
		return result
	}
	if legacyRestore != nil {
		legacyRestore()
	}
	return emitCheckpointFailure(opts, recovery.Report{
		Status: "blocked", Code: "checkpoint.commit", Owner: "user", Retry: "terminal",
		Summary: "checkpoint commit failed", Details: []string{err.Error()},
		Next: "repair the reported commit failure, then rerun checkpoint",
	}, 1)
}
