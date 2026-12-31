package xshell

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const stopDelay = 2 * time.Second

type Result struct {
	Stdout []byte
	Stderr []byte
	Code   int
	Signal syscall.Signal
}

type runOpts struct {
	dir      string
	stdin    []byte
	stdout   io.Writer
	localeC  bool
	extraEnv []string
}

type inheritedFile struct{}

func Inherit(ctx context.Context, file *os.File) context.Context {
	return context.WithValue(ctx, inheritedFile{}, file)
}

func run(ctx context.Context, name string, args []string, opts runOpts) (Result, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Cancel = func() error {
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			return fmt.Errorf("stop %s: %w", name, err)
		}
		return nil
	}
	if ctx.Done() != nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	}
	if file, ok := ctx.Value(inheritedFile{}).(*os.File); ok {
		cmd.ExtraFiles = []*os.File{file}
	}
	cmd.Dir = opts.dir
	if opts.stdin != nil {
		cmd.Stdin = bytes.NewReader(opts.stdin)
	}
	if opts.localeC || len(opts.extraEnv) > 0 {
		cmd.Env = os.Environ()
		if len(opts.extraEnv) > 0 {
			cmd.Env = append(cmd.Env, opts.extraEnv...)
		}
		if opts.localeC {
			cmd.Env = append(cmd.Env, "LC_ALL=C")
		}
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	if opts.stdout != nil {
		cmd.Stdout = opts.stdout
	}
	cmd.Stderr = &stderr

	result := Result{Code: -1}
	err := cmd.Start()
	if err == nil {
		finished := make(chan error, 1)
		go func() { finished <- cmd.Wait() }()
		select {
		case err = <-finished:
		case <-ctx.Done():
			select {
			case err = <-finished:
			case <-time.After(stopDelay):
				_ = cmd.Process.Kill()
				return result, fmt.Errorf("xshell: run %s: %w", name, ctx.Err())
			}
		}
	}
	result.Stdout = stdout.Bytes()
	result.Stderr = stderr.Bytes()

	if err == nil {
		result.Code = 0
		return result, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return result, fmt.Errorf("xshell: run %s: %w", name, ctxErr)
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.Code = exitErr.ExitCode()
		result.Signal = KillSignal(exitErr.ProcessState)
		return result, nil
	}
	return result, fmt.Errorf("xshell: run %s: %w", name, err)
}

func KillSignal(state *os.ProcessState) syscall.Signal {
	if state == nil {
		return 0
	}
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return status.Signal()
	}
	return 0
}

func ExitErr(res Result, err error) error {
	if err != nil {
		return err
	}
	if res.Signal != 0 {
		return fmt.Errorf("killed by signal %d (%s)", res.Signal, res.Signal)
	}
	if res.Code != 0 {
		return fmt.Errorf("exited %d", res.Code)
	}
	return nil
}

func Check(res Result, err error) error {
	if err = ExitErr(res, err); err == nil {
		return nil
	}
	if msg := strings.TrimSpace(string(res.Stderr)); msg != "" {
		return fmt.Errorf("%w: %s", err, msg)
	}
	return err
}

func Run(ctx context.Context, name string, args ...string) (Result, error) {
	return run(ctx, name, args, runOpts{})
}

func RunPipe(ctx context.Context, stdin []byte, read func(io.Reader) error, name string, args ...string) (Result, error) {
	out, in := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := read(out)
		_, _ = io.Copy(io.Discard, out)
		done <- err
	}()
	res, err := run(ctx, name, args, runOpts{stdin: stdin, stdout: in})
	_ = in.Close()
	readErr := <-done
	if err == nil && res.Code == 0 {
		err = readErr
	}
	return res, err
}

func RunIn(ctx context.Context, dir string, name string, args ...string) (Result, error) {
	return run(ctx, name, args, runOpts{dir: dir})
}

func RunStdin(ctx context.Context, dir string, stdin []byte, name string, args ...string) (Result, error) {
	return run(ctx, name, args, runOpts{dir: dir, stdin: stdin})
}

func RunC(ctx context.Context, name string, args ...string) (Result, error) {
	return run(ctx, name, args, runOpts{localeC: true})
}

func RunInC(ctx context.Context, dir string, name string, args ...string) (Result, error) {
	return run(ctx, name, args, runOpts{dir: dir, localeC: true})
}

func RunStdinC(ctx context.Context, dir string, stdin []byte, name string, args ...string) (Result, error) {
	return run(ctx, name, args, runOpts{dir: dir, stdin: stdin, localeC: true})
}

func RunInEnv(ctx context.Context, dir string, env []string, name string, args ...string) (Result, error) {
	return run(ctx, name, args, runOpts{dir: dir, extraEnv: env})
}

func Have(bin string) bool {
	_, err := exec.LookPath(bin)
	return err == nil
}

func EngineBin() (string, error) {
	if bin := os.Getenv("SUBSTRATE_ENGINE_BIN"); bin != "" {
		return bin, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("xshell: resolve engine binary: %w", err)
	}
	return exe, nil
}
