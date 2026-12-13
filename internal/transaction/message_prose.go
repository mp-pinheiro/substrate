package transaction

import (
	"fmt"

	"github.com/mp-pinheiro/substrate/internal/policy"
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
