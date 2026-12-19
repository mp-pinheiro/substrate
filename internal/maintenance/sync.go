package maintenance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/mp-pinheiro/substrate/internal/kitver"
)

func SyncExternalUnits(ctx context.Context, txReceiptPath, stablePath string, repoOnly bool) error {
	skipHarness := repoOnly || os.Getenv("SUBSTRATE_NO_USER_HARNESS") == "1"
	if skipHarness {
		if err := updatePhaseStatus(txReceiptPath, stablePath, ".userHarness.status", PhaseSkipped); err != nil {
			return err
		}
	}
	run := func(phase, key string, action func(context.Context) error) error {
		var err error
		if os.Getenv("SUBSTRATE_MAINTENANCE_TESTING") == "1" && os.Getenv("SUBSTRATE_MAINTENANCE_FAIL_PHASE") == phase {
			err = fmt.Errorf("maintenance: %s sync failed", phase)
		} else {
			err = action(ctx)
		}
		status := PhasePassed
		if err != nil {
			status = PhaseFailed
		}
		return errors.Join(err, updatePhaseStatus(txReceiptPath, stablePath, key, status))
	}
	err := run("runtime", ".repoRuntime.status", syncRepoRuntime)
	if err != nil || skipHarness {
		return err
	}
	return run("harness", ".userHarness.status", SyncUserLocked)
}

func syncRepoRuntime(ctx context.Context) error {
	return syncInstallerPhase(ctx, "repo-runtime")
}

func syncInstallerPhase(ctx context.Context, phase string) error {
	root, err := resolveKitRoot()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, filepath.Join(root, "bin", "substrate"), "__maintenance-sync", phase)
	if phase == "repo-runtime" && kitver.Major(".") >= 1 {
		branch, err := installerDefaultBranch(ctx, ".")
		if err != nil {
			return fmt.Errorf("install %s: %w", phase, err)
		}
		cmd.Env = append(os.Environ(), "SUBSTRATE_RENDER_DEFAULT_BRANCH="+branch)
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("install %s: %w", phase, err)
	}
	return nil
}

func updatePhaseStatus(txReceiptPath, stablePath, key, status string) error {
	data, err := os.ReadFile(txReceiptPath)
	if err != nil {
		return fmt.Errorf("update_phase: read: %w", err)
	}
	var receipt map[string]interface{}
	if err := json.Unmarshal(data, &receipt); err != nil {
		return fmt.Errorf("update_phase: parse: %w", err)
	}
	switch key {
	case ".repoRuntime.status":
		if rr, ok := receipt["repoRuntime"].(map[string]interface{}); ok {
			rr["status"] = status
		}
	case ".userHarness.status":
		if uh, ok := receipt["userHarness"].(map[string]interface{}); ok {
			uh["status"] = status
		}
	}
	next, err := json.Marshal(receipt)
	if err != nil {
		return fmt.Errorf("update_phase: marshal: %w", err)
	}
	nextStr := string(next)
	if err := WriteJSON(txReceiptPath, nextStr); err != nil {
		return err
	}
	if txReceiptPath == stablePath {
		return nil
	}
	return WriteJSON(stablePath, nextStr)
}

func RecordExternalStatus(phase, status string) error {
	if phase != "repoRuntime" && phase != "userHarness" {
		return fmt.Errorf("unknown external phase %q", phase)
	}
	switch status {
	case PhasePending, PhasePassed, PhaseFailed, PhaseSkipped:
	default:
		return fmt.Errorf("unknown phase status %q", status)
	}
	metaDir, err := MetadataDir()
	if err != nil {
		return err
	}
	stable := StablePath(metaDir)
	return updatePhaseStatus(stable, stable, "."+phase+".status", status)
}

func SyncUserLocked(ctx context.Context) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("sync_user_locked: home: %w", err)
	}
	stateRoot := filepath.Join(home, ".local", "state", "substrate")
	if err := os.MkdirAll(stateRoot, 0755); err != nil {
		return fmt.Errorf("sync_user_locked: mkdir state: %w", err)
	}
	lockPath := filepath.Join(stateRoot, "harness.lock")
	if err := os.Mkdir(lockPath, 0755); err != nil {
		return fmt.Errorf("sync_user_locked: lock: %w", err)
	}
	defer func() { _ = os.Remove(lockPath) }()

	receiptPath := filepath.Join(stateRoot, "harness-receipt.json")
	version, err := readKitVersion()
	if err != nil {
		return err
	}
	record := func(status string) error {
		body, err := json.Marshal(map[string]string{"status": status, "engineVersion": version, "at": time.Now().UTC().Format(time.RFC3339)})
		if err != nil {
			return fmt.Errorf("encode harness receipt: %w", err)
		}
		return WriteJSON(receiptPath, string(body))
	}
	if err := record("incomplete"); err != nil {
		return err
	}
	if err := syncInstallerPhase(ctx, "user-harness"); err != nil {
		return err
	}
	return record(PhasePassed)
}

func FinishOutput(ctx context.Context) error {
	metaDir, err := MetadataDir()
	if err != nil {
		return err
	}
	path := StablePath(metaDir)
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("finish_output: read: %w", err)
	}
	var receipt Receipt
	if err := json.Unmarshal(data, &receipt); err != nil {
		return fmt.Errorf("finish_output: parse: %w", err)
	}

	status := receipt.Repository.Status
	commit := ""
	if receipt.Repository.Commit != nil {
		commit = *receipt.Repository.Commit
	}

	if status == StatusCommitted {
		if len(receipt.Repository.ChangedPaths) == 0 {
			_, _ = fmt.Fprintf(os.Stdout, "repository: unchanged at %s\n", shortSHA(commit))
		} else {
			_, _ = fmt.Fprintf(os.Stdout, "repository: committed %s\n", shortSHA(commit))
		}
		_, _ = fmt.Fprintf(os.Stdout, "repo runtime: %s\n", receipt.RepoRuntime.Status)
		_, _ = fmt.Fprintf(os.Stdout, "user harness: %s\n", receipt.UserHarness.Status)
		_, _ = fmt.Fprintf(os.Stdout, "push: not performed\n")
	} else {
		_, _ = fmt.Fprintf(os.Stdout, "repository: %s (checkpoint with --checkpoint)\n", status)
		_, _ = fmt.Fprintf(os.Stdout, "push: not performed\n")
	}
	return nil
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
