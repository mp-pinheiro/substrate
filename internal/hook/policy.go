package hook

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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

var ompPathURL = regexp.MustCompile(`^@?[A-Za-z][A-Za-z0-9+.-]+:/`)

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
		if in.FilePath == "" {
			in.FilePath = payloadFilePath(payload.value)
		}
		if path := policy.FileURLPath(in.FilePath); path != "" {
			in.FilePath = path
		}
		operand, _ := jqAlt(payload.value, "tool_input.path")
		if ompPathURL.MatchString(in.FilePath) ||
			(tool == "write" || tool == "edit") && ompPathURL.MatchString(operand) && policy.FileURLPath(operand) == "" {
			in.FilePath = ""
			return in, nil, nil
		}
		if in.FilePath != "" && !filepath.IsAbs(in.FilePath) && filepath.IsAbs(in.Cwd) {
			in.FilePath = filepath.Join(in.Cwd, in.FilePath)
		}
	}
	if in.FilePath == "" || major < 1 && (tool == "MultiEdit" || tool == "NotebookEdit") {
		in.FilePath = ""
		return in, nil, nil
	}
	cfg, _ := config.LoadConfig(paths.ConfigPath)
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
		return failVerifierPolicy(err)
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
		return failVerifierPolicy(err)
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

func dispatchProtectCommand(ctx context.Context, e env, payload hookPayload) int {
	in, decodeFailed := buildInput(payload, "tool_input.command", "command")
	if decodeFailed {
		return render(in, policy.Decision{Level: policy.LevelBlock, Message: "blocked: malformed Bash tool payload\n"})
	}
	if in.Command == "" {
		return 0
	}
	in.RepoRoot = e.repoRoot
	major := kitver.Major(e.repoRoot)
	paths := e.paths()
	info, statErr := os.Stat(paths.ConfigPath)
	present := statErr == nil && !info.IsDir()
	var cfg *config.Config
	corrupt := false
	if present {
		loaded, loadErr := config.LoadConfig(paths.ConfigPath)
		if loadErr != nil {
			corrupt = true
		} else {
			cfg = loaded
			if err := policy.ConfigureVerifier(cfg, paths.SubstrateDir, major); err != nil {
				return failVerifierPolicy(err)
			}
		}
	}
	decision := policy.ProtectCommandWithCheckoutRail(ctx, in, cfg, major, present, corrupt, os.Getenv("REPO_ROOT") != "", otherOwnedCheckout)
	if major >= 1 {
		decision = withMessageDecision(decision, conventionalCommitDecision(e, in))
		if decision.Level == policy.LevelAsk && cannotAskWritePolicy(payload) {
			decision = writeApprovalBlock(decision.Message)
		}
	}
	return render(in, decision)
}

func withMessageDecision(guard, message policy.Decision) policy.Decision {
	switch {
	case message.Level == policy.LevelAllow:
		return guard
	case guard.Level == policy.LevelAllow || message.Level == policy.LevelBlock && guard.Level != policy.LevelBlock:
		return message
	}
	guard.Message = strings.TrimRight(guard.Message, "\n") + "\n" + message.Message
	return guard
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

func failVerifierPolicy(err error) int {
	fmt.Fprintf(os.Stderr, "blocked: %v\n", err)
	return 2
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
	return render(in, conventionalCommitDecision(e, in))
}

func conventionalCommitDecision(e env, in policy.Input) policy.Decision {
	decision := policy.EnforceConventionalCommits(in, e.repoRoot)
	if decision.Level == policy.LevelBlock && kitver.Major(e.repoRoot) >= 1 {
		in.RepoRoot = e.repoRoot
		if !policy.HasGovernedJJCommit(in) {
			return policy.Decision{Level: policy.LevelAllow}
		}
	}
	return decision
}
