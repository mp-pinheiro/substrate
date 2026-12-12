package transaction

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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

func holdLock(t *testing.T, pid int) string {
	t.Helper()
	lockPath := filepath.Join(t.TempDir(), "substrate-checkpoint.lock")
	if err := os.Mkdir(lockPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lockPath, "pid"), []byte(strconv.Itoa(pid)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return lockPath
}

func TestLockRepoWaitsForLiveHolder(t *testing.T) {
	lockPath := holdLock(t, os.Getpid())
	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = os.RemoveAll(lockPath)
	}()
	start := time.Now()
	if err := LockRepo(kitRoot(t, "1.0.0"), lockPath); err != nil {
		t.Fatalf("LockRepo: %v", err)
	}
	defer Unlock(lockPath)
	if waited := time.Since(start); waited < 300*time.Millisecond {
		t.Fatalf("LockRepo returned after %v while the holder still held the lock", waited)
	}
	raw, err := os.ReadFile(filepath.Join(lockPath, "pid"))
	if err != nil || strings.TrimSpace(string(raw)) != strconv.Itoa(os.Getpid()) {
		t.Fatalf("lock pid = %q (%v), want %d", raw, err, os.Getpid())
	}
}

func TestLockRepoStopsWaitingAtTheBound(t *testing.T) {
	previous := lockWait
	lockWait = 250 * time.Millisecond
	t.Cleanup(func() { lockWait = previous })
	lockPath := holdLock(t, os.Getpid())
	start := time.Now()
	err := LockRepo(kitRoot(t, "1.0.0"), lockPath)
	if err == nil || !strings.Contains(err.Error(), "another substrate transaction is in progress") {
		t.Fatalf("LockRepo = %v, want the in-progress error", err)
	}
	if waited := time.Since(start); waited < lockWait {
		t.Fatalf("LockRepo gave up after %v, before the %v bound", waited, lockWait)
	}
}

func TestLockRepoRefusesLockOfExitedHolder(t *testing.T) {
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.ProcessState.Pid()
	lockPath := holdLock(t, pid)
	start := time.Now()
	err := LockRepo(kitRoot(t, "1.0.0"), lockPath)
	if err == nil || !strings.Contains(err.Error(), "left by exited process "+strconv.Itoa(pid)) {
		t.Fatalf("LockRepo = %v, want the exited-holder error", err)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("LockRepo waited %v on a lock whose holder had exited", waited)
	}
	if _, statErr := os.Stat(lockPath); statErr != nil {
		t.Fatalf("LockRepo removed the stale lock: %v", statErr)
	}
}

func TestLockRepoOnZeroKitFailsAtOnce(t *testing.T) {
	lockPath := holdLock(t, os.Getpid())
	start := time.Now()
	err := LockRepo(kitRoot(t, "0.4.7"), lockPath)
	if err == nil || err.Error() != "another substrate transaction is in progress ("+lockPath+" exists)" {
		t.Fatalf("LockRepo = %v, want the unchanged in-progress error", err)
	}
	if waited := time.Since(start); waited > lockPoll {
		t.Fatalf("a 0.x lock waited %v", waited)
	}
	free := filepath.Join(t.TempDir(), "free.lock")
	if err := LockRepo(kitRoot(t, "0.4.7"), free); err != nil {
		t.Fatalf("LockRepo on a free 0.x lock: %v", err)
	}
	defer Unlock(free)
	if _, err := os.Stat(filepath.Join(free, "pid")); !os.IsNotExist(err) {
		t.Fatalf("a 0.x lock recorded a pid file: %v", err)
	}
}
