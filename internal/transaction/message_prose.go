package transaction

import (
	"errors"
	"fmt"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/logx"
	"github.com/mp-pinheiro/substrate/internal/policy"
	"github.com/mp-pinheiro/substrate/internal/recovery"
)

func CheckMessage(root, message string) error {
	if err := policy.CheckCommitMessageProse(root, message); err != nil {
		return fmt.Errorf("commit message: %w", err)
	}
	return nil
}

func checkpointRoot(message string) (string, error) {
	root, err := resolveRepoRoot()
	if err != nil {
		return "", err
	}
	return root, CheckMessage(root, message)
}

func checkpointRootFailure(opts checkpointOpts, root string, err error) int {
	if root == "" {
		logx.Err().Line("checkpoint blocked: %v", err)
		return ExitPreflight
	}
	summary, detail, _ := strings.Cut(err.Error(), "\n")
	report := recovery.Report{
		Status: "blocked", Code: "checkpoint.message-policy", Owner: "user", Retry: "terminal",
		Summary: "checkpoint blocked: " + summary,
		Next:    "fix the commit-message policy configuration before retrying",
	}
	var refusal policy.CommitMessageProseError
	if errors.As(err, &refusal) {
		report.Code, report.Owner, report.Retry = "checkpoint.message-prose", "agent", "after-change"
		report.Next = "rewrite the message, then retry the checkpoint"
	}
	if detail != "" {
		report.Details = []string{detail}
	}
	return emitCheckpointFailure(opts, report, ExitPreflight)
}
