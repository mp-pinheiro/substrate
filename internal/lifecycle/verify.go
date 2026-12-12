package lifecycle

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/canonjson"
	"github.com/mp-pinheiro/substrate/internal/checkout"
	"github.com/mp-pinheiro/substrate/internal/policy"
)

func (e *Engine) Verify(ctx context.Context, session string) Result {
	statePath := e.statePath(session)
	useCheckouts := e.blockedEnabled()
	if _, err := os.Stat(statePath); err != nil {
		if useCheckouts {
			if message := e.otherCheckoutRefusal(ctx, session); message != "" {
				return Result{Stderr: []byte(message), Code: 2}
			}
		}
		return Result{Stderr: []byte("checkpoint blocked: agent ownership state is missing\n"), Code: 2}
	}
	state, err := readLedger(statePath)
	if err != nil {
		return Result{Code: 2}
	}

	if objString(state, "repoRoot") != e.paths.RepoRoot {
		return Result{Stderr: []byte("checkpoint blocked: ownership state belongs to another repository\n"), Code: 2}
	}

	if trackingError := objString(state, "trackingError"); trackingError != "" {
		return Result{Stderr: []byte(fmt.Sprintf("checkpoint blocked: %s\n", trackingError)), Code: 2}
	}

	current := e.snapshot(ctx)
	if current.Error != "" {
		return Result{Stderr: []byte("checkpoint blocked: working-copy inspection failed\n"), Code: 2}
	}

	observed := objObject(state, "observed")
	stale := current.Fingerprint != objString(observed, "fingerprint")
	if stale && !useCheckouts {
		return Result{Stderr: []byte("checkpoint blocked: working copy changed outside an observed agent tool call\n"), Code: 2}
	}

	owned := intersectPreserveOrder(current.Entries.Keys(), objStringArray(state, "ownedPaths"))
	contested := intersectPreserveOrder(e.foreignClaims(session, current), owned)
	pending := subtractPreserveOrder(owned, contested)
	if useCheckouts && len(pending) == 0 {
		if message := e.otherCheckoutRefusal(ctx, session); message != "" {
			return Result{Stderr: []byte(message), Code: 2}
		}
	}
	if useCheckouts && stale {
		return Result{Stderr: []byte("checkpoint blocked: working copy changed outside an observed agent tool call\n"), Code: 2}
	}
	if len(pending) == 0 && len(contested) > 0 {
		return Result{Stderr: []byte(fmt.Sprintf("checkpoint blocked: another agent session's tool calls changed every pending path this session touched: %s; leave them to that session or the user\n", strings.Join(contested, ", "))), Code: 2}
	}
	if len(pending) == 0 {
		if useCheckouts {
			return Result{Stderr: []byte("checkpoint blocked: no pending agent-owned changes in this checkout\n"), Code: 2}
		}
		return Result{Stderr: []byte("checkpoint blocked: no pending agent-owned changes; if the work is in another governed repo, commit it there: (cd <repo> && ./bin/substrate checkpoint --message <msg> --path <path>)\n"), Code: 2}
	}

	doc := canonjson.NewObject().Set("paths", stringsToValues(pending)).Set("fingerprint", current.Fingerprint)
	out, err := marshalLine(doc)
	if err != nil {
		return Result{Code: 2}
	}
	return Result{Stdout: out, Code: 0}
}

func (e *Engine) otherCheckoutRefusal(ctx context.Context, session string) string {
	checkouts, err := SessionCheckouts(e.metadataDir, session)
	root := checkout.Canonical(e.paths.RepoRoot)
	var commands []string
	for _, c := range checkouts {
		if c.Session != session || len(c.OwnedPaths) == 0 || checkout.Canonical(c.Root) == root {
			continue
		}
		child, childErr := e.forCheckout(ctx, c)
		if childErr != nil {
			continue
		}
		current := child.snapshot(ctx)
		if current.Error != "" {
			continue
		}
		pending := intersectPreserveOrder(current.Entries.Keys(), c.OwnedPaths)
		if len(pending) == 0 || len(subtractPreserveOrder(pending, child.foreignClaims(session, current))) == 0 {
			continue
		}
		commands = append(commands, policy.SessionCheckpointCommand(c.Root, session))
	}
	if len(commands) > 0 {
		return "checkpoint blocked: this session has pending agent-owned changes in other checkouts. Verify there directly and checkpoint each checkout.\n" + strings.Join(commands, "\n") + "\n"
	}
	if err != nil {
		return "checkpoint blocked: could not read session checkouts: " + err.Error() + "\n"
	}
	return ""
}
