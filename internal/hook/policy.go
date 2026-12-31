package hook

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/canonjson"
	"github.com/mp-pinheiro/substrate/internal/checkout"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/lifecycle"
	"github.com/mp-pinheiro/substrate/internal/policy"
)

const msgNoDecision = "blocked: policy returned no decision level\n"

func buildInput(payload hookPayload, cmdPaths ...string) (policy.Input, bool) {
	if payload.malformed {
		return policy.Input{Raw: payload.data}, true
	}
	return decodedInput(payload.data, payload.value, cmdPaths...)
}

func decodedInput(payload []byte, v canonjson.Value, cmdPaths ...string) (policy.Input, bool) {
	in := policy.Input{Raw: payload}
	if len(cmdPaths) > 0 {
		cmd, failed := jqAlt(v, cmdPaths...)
		if failed {
			return in, true
		}
		in.Command = cmd
	}
	filePath, failed := jqAlt(v, "tool_input.file_path")
	if failed {
		return in, true
	}
	in.FilePath = filePath
	session, failed := jqAlt(v, "session_id")
	if failed {
		return in, true
	}
	in.SessionID = session
	event, failed := jqAlt(v, "hook_event_name")
	if failed {
		return in, true
	}
	in.HookEvent = event
	sessionCwd, _ := jqAlt(v, "cwd")
	toolCwd, _ := jqAlt(v, "tool_input.cwd")
	in.Cwd = policy.EffectiveCwd(sessionCwd, toolCwd)
	return in, false
}

func render(in policy.Input, d policy.Decision) int {
	stdout, stderr, code := hookOutput(d, in.HookEvent == "PreToolUse")
	writeResult(stdout, stderr)
	return code
}

func hookOutput(d policy.Decision, canAsk bool) (stdout, stderr []byte, code int) {
	switch d.Level {
	case policy.LevelAllow:
		return nil, nil, 0
	case policy.LevelBlock:
		return nil, []byte(d.Message), 2
	case policy.LevelAsk:
		if !canAsk {
			return nil, []byte("blocked: " + d.Message + " This harness cannot ask the user, so the change is blocked; hand it to the user.\n"), 2
		}
		return preToolUseOutput(canonjson.NewObject().Set("hookSpecificOutput", canonjson.NewObject().
			Set("hookEventName", "PreToolUse").
			Set("permissionDecision", "ask").
			Set("permissionDecisionReason", d.Message)))
	case policy.LevelWarn:
		return preToolUseOutput(canonjson.NewObject().
			Set("hookSpecificOutput", canonjson.NewObject().
				Set("hookEventName", "PreToolUse").
				Set("additionalContext", d.Message)).
			Set("systemMessage", d.Message))
	}
	return nil, []byte(msgNoDecision), 2
}

func preToolUseOutput(doc *canonjson.Object) (stdout, stderr []byte, code int) {
	body, err := canonjson.Marshal(doc)
	if err != nil {
		return nil, []byte(msgNoDecision), 2
	}
	return append(body, '\n'), nil, 0
}

func writeHookTarget(value canonjson.Value, cwd, path string) string {
	file, _ := jqAlt(value, "tool_input.file_path", "tool_input.notebook_path")
	if path != file || !filepath.IsAbs(file) {
		path = policy.OMPLocalOperand(path, true)
	}
	return policy.ResolveOMPWritePath(cwd, path)
}

func pathInput(e env, payload hookPayload, major int) (policy.Input, *config.Config, error) {
	if payload.malformed {
		return policy.Input{}, nil, nil
	}
	in, _ := buildInput(payload)
	tool, _ := jqAlt(payload.value, "tool_name")
	if tool == "NotebookEdit" && in.FilePath == "" {
		in.FilePath, _ = jqAlt(payload.value, "tool_input.notebook_path")
	}
	paths := e.paths()
	if major >= 1 {
		cwd := in.Cwd
		if cwd == "" {
			cwd = e.repoRoot
		}
		in.FilePath = writeHookTarget(payload.value, cwd, payloadFilePath(payload.value))
	}
	if in.FilePath == "" || major < 1 && (tool == "MultiEdit" || tool == "NotebookEdit") {
		in.FilePath = ""
		return in, nil, nil
	}
	cfg, _ := config.LoadConfig(paths.ConfigPath)
	if major >= 1 && policy.InvalidConfigDecision(cfg).Level == policy.LevelBlock {
		return in, cfg, nil
	}
	if err := policy.ConfigureVerifier(cfg, paths.SubstrateDir, major); err != nil {
		return in, cfg, fmt.Errorf("evaluate write policy: %w", err)
	}
	return in, cfg, nil
}

func dispatchProtectPaths(ctx context.Context, e env, payload hookPayload) int {
	major := kitver.Major(e.paths().RepoRoot)
	if major < 1 && hasCommittedCheckoutKit(ctx, e.repoRoot) {
		major = 1
	}
	in, cfg, err := pathInput(e, payload, major)
	if in.FilePath == "" {
		return 0
	}
	if err != nil {
		return render(in, policy.VerifierPolicyDecision(cfg, err))
	}
	return render(in, protectWriteDecision(ctx, e, payload, in, cfg, major >= 1))
}

func dispatchCheckHard(e env, payload hookPayload) int {
	major := kitver.Major(e.paths().RepoRoot)
	in, cfg, err := pathInput(e, payload, major)
	if in.FilePath == "" {
		return 0
	}
	if err != nil {
		return render(in, policy.VerifierPolicyDecision(cfg, err))
	}
	path := in.FilePath
	if major >= 1 && filepath.IsAbs(path) {
		if rel, err := filepath.Rel(e.repoRoot, path); err == nil {
			path = rel
		}
	}
	d := policy.CheckpointDecision(path, cfg, major)
	switch d.Level {
	case policy.LevelAllow, policy.LevelWarn:
		return 0
	case policy.LevelAsk, policy.LevelBlock:
		writeResult(nil, []byte(strings.TrimSuffix(d.Message, "\n")+"\n"))
		return 2
	}
	writeResult(nil, []byte(msgNoDecision))
	return 2
}

func dispatchProtectCommand(e env, payload hookPayload) int {
	in, decodeFailed := buildInput(payload, "tool_input.command", "command")
	if decodeFailed {
		return render(in, policy.Decision{Level: policy.LevelBlock, Message: "blocked: malformed Bash tool payload\n"})
	}
	if in.Command == "" {
		return 0
	}
	return render(in, bashProtectDecision(e, in, config.LoadConfig))
}

func bashProtectDecision(e env, in policy.Input, loadConfig func(string) (*config.Config, error)) policy.Decision {
	in.RepoRoot = e.repoRoot
	major := kitver.Major(e.repoRoot)
	paths := e.paths()
	info, statErr := os.Stat(paths.ConfigPath)
	present := statErr == nil && !info.IsDir()
	var cfg *config.Config
	corrupt := false
	if present {
		loaded, loadErr := loadConfig(paths.ConfigPath)
		if loadErr != nil {
			corrupt = true
		} else {
			cfg = loaded
			if major >= 1 {
				if d := policy.InvalidConfigDecision(cfg); d.Level == policy.LevelBlock {
					return d
				}
			}
			if err := policy.ConfigureVerifier(cfg, paths.SubstrateDir, major); err != nil {
				return policy.VerifierPolicyDecision(cfg, err)
			}
		}
	}
	return policy.ProtectCommand(in, cfg, present, corrupt)
}

func otherOwnedCheckout(metadata, session, target string) (string, string, error) {
	checkouts, err := lifecycle.SessionCheckouts(metadata, session)
	if err != nil {
		return "", "", fmt.Errorf("list session checkouts: %w", err)
	}
	target = checkout.Canonical(target)
	var other, otherSession string
	for _, c := range checkouts {
		if len(c.OwnedPaths) == 0 {
			continue
		}
		if checkout.Canonical(c.Root) == target {
			return "", "", nil
		}
		if other == "" {
			other, otherSession = c.Root, c.Session
		}
	}
	return other, otherSession, nil
}

func dispatchEnforceJJ(e env, payload hookPayload) int {
	in, decodeFailed := buildInput(payload, "tool_input.command", "command")
	if decodeFailed {
		in.Command = ""
	}
	return render(in, policy.EnforceJJ(in, e.repoRoot))
}

func dispatchEnforceConventionalCommits(e env, payload hookPayload) int {
	in, decodeFailed := buildInput(payload, "tool_input.command", "command")
	if decodeFailed {
		in.Command = ""
	}
	if kitver.Major(e.repoRoot) >= 1 {
		return 0
	}
	return render(in, policy.EnforceConventionalCommits(in, e.repoRoot))
}
