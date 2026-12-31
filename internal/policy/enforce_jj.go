package policy

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

var (
	reJJGit     = lazyre.MustCompile(`jj\s+git`)
	reGitMutate = compileLocaleRegexp(`git[[:space:]]+(commit|add|rebase|merge|reset|restore|switch|checkout|cherry-pick|revert|stash|clean|am|apply)([[:space:]"\\]|$)`)
	reGitPush   = compileLocaleRegexp(`git[[:space:]]+push`)
	reTagPush   = compileLocaleRegexp(`(--tags|[[:space:]]v[0-9])`)
)

func isJJRepo(repoRoot string) bool {
	info, err := os.Stat(filepath.Join(repoRoot, ".jj"))
	return err == nil && info.IsDir()
}

// jq's oniguruma \s matches \n like RE2's, so this gsub runs on the
// whole command, not per line, before the per-line guards below.
func EnforceJJ(in Input, repoRoot string) Decision {
	if !isJJRepo(repoRoot) {
		return allow()
	}
	cmd := reJJGit.ReplaceAllString(in.Command, "JJ_GIT")
	if cmd == "" {
		return allow()
	}
	if reGitMutate.match(cmd) {
		return jjMutationDecision(in.SessionID, kitver.Major(repoRoot) < 1)
	}
	if reGitPush.match(cmd) {
		if reTagPush.match(cmd) {
			return allow()
		}
		return jjPushDecision()
	}
	return allow()
}

var vcsReadValues = wordSet(`--message --file --author --date --fixup --squash --reuse-message --reedit-message
	--template --source --exclude --directory --include --pathspec-from-file --format --output
	--reason --remote --bookmark --revision --config --config-file --repository --push-option
	--receive-pack --exec --repo`)

func vcsReadOnlyForm(v vcsInvocation) bool {
	dryRun, staged, worktree, check, stat, apply, resetMode := false, false, false, false, false, false, false
	operands := 0
	shortValues := "mF"
	if v.program == "git" {
		switch v.verb {
		case "clean", "apply":
			shortValues = "ep"
		case "restore":
			shortValues = "s"
		case "commit":
			shortValues = "mFCct"
		case "push":
			shortValues = "o"
		case "archive":
			shortValues = "o"
		case "worktree":
			shortValues = "bB"
		}
	}
	for i := 0; i < len(v.args); i++ {
		a := v.args[i]
		if a == "--" {
			if i+1 < len(v.args) {
				operands += 2
			}
			break
		}
		if a == "--help" {
			return true
		}
		if !strings.HasPrefix(a, "-") {
			operands++
			continue
		}
		if name, _, attached := strings.Cut(a, "="); vcsReadValues()[name] {
			if !attached {
				i++
			}
			continue
		}
		switch a {
		case "--dry-run":
			dryRun = true
		case "--no-dry-run":
			dryRun = false
		case "--staged":
			staged = true
		case "--no-staged":
			staged = false
		case "--worktree":
			worktree = true
		case "--no-worktree":
			worktree = false
		case "--check":
			check = true
		case "--no-check":
			check = false
		case "--stat", "--numstat", "--summary":
			stat = true
		case "--no-stat", "--no-numstat", "--no-summary":
			stat = false
		case "--apply":
			apply = true
		case "--hard", "--merge", "--keep", "--soft":
			resetMode = true
		}
		if len(a) < 2 || a[1] == '-' {
			continue
		}
		for k := 1; k < len(a); k++ {
			letter := a[k]
			if strings.IndexByte(shortValues, letter) >= 0 {
				if k+1 == len(a) {
					i++
				}
				break
			}
			switch letter {
			case 'n':
				if v.program == "git" && v.verb != "commit" {
					dryRun = true
				}
			case 'S':
				staged = true
			case 'W':
				worktree = true
			}
		}
	}
	if v.program == "jj" {
		return v.verb == "git" && v.subcommand == "push" && dryRun
	}
	switch v.verb {
	case "clean", "add", "push", "commit":
		return dryRun
	case "restore":
		return staged && !worktree
	case "reset":
		return operands > 1 && !resetMode
	case "apply":
		return (check || stat) && !apply
	case "stash":
		return len(v.args) > 0 && (v.args[0] == "list" || v.args[0] == "show")
	}
	return false
}

func jjMutationDecision(session string, legacy bool) Decision {
	if legacy {
		return block("BLOCKED: this repo is jj-managed — use substrate_checkpoint after direct verification, not direct VCS mutation (see docs/jj-workflow.md).\n")
	}
	const forbidden = "BLOCKED: this jj-managed repository does not allow direct Git mutations. "
	if ompSession(session) {
		return block(forbidden + "To commit session-owned work after direct verification, use the substrate_checkpoint tool.\n")
	}
	return block(forbidden + "To commit session-owned work after direct verification, run substrate checkpoint with your current lifecycle session ID.\n")
}

func jjPushDecision() Decision {
	return block("BLOCKED: use the guarded publication workflow, not git push, in this jj-managed repo (release tags are the exception: 'git push origin vX.Y.Z'). See docs/jj-workflow.md.\n")
}
