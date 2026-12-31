package transaction

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/logx"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

const (
	lockPoll = 200 * time.Millisecond

	lockRootNote     = "root"
	lockBaselineNote = "substrate-baseline.json"
	lockBaseNote     = "base"
	lockCommitNote   = "commit"

	nothingChanged = "it had changed nothing"
)

var lockWait = 10 * time.Minute

type repoLock struct {
	path string
	dir  *os.File
}

type deadLock struct {
	path, root string
}

type lockInspector func(ctx context.Context, dead deadLock) (state string, leftovers []string)

func lockRepo(ctx context.Context, repoRoot, lockPath string, inspect lockInspector) (*repoLock, error) {
	if kitver.Major(repoRoot) < 1 {
		err := os.Mkdir(lockPath, 0o700)
		if errors.Is(err, fs.ErrExist) {
			return nil, lockBusy(lockPath)
		}
		if err != nil {
			return nil, fmt.Errorf("cannot acquire lock %s: %w", lockPath, err)
		}
		return &repoLock{path: lockPath}, nil
	}
	deadline := time.Now().Add(lockWait)
	announced := false
	for {
		lock, err := createLock(repoRoot, lockPath)
		if !errors.Is(err, fs.ErrExist) {
			return lock, err
		}
		cleared, err := clearDeadLock(ctx, lockPath, inspect)
		if err != nil {
			return nil, err
		}
		if cleared {
			continue
		}
		if !time.Now().Before(deadline) {
			return nil, lockBusy(lockPath)
		}
		if !announced {
			logx.Err().Line("waiting for another substrate transaction to finish (%s exists)", lockPath)
			announced = true
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("stopped waiting for %s: %w", lockPath, context.Cause(ctx))
		case <-time.After(lockPoll):
		}
	}
}

func lockBusy(path string) error {
	return fmt.Errorf("another substrate transaction is in progress (%s exists)", path)
}

func createLock(root, path string) (*repoLock, error) {
	root, err := filepath.Abs(root)
	if err == nil {
		err = os.Mkdir(path, 0o700)
	}
	if err != nil {
		return nil, fmt.Errorf("cannot acquire lock %s: %w", path, err)
	}
	lock := &repoLock{path: path}
	if lock.dir, err = os.Open(path); err == nil {
		if syscall.Flock(int(lock.dir.Fd()), syscall.LOCK_EX) == nil {
			err = lock.note(lockRootNote, []byte(root))
		}
		err = errors.Join(err, lock.note("pid", []byte(strconv.Itoa(os.Getpid())+"\n")))
	}
	if err != nil {
		lock.release()
		return nil, fmt.Errorf("cannot acquire lock %s: %w", path, err)
	}
	return lock, nil
}

func clearDeadLock(ctx context.Context, path string, inspect lockInspector) (bool, error) {
	dir, err := os.Open(path)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist), nil
	}
	defer func() { _ = dir.Close() }()
	lock := &repoLock{path: path, dir: dir}
	if errors.Is(syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB), syscall.EWOULDBLOCK) {
		return false, nil
	}
	if !lock.owned() {
		return true, nil
	}
	dead := deadLock{path: path}
	pid, exited := lockHolderExited(path)
	root, signed := dead.note(lockRootNote)
	if !signed {
		if exited {
			return false, fmt.Errorf("a substrate transaction lock was left by exited process %d; remove %s and retry", pid, path)
		}
		return false, nil
	}
	dead.root = root
	state, leftovers := inspect(ctx, dead)
	if len(leftovers) > 0 {
		return false, fmt.Errorf("substrate process %d was killed in %s: %s; check that, then remove %s and retry", pid, root, strings.Join(leftovers, "; "), path)
	}
	lock.release()
	logx.Err().Line("cleared the lock of substrate process %d, which was killed in %s: %s", pid, root, state)
	return true, nil
}

func lockHolderExited(lockPath string) (int, bool) {
	raw, err := os.ReadFile(filepath.Join(lockPath, "pid"))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

func (d deadLock) note(name string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(d.path, name))
	return string(data), !errors.Is(err, fs.ErrNotExist)
}

func (l *repoLock) note(name string, data []byte) error {
	if l.dir == nil {
		return nil
	}
	path := filepath.Join(l.path, name)
	partial := path + ".partial"
	f, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err == nil {
		_, err = f.Write(data)
		err = errors.Join(err, f.Sync(), f.Close())
	}
	if err == nil {
		err = os.Rename(partial, path)
	}
	if err != nil {
		return fmt.Errorf("record the transaction state: %w", err)
	}
	return nil
}

func (l *repoLock) shared(ctx context.Context) context.Context {
	if l.dir == nil {
		return ctx
	}
	return xshell.Inherit(ctx, l.dir)
}

func (l *repoLock) owned() bool {
	held, err := l.dir.Stat()
	if err != nil {
		return false
	}
	current, err := os.Stat(l.path)
	return err == nil && os.SameFile(held, current)
}

func (l *repoLock) release() {
	if l.dir == nil {
		_ = os.RemoveAll(l.path)
		return
	}
	if l.owned() {
		retired := fmt.Sprintf("%s.%d", l.path, os.Getpid())
		if os.Rename(l.path, retired) != nil {
			retired = l.path
		}
		_ = os.RemoveAll(retired)
	}
	_ = l.dir.Close()
}
