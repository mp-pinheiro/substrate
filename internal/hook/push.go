package hook

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/authorpolicy"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/lazyre"
	"github.com/mp-pinheiro/substrate/internal/policy"
)

var rawJJPush = lazyre.MustCompile(`(?:^|[[:space:];&|(])(?:[^[:space:];&|()]+/)?jj(?:[[:blank:]]+[^;&|()\n]*?)?[[:blank:]]+git[[:blank:]]+push(?:$|[[:space:];&|)])`)

// runMergedPush reproduces bash's `2>&1`: a shared pipe fd preserves real
// write order, which separate stdout/stderr buffers cannot.
func runMergedPush(ctx context.Context, dir, name string, args ...string) (string, int, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return "", -1, fmt.Errorf("hook: open pipe: %w", err)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Stdout = w
	cmd.Stderr = w
	var buf bytes.Buffer
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(&buf, r)
		close(done)
	}()
	runErr := cmd.Run()
	_ = w.Close()
	<-done
	_ = r.Close()

	if runErr == nil {
		return buf.String(), 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		return buf.String(), exitErr.ExitCode(), nil
	}
	return buf.String(), -1, fmt.Errorf("hook: run %s: %w", name, runErr)
}

func dispatchGateBeforePush(ctx context.Context, e env, payload hookPayload) int {
	var cmd string
	if !payload.malformed {
		cmd, _ = jqAlt(payload.value, "tool_input.command")
	}
	if rawJJPush.MatchString(cmd) {
		if decision := checkRawJJPush(e.repoRoot); decision.Level == policy.LevelBlock {
			return render(policy.Input{}, decision)
		}
	}
	if !legacyBashPush(cmd) {
		return 0
	}

	return render(policy.Input{}, runPushGate(ctx, e.repoRoot, e.substrateDir))
}

func checkRawJJPush(root string) policy.Decision {
	enabled, err := authorpolicy.Enabled(root)
	if err != nil {
		return policy.Decision{Level: policy.LevelBlock, Message: fmt.Sprintf("push blocked: cannot read author policy: %v\n", err)}
	}
	if enabled {
		return policy.Decision{Level: policy.LevelBlock, Message: "push blocked: use the managed 'jj push' alias to check the authors of the actual outgoing commits\n"}
	}
	return policy.Decision{Level: policy.LevelAllow}
}

func runPushGate(ctx context.Context, root, substrateDir string) policy.Decision {
	output, code, err := runMergedPush(ctx, root, substrateDir+"/push-gate.sh")
	const refusal = "push blocked: fix the failing gate checks first\n"
	if err != nil {
		if kitver.Major(root) >= 1 || hasCommittedCheckoutKit(ctx, root) {
			return policy.Decision{Level: policy.LevelBlock, Message: fmt.Sprintf("push blocked: the gate could not start: %v. Ask the user to resolve the error before retrying.\n", err)}
		}
		return policy.Decision{Level: policy.LevelBlock, Message: refusal}
	}
	if code != 0 {
		return policy.Decision{Level: policy.LevelBlock, Message: strings.TrimRight(output, "\n") + "\n" + refusal}
	}
	return policy.Decision{Level: policy.LevelAllow}
}
