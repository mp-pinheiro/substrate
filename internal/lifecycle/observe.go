package lifecycle

import (
	"context"
	"os"
	"path/filepath"

	"github.com/mp-pinheiro/substrate/internal/canonjson"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

func (e *Engine) Observe(ctx context.Context, payload []byte) Result {
	session, _ := sessionFromPayload(payload)
	phase := toolPhaseFromPayload(payload)
	statePath := e.statePath(session)
	defer lockLedger(statePath)()
	current := e.snapshot(ctx)
	blockedEnabled := e.blockedEnabled()
	if blockedEnabled {
		fingerprint := current.Fingerprint
		if current.Error != "" {
			fingerprint = ""
		}
		if _, err := e.syncBlockedEpoch(fingerprint, false); err != nil {
			return Result{Stderr: []byte(err.Error() + "\n"), Code: 2}
		}
	}

	if _, err := os.Stat(statePath); err != nil {
		var trackingError canonjson.Value = "SessionStart ownership state missing"
		if blockedEnabled && phase.event == "PreToolUse" {
			trackingError = nullable(current.Error)
		}
		state := newLedger(session, e.paths.RepoRoot, current, trackingError)
		openToolWindow(state, phase, current)
		return e.writeLedgerResult(statePath, state)
	}

	state, err := readLedger(statePath)
	if err != nil {
		return Result{Code: 2}
	}
	// SAFETY: reconcileLedger nil-derefs on initial.Set if .initial is absent/null.
	if objObject(state, "initial") == nil {
		return Result{Code: 2}
	}

	observed := objObject(state, "observed")
	changed := computeChanged(objObject(observed, "entries"), current.Entries)
	beforeRevision := objString(observed, "revision")
	currentRevision := current.Revision
	during := closeToolWindow(state, phase, current)
	credited := changed
	if e.worksElsewhere(ctx, phase.cwd) {
		credited = during
	}
	record := func(next *canonjson.Object) Result {
		updateClaims(next, changed, during, e.editedFiles(phase), current)
		openToolWindow(next, phase, current)
		return e.writeLedgerResult(statePath, next)
	}
	if _, present := state.Get(redKey); present &&
		(current.Fingerprint != objString(observed, "fingerprint") || current.Error != "") {
		state.Delete(redKey)
	}

	if beforeRevision != currentRevision && e.maintenanceReconcileApplies(ctx, beforeRevision, currentRevision) {
		next := reconcileLedger(state, current, credited)
		next.Set("trackingError", nil)
		next.Set("driftNotice", nil)
		next.Set("stopBlocked", false)
		next.Set("completedCommit", current.Revision)
		return record(next)
	}

	ownedBeforeReconcile := objStringArray(state, "ownedPaths")
	next := reconcileLedger(state, current, credited)
	if len(changed) > 0 {
		next.Set("stopBlocked", false)
		next.Set("completedCommit", nil)
	}
	next.Set("trackingError", nullable(current.Error))
	if len(objStringArray(next, "ownedPaths")) == 0 {
		next.Set("driftNotice", nil)
	} else if beforeRevision != currentRevision && (len(changed) > 0 || len(ownedBeforeReconcile) > 0) {
		next.Set("driftNotice", "repository revision changed outside the checkpoint transaction; ownership re-baselined")
	}

	return record(next)
}

func computeChanged(before, after *canonjson.Object) []string {
	seen := map[string]bool{}
	var all []string
	if before != nil {
		for _, k := range before.Keys() {
			if !seen[k] {
				seen[k] = true
				all = append(all, k)
			}
		}
	}
	if after != nil {
		for _, k := range after.Keys() {
			if !seen[k] {
				seen[k] = true
				all = append(all, k)
			}
		}
	}
	sorted := sortedUnique(all)
	var changed []string
	for _, k := range sorted {
		var bv, av canonjson.Value
		if before != nil {
			bv, _ = before.Get(k)
		}
		if after != nil {
			av, _ = after.Get(k)
		}
		if bv != av {
			changed = append(changed, k)
		}
	}
	return changed
}

// reconcileLedger ports the `reconcile` jq filter verbatim (agent-lifecycle.sh:140-145): rebaseline observed/initial against current, recompute ownedPaths.
func reconcileLedger(state *canonjson.Object, current *Snapshot, changed []string) *canonjson.Object {
	state.Set("observed", current.Doc())

	initial := objObject(state, "initial")
	initialEntries := objObject(initial, "entries")
	filtered := canonjson.NewObject()
	if initialEntries != nil {
		for _, k := range initialEntries.Keys() {
			if _, ok := current.Entries.Get(k); ok {
				v, _ := initialEntries.Get(k)
				filtered.Set(k, v)
			}
		}
	}
	initial.Set("entries", filtered)
	initial.Set("revision", current.Revision)

	owned := objStringArray(state, "ownedPaths")
	union := sortedUnique(append(append([]string(nil), owned...), changed...))
	var newOwned []string
	for _, p := range union {
		_, inCurrent := current.Entries.Get(p)
		_, inInit := filtered.Get(p)
		if inCurrent && !inInit {
			newOwned = append(newOwned, p)
		}
	}
	state.Set("ownedPaths", stringsToValues(newOwned))
	return state
}

func (e *Engine) maintenanceReconcileApplies(ctx context.Context, from, to string) bool {
	receiptPath := filepath.Join(e.metadataDir, "substrate", "maintenance-receipt.json")
	if !e.maintenanceReceiptMatches(ctx, receiptPath) {
		return false
	}
	return e.receiptFieldsMatch(receiptPath, from, to)
}

func (e *Engine) maintenanceReceiptMatches(ctx context.Context, receiptPath string) bool {
	bin, err := xshell.EngineBin()
	if err != nil {
		return false
	}
	res, err := xshell.RunIn(ctx, e.paths.RepoRoot, bin, "maintenance", "repository-receipt-matches")
	if err != nil || res.Code != 0 {
		return false
	}
	return true
}

func (e *Engine) receiptFieldsMatch(receiptPath, from, to string) bool {
	raw, err := os.ReadFile(receiptPath)
	if err != nil {
		return false
	}
	val, err := canonjson.Unmarshal(raw)
	if err != nil {
		return false
	}
	obj, ok := val.(*canonjson.Object)
	if !ok {
		return false
	}
	op := stringEquals(obj, "operation", "init") ||
		stringEquals(obj, "operation", "bootstrap") ||
		stringEquals(obj, "operation", "update")
	if !op {
		return false
	}
	if !boolEquals(obj, "noPush", true) {
		return false
	}
	repository := objObject(obj, "repository")
	if repository == nil {
		return false
	}
	return stringEquals(repository, "status", "committed") &&
		stringEquals(repository, "fromRevision", from) &&
		stringEquals(repository, "toRevision", to) &&
		stringEquals(repository, "commit", to)
}
