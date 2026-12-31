package policy

import (
	"context"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/vcs"
)

func checkoutRail(ctx context.Context, session string, otherOwned func(metadata, session, target string) (root, ledgerSession string, err error)) func(string) Decision {
	visited := make(map[string]bool)
	return func(root string) Decision {
		if visited[root] {
			return allow()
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
			const conflict = "BLOCKED: jj would change checkout %s while this session has owned work in %s. "
			if ompSession(session) {
				return block(conflict+"Verify there directly, then use the substrate_checkpoint tool with checkout set to %q.\n", root, other, other)
			}
			return block(conflict+"Verify there directly, then run %s. For other jj changes, retry there without a repository override.\n", root, other, SessionCheckpointCommand(other, ledgerSession))
		}
		return allow()
	}
}

func ompSession(session string) bool {
	return strings.HasPrefix(session, "substrate-omp-")
}

func ompTransactionRefusal(kind, root, cause string) Decision {
	if kind == "checkpoint" {
		return block("BLOCKED: %s Use the substrate_checkpoint tool with checkout set to %q.\n", cause, root)
	}
	if !isJJRepo(root) {
		return block("BLOCKED: restructure requires a Jujutsu repository.\n")
	}
	return block("BLOCKED: %s Use the substrate_restructure tool.\n", cause)
}

func jjInvocationCheckout(inv vcsInvocation, fallback string) string {
	target := inv.target
	if target == "" {
		target = fallback
	}
	return vcsRoot(target, ".jj")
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
