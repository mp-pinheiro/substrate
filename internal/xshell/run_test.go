package xshell

import (
	"context"
	"errors"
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

func TestRunKeepsTheOutputOfABackgroundChild(t *testing.T) {
	res, err := Run(context.Background(), "bash", "-c", "(sleep 0.3; echo late) & echo now")
	if err != nil || res.Code != 0 || string(res.Stdout) != "now\nlate\n" {
		t.Fatalf("Run = %q, exit %d, %v, want both lines", res.Stdout, res.Code, err)
	}
}
