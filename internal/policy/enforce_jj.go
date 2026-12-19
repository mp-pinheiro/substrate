package policy

import (
	"os"
	"path/filepath"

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
		return jjMutationDecision()
	}
	if reGitPush.match(cmd) {
		if reTagPush.match(cmd) {
			return allow()
		}
		return jjPushDecision()
	}
	return allow()
}

func jjMutationDecision() Decision {
	return block("BLOCKED: this repo is jj-managed — use substrate_checkpoint after direct verification, not direct VCS mutation (see docs/jj-workflow.md).\n")
}

func jjPushDecision() Decision {
	return block("BLOCKED: use the guarded publication workflow, not git push, in this jj-managed repo (release tags are the exception: 'git push origin vX.Y.Z'). See docs/jj-workflow.md.\n")
}
