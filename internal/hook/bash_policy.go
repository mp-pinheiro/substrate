package hook

import (
	"context"
	"encoding/json"
	"os"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/policy"
)

const bashPolicyHook = "bash-policy"
const noModernBashTarget = 3

func IsBashPolicyHook(name string) bool {
	switch name {
	case bashPolicyHook, "protect-command", "enforce-jj", "enforce-conventional-commits", "gate-before-push":
		return true
	}
	return false
}

func bashInput(payload hookPayload) (policy.Input, bool) {
	in, failed := buildInput(payload, "tool_input.command", "command")
	if failed || in.Command == "" {
		return in, false
	}
	in.RepoRoot = os.Getenv("REPO_ROOT")
	if in.RepoRoot == "" {
		in.RepoRoot, _ = os.Getwd()
	}
	cwd, _ := jqAlt(payload.value, "cwd")
	toolCwd, _ := jqAlt(payload.value, "tool_input.cwd")
	in.Cwd = policy.EffectiveCwd(policy.EffectiveCwd(in.RepoRoot, cwd), toolCwd)
	return in, true
}

func bashTrackingTargets(ctx context.Context, payload hookPayload) []string {
	tool, _ := jqAlt(payload.value, "tool_name")
	if tool != "Bash" {
		return nil
	}
	in, ok := bashInput(payload)
	if !ok {
		return nil
	}
	verdict, _ := policy.JudgeBash(ctx, in, policy.BashOptions{TargetsOnly: true})
	return verdict.Targets
}

func bashTargetEnv(root string) env {
	return env{repoRoot: root, substrateDir: root + "/.substrate"}
}

func dispatchBashPolicy(ctx context.Context, name string, args []string, payload hookPayload) (int, bool) {
	selected := name
	projectHook := false
	if name == bashPolicyHook && len(args) > 0 {
		selected = args[0]
		projectHook = len(args) == 2 && args[1] == "--project-hook"
	}
	switch selected {
	case "--targets", "--observe", "--scan":
		targets := bashTrackingTargets(ctx, payload)
		if len(targets) == 0 {
			return 0, false
		}
		if projectHook {
			return 0, true
		}
		switch selected {
		case "--observe":
			return observeBash(ctx, targets, payload.data), true
		case "--scan":
			return scanBashTargets(ctx, targets, payload), true
		}
		out, _ := json.Marshal(targets)
		writeResult(append(out, '\n'), nil)
		return 0, true
	}
	in, ok := bashInput(payload)
	if !ok {
		return 0, false
	}
	omp := selected == "--omp"
	if omp || selected == bashPolicyHook {
		selected = ""
	}
	verdict, modern := policy.JudgeBash(ctx, in, policy.BashOptions{
		SubstrateDir: os.Getenv("SUBSTRATE_DIR"), OmpSession: omp,
		OtherOwned: otherOwnedCheckout,
	})
	if !modern {
		return 0, false
	}
	if projectHook {
		return 0, true
	}
	decision, owner := verdict.Guard, "protect-command"
	if decision.Level != policy.LevelBlock && verdict.JJ.Level == policy.LevelBlock {
		decision, owner = verdict.JJ, "enforce-jj"
	}
	if decision.Level != policy.LevelBlock && verdict.LegacySession != "" {
		legacy := bashLegacyEnv(verdict.LegacySession, in.RepoRoot)
		if d, hook := legacyBashDecision(in, legacy); d.Level > decision.Level {
			decision, owner = d, hook
		}
	}
	if decision.Level == policy.LevelAsk && cannotAskWritePolicy(payload) {
		decision = writeApprovalBlock(decision.Message)
	}
	legacyPush := verdict.LegacySession != "" && legacyBashPush(in.Command)
	if decision.Level != policy.LevelBlock && (len(verdict.Pushes) != 0 || legacyPush) {
		owner = "gate-before-push"
	}
	if selected != "" && selected != owner {
		return 0, true
	}
	if owner == "gate-before-push" {
		for _, push := range verdict.Pushes {
			if push.Root == verdict.LegacySession {
				legacyPush = false
			}
			if push.JJGit {
				if d := checkRawJJPush(push.Root); d.Level == policy.LevelBlock {
					return render(in, d), true
				}
			}
			if d := runPushGate(ctx, push.Root, push.SubstrateDir); d.Level == policy.LevelBlock {
				return render(in, d), true
			}
		}
		if legacyPush {
			legacy := bashLegacyEnv(verdict.LegacySession, in.RepoRoot)
			if d := runPushGate(ctx, legacy.repoRoot, legacy.substrateDir); d.Level == policy.LevelBlock {
				return render(in, d), true
			}
		}
	}
	if omp && decision.Level != policy.LevelBlock {
		stdout, stderr, code := hookOutput(decision, in.HookEvent == "PreToolUse")
		if code != 0 {
			writeResult(stdout, stderr)
			return code, true
		}
		reply := struct {
			Targets  []string        `json:"targets"`
			Decision json.RawMessage `json:"decision,omitempty"`
		}{Targets: verdict.Targets, Decision: stdout}
		out, err := json.Marshal(reply)
		if err != nil {
			writeResult(nil, []byte(msgNoDecision))
			return 2, true
		}
		writeResult(append(out, '\n'), nil)
		return 0, true
	}
	return render(in, decision), true
}

func legacyBashDecision(in policy.Input, legacy env) (policy.Decision, string) {
	decision, owner := bashProtectDecision(legacy, in, config.LoadLegacyPathConfig), "protect-command"
	if decision.Level == policy.LevelBlock {
		return decision, owner
	}
	if d := policy.EnforceJJ(in, legacy.repoRoot); d.Level == policy.LevelBlock {
		return d, "enforce-jj"
	}
	if d := policy.EnforceConventionalCommits(in, legacy.repoRoot); d.Level > decision.Level {
		return d, "enforce-conventional-commits"
	}
	return decision, owner
}

func bashLegacyEnv(root, session string) env {
	target := bashTargetEnv(root)
	if root == session {
		if kit := os.Getenv("SUBSTRATE_DIR"); kit != "" {
			target.substrateDir = kit
		}
	}
	return target
}

func legacyBashPush(cmd string) bool {
	return strings.Contains(cmd, "git push") && !strings.Contains(cmd, "-R ")
}
