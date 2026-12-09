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
	if !sanctionedBaselineCommand(cmd) {
		return block("BLOCKED: only a standalone substrate or substrate-engine command may move the ratchet baseline (--accept-regression, --update-baseline or --tighten); other programs, chains, pipes, redirections and substitutions are blocked so the reviewed command is the whole command\n"), true
	}
	return ask("Bash command moves the ratchet baseline (--accept-regression, --update-baseline or --tighten): it raises a ceiling or grandfathers debt, and the result lands in substrate-baseline.json. Approve only after reviewing the metric and the reason."), true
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

func guardWholeCommand(in Input, cfg *config.Config) Decision {
	findings, parsed := judgeShell(in.Command, cfg, in.RepoRoot, in.Cwd)
	if !parsed {
		opaque := (&judge{cfg: cfg, repoRoot: in.RepoRoot}).opaque(in.Command)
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
		case f.level == LevelBlock && f.redirect:
			return block("BLOCKED: shell redirection targets governed path %s (%s)\n", f.path, f.label)
		case f.level == LevelBlock:
			return block("BLOCKED: Bash command can mutate governed path %s (%s); use the protected workflow instead\n", f.path, f.label)
		case asked == nil:
			asked = f
		}
	}
	if d, hit := baselineFlagDecision(in.Command); hit {
		return d
	}
	switch {
	case asked == nil:
		return allow()
	case asked.label == "instructions":
		return askInstructionFile(asked.path)
	case asked.label == "policy":
		return askPolicyFile()
	case asked.label == "verifier configuration":
		return ask("Bash command can change %s (verifier configuration declared by a Substrate profile). Approve only after reviewing the command; the checkpoint leaves the result for you to commit.", asked.path)
	}
	return askListedPath(asked.path)
}
