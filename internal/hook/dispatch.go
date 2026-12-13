// Package hook adapts the ported bash hooks to the engine: payload parsing,
// env resolution, per-hook routing, and stdout/stderr/exit rendering.
package hook

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/mp-pinheiro/substrate/internal/canonjson"
	"github.com/mp-pinheiro/substrate/internal/checkout"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/policy"
	"github.com/mp-pinheiro/substrate/internal/vcs"
)

// EngineVersion namespaces the changed-files-scan memo (amendment A7); main
// sets it once from the build-time version before any Dispatch call.
var EngineVersion = "unknown"

type env struct {
	repoRoot     string
	substrateDir string
}

func resolveEnv(ctx context.Context, name string, payload hookPayload) env {
	repoRoot := os.Getenv("REPO_ROOT")
	substrateDir := os.Getenv("SUBSTRATE_DIR")
	if repoRoot == "" {
		repoRoot, _ = os.Getwd()
		if root := payloadCheckout(ctx, name, repoRoot, payload); root != "" && root != repoRoot {
			repoRoot, substrateDir = root, ""
		}
	}
	if substrateDir == "" {
		substrateDir = repoRoot + "/.substrate"
	}
	return env{repoRoot: repoRoot, substrateDir: substrateDir}
}

func (e env) paths() config.Paths {
	p, err := config.DiscoverFromSubstrateDir(e.substrateDir)
	if err != nil {
		return config.Paths{
			RepoRoot:     e.repoRoot,
			SubstrateDir: e.substrateDir,
			ConfigPath:   e.repoRoot + "/substrate.json",
			LangMapPath:  e.substrateDir + "/langmap.json",
			BaselinePath: e.repoRoot + "/substrate-baseline.json",
		}
	}
	return p
}

func (e env) repo() (*vcs.Repo, error) {
	repo, err := vcs.Detect(e.repoRoot)
	if err != nil {
		return nil, fmt.Errorf("hook: detect vcs: %w", err)
	}
	return repo, nil
}

type hookPayload struct {
	data      []byte
	value     canonjson.Value
	malformed bool
}

func payloadFilePath(value canonjson.Value) string {
	target, _ := jqAlt(value, "tool_input.file_path")
	if target == "" {
		target, _ = jqAlt(value, "tool_input.path", "tool_input.notebook_path")
	}
	return target
}

func payloadCheckout(ctx context.Context, name, processRoot string, payload hookPayload) string {
	if payload.malformed || payload.value == nil {
		return ""
	}
	target := payloadFilePath(payload.value)
	if path := policy.FileURLPath(target); path != "" {
		target = path
	}
	cwd, _ := jqAlt(payload.value, "cwd")
	if !filepath.IsAbs(cwd) {
		if target == "" {
			return ""
		}
		cwd = filepath.Join(processRoot, cwd)
	}
	dir := cwd
	if target != "" {
		if !filepath.IsAbs(target) {
			target = filepath.Join(cwd, target)
		}
		dir = filepath.Dir(target)
	}
	for dir = filepath.Clean(dir); ; {
		dir = checkout.Canonical(dir)
		info, err := os.Stat(filepath.Join(dir, kitVersionPath))
		hasVersion := err == nil && !info.IsDir()
		if hasVersion && (name == "read-note" || kitver.Major(dir) >= 1) {
			return dir
		}
		if name == "changed-files-scan" && (!hasVersion || dir != processRoot) && hasCommittedCheckoutKit(ctx, dir) {
			return dir
		}
		if (name == "protect-paths" || name == "read-note") && hasCommittedCheckoutKit(ctx, dir) {
			return dir
		}
		if hasVersion {
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func hasCommittedCheckoutKit(ctx context.Context, root string) bool {
	_, gitErr := os.Stat(filepath.Join(root, ".git"))
	_, jjErr := os.Stat(filepath.Join(root, ".jj"))
	if gitErr != nil && jjErr != nil {
		return false
	}
	repo, err := vcs.Detect(root)
	if err != nil {
		return false
	}
	return repo.CommittedSlopKitV1(ctx)
}

func hookReadsPayload(name string, args []string) bool {
	switch name {
	case "agent-lifecycle":
		if len(args) > 0 {
			switch args[0] {
			case "start", "observe", "stop", "end":
				return true
			}
		}
	case "changed-files-scan":
		return len(args) != 1 || args[0] != "--index"
	case "read-note":
		return len(args) != 1 || args[0] != "--policy"
	case "protect-paths", "check-hard", "protect-command", "enforce-jj", "enforce-conventional-commits", "gate-before-push":
		return true
	}
	return false
}

// Dispatch routes one hook invocation to its handler and renders the result.
func Dispatch(ctx context.Context, name string, args []string, stdin io.Reader) int {
	var payload hookPayload
	if hookReadsPayload(name, args) {
		payload.data, _ = io.ReadAll(stdin)
		payload.value, payload.malformed = decodePayload(payload.data)
	}
	e := resolveEnv(ctx, name, payload)
	switch name {
	case "agent-lifecycle":
		return dispatchLifecycle(ctx, e, args, payload.data)
	case "protect-paths":
		return dispatchProtectPaths(ctx, e, payload)
	// check-hard is internal-only: the OMP stop hook uses it to distinguish
	// permanent name-governed paths from fixable protect-paths failures.
	case "check-hard":
		return dispatchCheckHard(e, payload)
	case "protect-command":
		return dispatchProtectCommand(ctx, e, payload)
	case "enforce-jj":
		return dispatchEnforceJJ(e, payload)
	case "enforce-conventional-commits":
		return dispatchEnforceConventionalCommits(e, payload)
	case "gate-before-push":
		return dispatchGateBeforePush(ctx, e, payload)
	case "changed-files-scan":
		if len(args) == 1 && args[0] == "--index" {
			if code, handled := dispatchIndexScan(ctx, e); handled {
				return code
			}
		}
		return dispatchChangedFilesScan(ctx, e, payload)
	case "read-note":
		if len(args) == 1 && args[0] == "--policy" {
			writeResult(readNotePolicy(ctx, e), nil)
			return 0
		}
		writeResult(readNote(ctx, e, payload), nil)
		return 0
	case "comment-ratchet":
		return dispatchCommentRatchet(ctx, e, args)
	default:
		return 2
	}
}
