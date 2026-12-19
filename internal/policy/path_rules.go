package policy

import (
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

const unresolvedWordChars = "$`*?[]{}()=~<>\\"

var reRedirectOperator = lazyre.MustCompile(`^[0-9]*[<>]+&?`)

func blockIfRuleNamed(cmd string, mutator bool, cfg *config.Config, repoRoot string) (Decision, bool) {
	for _, r := range cfg.ProtectedRules {
		lit := literalPrefix(r.Match)
		if d, blocked := blockIfNamed(cmd, mutator, lit, "protected_paths"); blocked && !namedWordsClear(cmd, lit, repoRoot, cfg.Protects) {
			return d, true
		}
	}
	return allow(), false
}

func askRuleNamed(cmd string, mutator bool, cfg *config.Config, repoRoot string) (string, bool) {
	for _, r := range cfg.AskRules {
		lit := literalPrefix(r.Match)
		if namedMutation(cmd, mutator, lit) != mutationNone && !namedWordsClear(cmd, lit, repoRoot, cfg.Asks) {
			return lit, true
		}
	}
	return "", false
}

func namedWordsClear(cmd, lit, repoRoot string, governed func(string) bool) bool {
	named := false
	for _, segment := range commandSegments(cmd) {
		for _, word := range shellWords(segment) {
			if !strings.Contains(word, lit) {
				continue
			}
			named = true
			if !plainWordClear(word, repoRoot, governed) {
				return false
			}
		}
	}
	return named
}

func plainWordClear(word, repoRoot string, governed func(string) bool) bool {
	word = reRedirectOperator.ReplaceAllString(word, "")
	if word == "" || repoRoot == "" || strings.ContainsAny(word, unresolvedWordChars) {
		return false
	}
	lexical := filepath.Clean(word)
	if !filepath.IsAbs(lexical) {
		lexical = filepath.Join(repoRoot, lexical)
	}
	resolved, ok := readlinkF(lexical)
	if !ok {
		return false
	}
	for _, candidate := range [2]string{lexical, resolved} {
		rel, err := filepath.Rel(repoRoot, candidate)
		if err != nil || rel == ".." || strings.HasPrefix(rel, "../") || governed(rel) {
			return false
		}
	}
	return true
}
