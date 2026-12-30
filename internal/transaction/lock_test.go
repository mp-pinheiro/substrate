package transaction

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func kitRoot(t *testing.T, version string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".substrate"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".substrate", "VERSION"), []byte(version+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func newLockPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "substrate-checkpoint.lock")
}

func olderEngineLock(t *testing.T, pid int) string {
	t.Helper()
	lockPath := newLockPath(t)
	if err := os.Mkdir(lockPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lockPath, "pid"), []byte(strconv.Itoa(pid)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return lockPath
}

func leaving(leftovers ...string) lockInspector {
	return func(context.Context, deadLock) (string, []string) { return nothingChanged, leftovers }
}

func takeLock(t *testing.T, lockPath string) *repoLock {
	t.Helper()
	lock, err := lockRepo(context.Background(), kitRoot(t, "1.0.0"), lockPath, leaving())
	if err != nil {
		t.Fatalf("lockRepo: %v", err)
	}
	return lock
}

func killHolder(t *testing.T, lock *repoLock) {
	t.Helper()
	if err := lock.dir.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestLockRepoWaitsForLiveHolder(t *testing.T) {
	for name, hold := range map[string]func(*testing.T) (string, func()){
		"this engine": func(t *testing.T) (string, func()) {
			lock := takeLock(t, newLockPath(t))
			return lock.path, lock.release
		},
		"an older engine": func(t *testing.T) (string, func()) {
			lockPath := olderEngineLock(t, os.Getpid())
			return lockPath, func() { _ = os.RemoveAll(lockPath) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			lockPath, release := hold(t)
			start := time.Now()
			time.AfterFunc(300*time.Millisecond, release)
			lock := takeLock(t, lockPath)
			defer lock.release()
			if waited := time.Since(start); waited < 300*time.Millisecond {
				t.Fatalf("lockRepo returned after %v while the holder still held the lock", waited)
			}
			raw, err := os.ReadFile(filepath.Join(lockPath, "pid"))
			if err != nil || strings.TrimSpace(string(raw)) != strconv.Itoa(os.Getpid()) {
				t.Fatalf("lock pid = %q (%v), want %d", raw, err, os.Getpid())
			}
		})
	}
}

func TestLockRepoStopsWaitingAtTheBound(t *testing.T) {
	previous := lockWait
	lockWait = 250 * time.Millisecond
	t.Cleanup(func() { lockWait = previous })
	held := takeLock(t, newLockPath(t))
	defer held.release()
	start := time.Now()
	_, err := lockRepo(context.Background(), kitRoot(t, "1.0.0"), held.path, leaving())
	if err == nil || !strings.Contains(err.Error(), "another substrate transaction is in progress") {
		t.Fatalf("lockRepo = %v, want the in-progress error", err)
	}
	if waited := time.Since(start); waited < lockWait {
		t.Fatalf("lockRepo gave up after %v, before the %v bound", waited, lockWait)
	}
}

func TestLockRepoStopsWaitingWhenInterrupted(t *testing.T) {
	held := takeLock(t, newLockPath(t))
	defer held.release()
	ctx, cancel := context.WithCancelCause(context.Background())
	time.AfterFunc(300*time.Millisecond, func() { cancel(stopSignal(syscall.SIGTERM)) })
	start := time.Now()
	_, err := lockRepo(ctx, kitRoot(t, "1.0.0"), held.path, leaving())
	var received stopSignal
	if !errors.As(err, &received) || received != stopSignal(syscall.SIGTERM) {
		t.Fatalf("lockRepo = %v, want the signal that stopped it", err)
	}
	if waited := time.Since(start); waited > 2*time.Second {
		t.Fatalf("lockRepo waited %v after it was interrupted", waited)
	}
	if !held.owned() {
		t.Fatal("an interrupted wait took the lock from its holder")
	}
}

func TestLockRepoClearsTheLockOfAKilledHolder(t *testing.T) {
	killed := takeLock(t, newLockPath(t))
	killHolder(t, killed)
	start := time.Now()
	lock := takeLock(t, killed.path)
	defer lock.release()
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("lockRepo waited %v on a killed holder whose process id is in use again", waited)
	}
}

func TestLockRepoKeepsTheLockOfAKilledHolderThatLeftChanges(t *testing.T) {
	killed := takeLock(t, newLockPath(t))
	killHolder(t, killed)
	for range 2 {
		_, err := lockRepo(context.Background(), kitRoot(t, "1.0.0"), killed.path, leaving("one change", "another change"))
		if err == nil || !strings.Contains(err.Error(), "one change; another change") || !strings.Contains(err.Error(), "remove "+killed.path) {
			t.Fatalf("lockRepo = %v, want both changes and the lock to remove", err)
		}
	}
	if _, err := os.Stat(killed.path); err != nil {
		t.Fatalf("lockRepo removed the lock: %v", err)
	}
}

func TestLockRepoRefusesTheLockOfAnExitedOlderEngine(t *testing.T) {
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.ProcessState.Pid()
	lockPath := olderEngineLock(t, pid)
	start := time.Now()
	_, err := lockRepo(context.Background(), kitRoot(t, "1.0.0"), lockPath, leaving())
	if err == nil || !strings.Contains(err.Error(), "left by exited process "+strconv.Itoa(pid)) {
		t.Fatalf("lockRepo = %v, want the exited-holder error", err)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("lockRepo waited %v on a lock whose holder had exited", waited)
	}
	if _, statErr := os.Stat(lockPath); statErr != nil {
		t.Fatalf("lockRepo removed the stale lock: %v", statErr)
	}
}

func TestReleaseLeavesTheLockOfTheNextHolder(t *testing.T) {
	first := takeLock(t, newLockPath(t))
	if err := os.RemoveAll(first.path); err != nil {
		t.Fatal(err)
	}
	second := takeLock(t, first.path)
	defer second.release()
	first.release()
	if !second.owned() {
		t.Fatal("releasing a lock that was removed by hand released the next holder's lock")
	}
}

func TestLockRepoOnZeroKitFailsAtOnce(t *testing.T) {
	lockPath := olderEngineLock(t, os.Getpid())
	start := time.Now()
	_, err := lockRepo(context.Background(), kitRoot(t, "0.4.7"), lockPath, leaving())
	if err == nil || err.Error() != "another substrate transaction is in progress ("+lockPath+" exists)" {
		t.Fatalf("lockRepo = %v, want the unchanged in-progress error", err)
	}
	if waited := time.Since(start); waited > lockPoll {
		t.Fatalf("a 0.x lock waited %v", waited)
	}
	free := filepath.Join(t.TempDir(), "free.lock")
	lock, err := lockRepo(context.Background(), kitRoot(t, "0.4.7"), free, leaving())
	if err != nil {
		t.Fatalf("lockRepo on a free 0.x lock: %v", err)
	}
	if entries, err := os.ReadDir(free); err != nil || len(entries) != 0 {
		t.Fatalf("a 0.x lock holds %v (%v), want an empty directory", entries, err)
	}
	lock.release()
	if _, err := os.Stat(free); !os.IsNotExist(err) {
		t.Fatalf("a released 0.x lock still exists: %v", err)
	}
}
