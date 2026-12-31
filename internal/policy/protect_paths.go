package policy

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/bashglob"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/kitver"
)

// WHY: cfg is nil when substrate.json exists but failed to parse — the
// caller signals corrupt config this way since LoadConfig has no other channel.
func ProtectPaths(in Input, cfg *config.Config, repoRoot string) Decision {
	return protectPaths(in, cfg, repoRoot, kitver.Major(repoRoot))
}

func ProtectPathsV1(in Input, cfg *config.Config, repoRoot string) Decision {
	return protectPaths(in, cfg, repoRoot, max(1, kitver.Major(repoRoot)))
}

func InvalidConfigDecision(cfg *config.Config) Decision {
	const repair = " Every agent write and command is blocked until the user repairs it.\n"
	switch {
	case cfg == nil:
		return block("blocked: substrate.json is corrupt." + repair)
	case !cfg.PathRulesValid(1):
		return block("blocked: %s."+repair, config.PathRulesHint)
	case cfg.Present && !cfg.ContractsValid():
		return block("blocked: substrate.json contracts entries need name, regen and paths." + repair)
	}
	return allow()
}

func protectPaths(in Input, cfg *config.Config, repoRoot string, major int) Decision {
	path := in.FilePath
	if path == "" {
		return allow()
	}
	if major >= 1 {
		if d := InvalidConfigDecision(cfg); d.Level == LevelBlock {
			return d
		}
	} else {
		if cfg == nil {
			return block("blocked: substrate.json is corrupt — fix it before writing anything else\n")
		}
		if cfg.Present && !cfg.ContractsValid() {
			return block("blocked: substrate.json contracts entries need name/regen/paths — fix the config\n")
		}
		if cfg.Present && !cfg.PathRulesValid(major) {
			return block("blocked: %s: fix the config\n", config.PathRulesHint)
		}
	}

	abs := filepath.Clean(path)
	if !strings.HasPrefix(abs, "/") {
		abs = filepath.Clean(repoRoot + "/" + abs)
	}
	if major >= 1 && !strings.HasPrefix(abs, repoRoot+"/") {
		if dir, ok := readlinkF(filepath.Dir(abs)); ok && (dir == repoRoot || strings.HasPrefix(dir, repoRoot+"/")) {
			abs = filepath.Join(dir, filepath.Base(abs))
			path = abs
		}
	}

	if info, err := os.Lstat(abs); err == nil && info.Mode()&os.ModeSymlink != 0 {
		target, ok := readlinkF(abs)
		if !ok {
			if t, rerr := os.Readlink(abs); rerr == nil {
				target = t
			} else {
				target = ""
			}
		}
		return block("blocked: %s is a symlink to %s — writing through it clobbers the target; edit the target explicitly if that is intended\n", path, target)
	}

	rel := filepath.Clean(path)
	if strings.HasPrefix(rel, repoRoot+"/") {
		rel = strings.TrimPrefix(rel, repoRoot+"/")
	}

	real, ok := readlinkF(abs)
	if !ok {
		real = abs
	}
	switch {
	case strings.HasPrefix(real, repoRoot+"/"):
		real = strings.TrimPrefix(real, repoRoot+"/")
	case real == repoRoot:
		real = "."
	case major < 1 || !ok || real != abs:
		return block("blocked: %s resolves outside the repo (%s) — a parent directory is a symlink\n", path, real)
	case inOtherCheckout(real):
		return block("blocked: %s is in a Substrate checkout that this hook cannot check; change it from a session in that checkout\n", real)
	default:
		if d := outsideWriteDecision(real, in.Raw); d.Level == LevelBlock {
			return d
		}
		cfg = &config.Config{}
	}

	if d, hit := hardRule(rel); hit {
		return d
	}
	if d, hit := hardRule(real); hit {
		return d
	}
	guard := allow()
	if major >= 1 {
		for _, candidate := range [2]string{rel, real} {
			if guard.Level == LevelAllow {
				guard = guardWriteDecision(repoRoot, candidate)
			}
		}
		if guard.Level == LevelBlock {
			return guard
		}
	}
	if cfg.Present {
		for _, g := range cfg.ProtectedPaths {
			if g == "" {
				continue
			}
			if bashglob.Match(g, rel) {
				return block("blocked: %s is protected by substrate.json protected_paths\n", rel)
			}
			if bashglob.Match(g, real) {
				return block("blocked: %s is protected by substrate.json protected_paths\n", real)
			}
		}
		for _, r := range cfg.ProtectedRules {
			for _, candidate := range [2]string{rel, real} {
				if r.Matches(candidate) {
					return block("blocked: %s is protected by substrate.json protected_paths\n", candidate)
				}
			}
		}
		for _, c := range cfg.Contracts {
			if candidate := c.MatchOutput(false, rel, real); candidate != "" {
				if major >= 1 {
					return block("blocked: %s is generated from a contract. Run this command from the repository root:\n%s\n", candidate, strings.TrimSpace(c.Regen))
				}
				return block("blocked: %s is generated from a contract — edit the contract source; the gate regenerates (substrate.json contracts)\n", candidate)
			}
		}
	}
	for _, candidate := range [2]string{rel, real} {
		if d, hit := governanceAskRule(candidate); hit {
			if major >= 1 && in.HookEvent == "PreToolUse" {
				d.Message = escapeGovernanceText(d.Message) + governanceEditNotes(abs, in.Raw)
			}
			return d
		}
		if d, hit := configuredAskRule(candidate, cfg, major); hit {
			return d
		}
	}
	return guard
}

func CheckpointDecision(name string, cfg *config.Config, major int) Decision {
	if d, hit := hardRule(name); hit {
		return d
	}
	if d, hit := governanceAskRule(name); hit {
		return d
	}
	if d, hit := configuredAskRule(name, cfg, major); hit {
		return d
	}
	return allow()
}

func hardRule(name string) (Decision, bool) {
	switch {
	case bashglob.Match("substrate-baseline.json", name):
		return block("blocked: baseline changes are checkpoint/baseline-transaction owned; use the sanctioned checkpoint workflow\n"), true
	case bashglob.Match("*/substrate-baseline.json", name):
		return block("blocked: %s is a governed baseline path; use the sanctioned checkpoint workflow\n", name), true
	case bashglob.Match(".substrate/*", name), bashglob.Match("*/.substrate/*", name):
		return block("blocked: %s is vendored substrate core — change the kit source, then the user runs substrate update --apply --checkpoint; never commit the mirror directly\n", name), true
	}
	return allow(), false
}

var agentInstructionFiles = [...]string{"CLAUDE.md", "AGENTS.md"}

func governanceAskRule(name string) (Decision, bool) {
	for _, base := range agentInstructionFiles {
		if bashglob.Match(base, name) || bashglob.Match("*/"+base, name) {
			return ask("%s holds agent instructions. Approve only after reviewing the change; the checkpoint leaves it for you to commit.", name), true
		}
	}
	if bashglob.Match("substrate.json", name) {
		return ask("substrate.json holds this repo's Substrate policy, and the hooks read the edited file as soon as it is saved. Approve only after reviewing the change; the checkpoint leaves it for you to commit."), true
	}
	return allow(), false
}

func configuredAskRule(name string, cfg *config.Config, major int) (Decision, bool) {
	if cfg == nil || !cfg.Present {
		return allow(), false
	}
	if !cfg.PathRulesValid(major) {
		return ask("%s: fix the config. Until then the checkpoint leaves every path for you to commit.", config.PathRulesHint), true
	}
	if cfg.Asks(name) {
		return ask("%s is listed in substrate.json ask_paths. Approve only after reviewing the change; the checkpoint leaves it for you to commit.", name), true
	}
	if cfg.VerifierAsks != nil && cfg.VerifierAsks(name) {
		return ask("%s is verifier configuration declared by a Substrate profile. Approve only after reviewing the change; the checkpoint leaves it for you to commit.", name), true
	}
	return allow(), false
}
