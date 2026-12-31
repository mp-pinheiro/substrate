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
		root := payloadCheckout(ctx, name, repoRoot, payload, false)
		if target := payloadFilePath(payload.value); root == "" && name == "protect-paths" && filepath.IsAbs(target) {
			if session := findPayloadCheckout(ctx, name, repoRoot, repoRoot, false); session != "" && relativeEditPath(session, target) == "" {
				root = session
			}
		}
		if root != "" && root != repoRoot {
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

func payloadCheckout(ctx context.Context, name, processRoot string, payload hookPayload, modernOnly bool) string {
	if payload.malformed || payload.value == nil {
		return ""
	}
	raw := payloadFilePath(payload.value)
	cwd, _ := jqAlt(payload.value, "cwd")
	if !filepath.IsAbs(cwd) {
		if raw == "" {
			return ""
		}
		cwd = filepath.Join(processRoot, cwd)
	}
	var modern string
	switch name {
	case "read-note":
		if value, ok := payload.value.(*canonjson.Object); ok {
			input, _ := value.Get("tool_input")
			if fields, ok := input.(*canonjson.Object); ok {
				modern = readNotePath(fields, cwd)
			}
		}
	case "protect-paths", "changed-files-scan":
		toolCwd, _ := jqAlt(payload.value, "tool_input.cwd")
		modern = writeHookTarget(payload.value, policy.EffectiveCwd(cwd, toolCwd), raw)
	}
	if modernOnly {
		if modern == "" {
			return ""
		}
		return findPayloadCheckout(ctx, name, processRoot, filepath.Dir(modern), true)
	}
	target := raw
	if path := policy.FileURLPath(target); path != "" {
		target = path
	}
	dir := cwd
	if target != "" {
		if !filepath.IsAbs(target) {
			target = filepath.Join(cwd, target)
		}
		dir = filepath.Dir(target)
	}
	if modern != "" {
		if parent := filepath.Dir(modern); parent != dir {
			root := findPayloadCheckout(ctx, name, processRoot, parent, true)
			if root != "" || name == "protect-paths" {
				return root
			}
		}
	}
	return findPayloadCheckout(ctx, name, processRoot, dir, false)
}

func findPayloadCheckout(ctx context.Context, name, processRoot, dir string, modernOnly bool) string {
	for dir = filepath.Clean(dir); ; {
		dir = checkout.Canonical(dir)
		info, err := os.Stat(filepath.Join(dir, kitVersionPath))
		hasVersion := err == nil && !info.IsDir()
		if hasVersion && (name == "read-note" && !modernOnly || kitver.Major(dir) >= 1) {
			return dir
		}
		if name == "changed-files-scan" && (modernOnly || !hasVersion || dir != processRoot) && hasCommittedCheckoutKit(ctx, dir) {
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

func dispatchPathCheckout(ctx context.Context, args []string, payload hookPayload) int {
	if len(args) != 1 {
		return 3
	}
	switch args[0] {
	case "read-note", "protect-paths", "changed-files-scan":
	default:
		return 3
	}
	processRoot, err := os.Getwd()
	if err != nil {
		return 3
	}
	root := payloadCheckout(ctx, args[0], processRoot, payload, true)
	if root == "" {
		return 3
	}
	writeResult([]byte(root+"\n"), nil)
	return 0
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

const pathCheckoutHook = "path-checkout"

func hookReadsPayload(name string, args []string) bool {
	if IsBashPolicyHook(name) {
		return true
	}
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
	case "protect-paths", "check-hard", pathCheckoutHook:
		return true
	}
	return false
}

// Dispatch routes one hook invocation to its handler and renders the result.
func Dispatch(ctx context.Context, name string, args []string, stdin io.Reader) int {
	return DispatchWithLegacyBash(ctx, name, args, stdin, nil)
}

func DispatchWithLegacyBash(ctx context.Context, name string, args []string, stdin io.Reader, legacy func([]byte) (int, bool)) int {
	var payload hookPayload
	if hookReadsPayload(name, args) {
		payload.data, _ = io.ReadAll(stdin)
		payload.value, payload.malformed = decodePayload(payload.data)
	}
	if IsBashPolicyHook(name) {
		if code, handled := dispatchBashPolicy(ctx, name, args, payload); handled {
			return code
		}
		if name == bashPolicyHook {
			return noModernBashTarget
		}
		if legacy != nil {
			if code, handedOff := legacy(payload.data); handedOff {
				return code
			}
		}
	}
	if name == pathCheckoutHook {
		return dispatchPathCheckout(ctx, args, payload)
	}
	e := resolveEnv(ctx, name, payload)
	switch name {
	case "agent-lifecycle":
		if len(args) == 1 && args[0] == "observe" {
			if targets := bashTrackingTargets(ctx, payload); len(targets) != 0 {
				return observeBash(ctx, targets, payload.data)
			}
		}
		return dispatchLifecycle(ctx, e, args, payload.data)
	case "protect-paths":
		return dispatchProtectPaths(ctx, e, payload)
	// check-hard is internal-only: the OMP stop hook uses it to distinguish
	// permanent name-governed paths from fixable protect-paths failures.
	case "check-hard":
		return dispatchCheckHard(e, payload)
	case "protect-command":
		return dispatchProtectCommand(e, payload)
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
		if os.Getenv("REPO_ROOT") == "" {
			if targets := bashTrackingTargets(ctx, payload); len(targets) != 0 {
				return scanBashTargets(ctx, targets, payload)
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
