package xshell

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestRunStopsACommandWhoseChildKeepsItsOutputOpen(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	start := time.Now()
	_, err := Run(ctx, "bash", "-c", "sleep 30 & wait")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v, want the cancellation", err)
	}
	if waited := time.Since(start); waited > stopDelay+time.Second {
		t.Fatalf("Run returned %v after it was cancelled", waited)
	}
}

func TestRunLetsACancelledCommandCleanUp(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	res, err := Run(ctx, "bash", "-c", "trap 'echo cleaned; exit' TERM; while :; do sleep 0.05; done")
	if !errors.Is(err, context.Canceled) || string(res.Stdout) != "cleaned\n" {
		t.Fatalf("Run = %q, %v, want the output of the cleanup and the cancellation", res.Stdout, err)
	}
}

func TestRunPipeBlamesAFailedCommandBeforeItsOutput(t *testing.T) {
	unreadable := errors.New("unreadable output")
	read := func(out io.Reader) error {
		if _, err := io.ReadFull(out, make([]byte, 4)); err != nil {
			t.Errorf("the command printed nothing: %v", err)
		}
		return unreadable
	}
	const flood = "yes | head -c 1000000; "
	for script, want := range map[string]string{
		flood + "exit 0":        "unreadable output",
		flood + "exit 3":        "exited 3",
		flood + "kill -KILL $$": "killed by signal 9 (killed)",
	} {
		if err := ExitErr(RunPipe(context.Background(), nil, read, "bash", "-c", script)); err == nil || err.Error() != want {
			t.Errorf("%s: err = %v, want %q", script, err, want)
		}
	}
}

func TestRunKeepsTheOutputOfABackgroundChild(t *testing.T) {
	res, err := Run(context.Background(), "bash", "-c", "(sleep 0.3; echo late) & echo now")
	if err != nil || res.Code != 0 || string(res.Stdout) != "now\nlate\n" {
		t.Fatalf("Run = %q, exit %d, %v, want both lines", res.Stdout, res.Code, err)
	}
}
