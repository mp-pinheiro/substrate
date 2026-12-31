package lifecycle

import (
	"context"
	"fmt"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/canonjson"
	"github.com/mp-pinheiro/substrate/internal/checkout"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/policy"
)

// stopDecision is the pure projection of the batched jq computation at
// agent-lifecycle.sh:233-262 plus its derived-value overrides — no disk/subprocess I/O, so the whole matrix is table-testable.
type stopDecision struct {
	Pending           []string
	Unowned           []string
	RevisionBypass    bool
	Tracking          string
	CurrentError      string
	AttemptCheckpoint bool
	CleanExit         bool
	StopActive        bool
	AlreadyBlocked    bool
}

func evaluateStop(state *canonjson.Object, current *Snapshot, stopActive bool, contested []string) stopDecision {
	paths := current.Entries.Keys()
	owned := subtractPreserveOrder(objStringArray(state, "ownedPaths"), contested)
	pending := intersectPreserveOrder(paths, owned)
	unowned := subtractPreserveOrder(paths, owned)

	completed := objString(state, "completedCommit")
	initialRevision := objString(objObject(state, "initial"), "revision")
	tracking := objString(state, "trackingError")
	currentError := current.Error
	fingerprintChanged := current.Fingerprint != objString(objObject(state, "observed"), "fingerprint")

	revisionBypass := current.Revision != initialRevision && current.Revision != completed

	if len(owned) > 0 && fingerprintChanged {
		tracking = "working copy changed outside an observed Claude tool call"
	}
	if tracking != "" && len(paths) == 0 {
		tracking = ""
	}

	return stopDecision{
		Pending:           pending,
		Unowned:           unowned,
		RevisionBypass:    revisionBypass,
		Tracking:          tracking,
		CurrentError:      currentError,
		AttemptCheckpoint: len(pending) > 0 && tracking == "" && currentError == "" && !stopActive,
		CleanExit:         len(pending) == 0 && !revisionBypass && tracking == "" && currentError == "",
		StopActive:        stopActive,
		AlreadyBlocked:    objBool(state, "stopBlocked", false),
	}
}

func (d stopDecision) reasonText(session, autoNote, root string) string {
	reason := "[substrate \u2014 completion blocked]"
	if root != "" {
		reason = "[substrate completion blocked]"
	}
	if len(d.Pending) > 0 {
		reason += fmt.Sprintf(" Agent-owned pending paths: %s.", strings.Join(d.Pending, ", "))
	}
	if len(d.Unowned) > 0 {
		reason += fmt.Sprintf(" Unowned pending paths: %s.", strings.Join(d.Unowned, ", "))
	}
	if d.RevisionBypass {
		reason += " Repository revision changed without a checkpoint receipt."
	}
	if d.Tracking != "" {
		reason += fmt.Sprintf(" Ownership error: %s.", d.Tracking)
	}
	if d.CurrentError != "" {
		reason += fmt.Sprintf(" Inspection error: %s.", d.CurrentError)
	}
	reason += autoNote
	if root != "" && autoNote != "" {
		return reason
	}
	if root == "" {
		reason += " Run direct verification, then: "
	} else {
		reason += " Run direct verification in this checkout, then run "
	}
	reason += policy.SessionCheckpointCommand(root, session) + ". Never push."
	return reason
}

func stopSystemMessage(message string) Result {
	doc := canonjson.NewObject().Set("systemMessage", message)
	body, err := marshalLine(doc)
	if err != nil {
		return Result{Code: 2}
	}
	return Result{Stdout: body, Code: 0}
}

type stopOutcome struct {
	text  string
	code  int
	plain bool
}

func (o stopOutcome) result() Result {
	if o.text == "" {
		return Result{Code: o.code}
	}
	if o.code == 0 {
		return stopSystemMessage(o.text)
	}
	if o.plain {
		return Result{Stderr: []byte(o.text + "\n"), Code: o.code}
	}
	doc := canonjson.NewObject().Set("decision", "block").Set("reason", o.text)
	body, err := marshalLine(doc)
	if err != nil {
		return Result{Code: 2}
	}
	return Result{Stderr: body, Code: o.code}
}

func (e *Engine) Stop(ctx context.Context, payload []byte) Result {
	session, _ := sessionFromPayload(payload)
	stopActive := stopHookActive(payload)
	major := kitver.Major(e.paths.RepoRoot)
	primary := e.stopCheckout(ctx, session, stopActive, major)
	aggregate := major >= 1
	root := checkout.Canonical(e.paths.RepoRoot)
	checkouts, err := SessionCheckouts(e.metadataDir, session)
	var messages []string
	blocked := false
	add := func(root string, o stopOutcome) {
		if o.code != 0 {
			blocked = true
			if o.text == "" {
				o.text = "Could not read session ownership."
			}
		}
		if o.text != "" {
			messages = append(messages, fmt.Sprintf("Checkout %s. %s", root, o.text))
		}
	}
	if aggregate {
		add(root, primary)
	}
	for _, c := range checkouts {
		if c.Session != session || checkout.Canonical(c.Root) == root {
			continue
		}
		major := kitver.Major(c.Root)
		if major < 1 {
			continue
		}
		if !aggregate {
			aggregate = true
			add(root, primary)
		}
		child, childErr := e.forCheckout(ctx, c)
		if childErr != nil {
			add(c.Root, stopOutcome{text: childErr.Error(), code: 2})
			continue
		}
		add(c.Root, child.stopCheckout(ctx, session, stopActive, major))
	}
	if !aggregate {
		return primary.result()
	}
	if err != nil {
		blocked = true
		messages = append(messages, "Could not read session checkouts. "+err.Error())
	}
	outcome := stopOutcome{text: strings.Join(messages, "\n")}
	if blocked && !stopActive {
		outcome.code = 2
	}
	return outcome.result()
}

func (e *Engine) stopCheckout(ctx context.Context, session string, stopActive bool, major int) stopOutcome {
	statePath := e.statePath(session)
	state, present, err := e.loadLedgerOrBail(statePath)
	if !present {
		return stopOutcome{}
	}
	if err != nil {
		return stopOutcome{code: 2}
	}
	if _, present := state.Get(redKey); major >= 1 && present {
		if outcome := e.consumeBlocked(ctx, session); outcome.code != noBlockedOutcome {
			return outcome
		}
	}
	current := e.snapshot(ctx)
	decision := evaluateStop(state, current, stopActive, e.foreignClaims(session, current))
	if major >= 1 && len(decision.Pending) == 0 && decision.Tracking == "" && decision.CurrentError == "" {
		return stopOutcome{}
	}
	cfg, _ := config.LoadConfig(e.paths.ConfigPath)
	if err := policy.ConfigureVerifier(cfg, e.paths.SubstrateDir, major); err != nil {
		message := fmt.Sprintf("[substrate — hand to user] %v", err)
		if major >= 1 && !stopActive {
			return stopOutcome{text: message, code: 2}
		}
		return stopOutcome{text: message}
	}
	uncommittable := 0
	var handoff []string
	for _, path := range decision.Pending {
		switch policy.CheckpointDecision(path, cfg, major).Level {
		case policy.LevelAllow, policy.LevelWarn:
		case policy.LevelAsk:
			uncommittable++
			handoff = append(handoff, path)
		default:
			uncommittable++
		}
	}
	if len(decision.Pending) > 0 && uncommittable == len(decision.Pending) {
		message := fmt.Sprintf("[substrate — hand to user] pending paths are policy-protected and can never be agent-committed: %s. Ask the user to commit them; no checkpoint retry will succeed.", strings.Join(decision.Pending, ", "))
		if major >= 1 && !stopActive {
			return stopOutcome{text: message, code: 2}
		}
		return stopOutcome{text: message}
	}

	autoNote := ""
	if decision.AttemptCheckpoint {
		out, code, runErr := e.runAutoCheckpoint(ctx, session, major >= 1)
		if runErr != nil {
			out, code = runErr.Error(), -1
		}
		report, valid := recoveryReport(out)
		if code == 0 {
			commit, publicationWarning := stopCheckpointReceipt(out)
			if commit == "" {
				autoNote = " [substrate — hand to user] recovery.protocol-invalid: automatic checkpoint returned no valid receipt."
				if major >= 1 {
					autoNote = " Automatic checkpoint returned no valid receipt. Preserve the pending work and hand the output to the user: " + strings.TrimSpace(out)
				}
			} else {
				message := fmt.Sprintf("Substrate auto-checkpoint %s committed agent-owned work. No push performed.", commit)
				if len(handoff) > 0 {
					message += fmt.Sprintf(" Left for the user to review and commit: %s.", strings.Join(handoff, ", "))
				}
				if major >= 1 && publicationWarning != "" {
					message += "\n" + publicationWarning
				}
				return stopOutcome{text: message}
			}
		} else if valid {
			autoNote = fmt.Sprintf(" %s %s: %s. %s Next: %s", report.Label(), report.Code, report.Summary, strings.Join(report.Details, " "), report.Next)
		} else {
			autoNote = " [substrate — hand to user] recovery.protocol-invalid: preserve pending work and hand this raw output to the user: " + strings.TrimSpace(out)
			if major >= 1 {
				autoNote = " Automatic checkpoint failed without a recovery report. Preserve the pending work and hand this raw output to the user: " + strings.TrimSpace(out)
			}
		}
	}

	if decision.CleanExit {
		return stopOutcome{}
	}

	root := ""
	if major >= 1 {
		root = e.paths.RepoRoot
	}
	reason := decision.reasonText(session, autoNote, root)

	if decision.StopActive || (major < 1 && decision.AlreadyBlocked) {
		return stopOutcome{text: reason}
	}

	if major < 1 {
		state.Set("stopBlocked", true)
		if err := e.writeLedger(statePath, state); err != nil {
			return stopOutcome{code: 2}
		}
	}
	return stopOutcome{text: reason, code: 2}
}

func stopHookActive(payload []byte) bool {
	val, err := canonjson.Unmarshal(payload)
	if err != nil {
		return false
	}
	obj, ok := val.(*canonjson.Object)
	if !ok {
		return false
	}
	v, ok := obj.Get("stop_hook_active")
	if !ok {
		return false
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return t == "true"
	default:
		return false
	}
}
