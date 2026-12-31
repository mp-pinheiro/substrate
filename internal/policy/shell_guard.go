package policy

import (
	"path/filepath"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func EffectiveCwd(sessionCwd, toolCwd string) string {
	switch {
	case filepath.IsAbs(toolCwd):
		return filepath.Clean(toolCwd)
	case toolCwd != "" && filepath.IsAbs(sessionCwd):
		return filepath.Join(sessionCwd, toolCwd)
	case filepath.IsAbs(sessionCwd):
		return filepath.Clean(sessionCwd)
	}
	return ""
}

func baselineFlagDecision(cmd string) (Decision, bool) {
	if !matchAnyLine(reBaselineFlags, cmd) {
		return allow(), false
	}
	return baselineMutationDecision(sanctionedBaselineCommand(cmd)), true
}

func baselineMutationDecision(sanctioned bool) Decision {
	if !sanctioned {
		return block("BLOCKED: only a standalone substrate or substrate-engine command may move the ratchet baseline (--accept-regression, --update-baseline or --tighten); other programs, chains, pipes, redirections and substitutions are blocked so the reviewed command is the whole command\n")
	}
	return ask("Bash command moves the ratchet baseline (--accept-regression, --update-baseline or --tighten): it raises a ceiling or grandfathers debt, and the result lands in substrate-baseline.json. Approve only after reviewing the metric and the reason.")
}

func askInstructionFile(name string) Decision {
	return ask("Bash command can change %s, which holds agent instructions. Approve only after reviewing the command; the checkpoint leaves the result for you to commit.", name)
}

func askPolicyFile() Decision {
	return ask("Bash command can change substrate.json, which holds this repo's Substrate policy; the hooks read the edited file as soon as it is saved. Approve only after reviewing the command; the checkpoint leaves the result for you to commit.")
}

func askListedPath(path string) Decision {
	return ask("Bash command can change %s (substrate.json ask_paths). Approve only after reviewing the command; the checkpoint leaves the result for you to commit.", path)
}

func wholeCommandDecision(in Input, cfg *config.Config, analysis *judge) Decision {
	var findings []*finding
	if analysis != nil {
		if analysis.vcsDecision.Level == LevelBlock {
			return analysis.vcsDecision
		}
		findings = analysis.findings
	} else {
		if hasDirectCommit(in.Command, in.RepoRoot) {
			return directCommitDecision(in.RepoRoot, "")
		}
		opaque := opaque(in.Command, cfg)
		if opaque != nil && opaque.level == LevelBlock {
			return block("BLOCKED: Bash command names governed path %s (%s) and its syntax cannot be analyzed\n", opaque.path, opaque.label)
		}
		if opaque != nil {
			findings = []*finding{opaque}
		}
	}
	var asked *finding
	for _, f := range findings {
		switch {
		case f.label == "direct commit":
			return directCommitDecision(in.RepoRoot, f.path)
		case f.label == "baseline merge driver":
			return block("BLOCKED: run the baseline merge driver through Git, or use substrate baseline resolve\n")
		case f.level == LevelBlock && f.label == guardInstalled:
			return block("BLOCKED: Bash command can change %s, which is part of Substrate's installed guard, and only its installer changes it; the user can run substrate bootstrap\n", f.path)
		case f.level == LevelBlock && f.redirect:
			return block("BLOCKED: shell redirection targets governed path %s (%s)\n", f.path, f.label)
		case f.level == LevelBlock:
			return block("BLOCKED: Bash command can mutate governed path %s (%s); use the protected workflow instead\n", f.path, f.label)
		case asked == nil:
			asked = f
		}
	}
	if analysis == nil {
		if d, hit := baselineFlagDecision(in.Command); hit {
			return d
		}
	} else if analysis.baselineUpdate {
		return baselineMutationDecision(analysis.baselineStandalone)
	}
	switch {
	case asked == nil:
		return allow()
	case asked.label == "instructions":
		return askInstructionFile(asked.path)
	case asked.label == "policy":
		return askPolicyFile()
	case asked.label == guardSettings:
		return ask("Bash command can change %s, which can switch off the hooks that run Substrate. Approve only after reviewing the command.", asked.path)
	case asked.label == "verifier configuration":
		return ask("Bash command can change %s (verifier configuration declared by a Substrate profile). Approve only after reviewing the command; the checkpoint leaves the result for you to commit.", asked.path)
	}
	return askListedPath(asked.path)
}
