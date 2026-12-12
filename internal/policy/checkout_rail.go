package policy

import (
	"context"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/checkout"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/vcs"
)

func ProtectCommandWithCheckoutRail(ctx context.Context, in Input, cfg *config.Config, major int, present, corrupt, explicitRoot bool, otherOwned func(metadata, session, target string) (root, ledgerSession string, err error)) Decision {
	var guard func(vcsInvocation) Decision
	if major >= 1 && validSession(in.SessionID) {
		guard = checkoutRail(ctx, in, explicitRoot, otherOwned)
	}
	return protectCommandAt(major, in, cfg, present, corrupt, guard)
}

func checkoutRail(ctx context.Context, in Input, explicitRoot bool, otherOwned func(metadata, session, target string) (root, ledgerSession string, err error)) func(vcsInvocation) Decision {
	var visited map[string]bool
	var session string
	return func(inv vcsInvocation) Decision {
		if !movesJJCheckout(inv) {
			return allow()
		}
		root := jjInvocationCheckout(inv, in.RepoRoot)
		if root == "" || visited[root] || kitver.Major(root) < 1 {
			return allow()
		}
		if visited == nil {
			visited = make(map[string]bool)
			session = in.SessionID
			if explicitRoot && strings.HasPrefix(session, "substrate-omp-") {
				key := checkout.Key(in.RepoRoot)
				if strings.HasSuffix(session, "-"+key) {
					session = strings.TrimSuffix(session, key)
				}
			}
		}
		visited[root] = true
		repo := vcs.Repo{Root: root, Kind: vcs.KindJJ}
		metadata, err := repo.MetadataDir(ctx)
		if err != nil {
			return block("BLOCKED: cannot locate repository metadata for jj checkout %s: %v\n", root, err)
		}
		other, ledgerSession, err := otherOwned(metadata, session, root)
		if err != nil {
			return block("BLOCKED: cannot read session ownership for jj checkout %s: %v\n", root, err)
		}
		if other != "" {
			return block("BLOCKED: jj would change checkout %s while this session has owned work in %s. Verify there directly, then run %s. For other jj changes, retry there without a repository override.\n", root, other, SessionCheckpointCommand(other, ledgerSession))
		}
		return allow()
	}
}

func jjInvocationCheckout(inv vcsInvocation, fallback string) string {
	target := inv.target
	if target == "" {
		target = fallback
	}
	return vcsRoot(target, ".jj")
}

func HasGovernedJJCommit(in Input) bool {
	found := false
	j := judgeShell(in, nil, func(inv vcsInvocation) Decision {
		if !found && inv.program == "jj" && inv.commitForm() {
			root := jjInvocationCheckout(inv, in.RepoRoot)
			found = root != "" && hasGateRoot(root)
		}
		return allow()
	})
	return j == nil || found
}

func movesJJCheckout(inv vcsInvocation) bool {
	if inv.program != "jj" {
		return false
	}
	switch inv.verb {
	case "new", "edit", "next", "prev", "abandon", "rebase", "restore", "squash", "split", "commit", "describe", "metaedit", "duplicate", "absorb", "revert", "backout", "undo", "redo":
		return true
	case "operation", "op":
		return inv.subcommand == "restore" || inv.subcommand == "revert"
	case "workspace":
		return inv.subcommand == "update-stale"
	}
	return false
}

func SessionCheckpointCommand(root, session string) string {
	command := "substrate checkpoint --session " + session + " --message 'type(scope): subject'"
	if root == "" {
		return command
	}
	return "(cd '" + strings.ReplaceAll(root, "'", `'\''`) + "' && " + command + ")"
}
