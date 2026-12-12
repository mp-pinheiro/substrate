package lifecycle

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/mp-pinheiro/substrate/internal/canonjson"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/recovery"
)

const redKey = "checkpointRed"
const noBlockedOutcome = 3

func (e *Engine) blockedEnabled() bool {
	return kitver.Major(e.paths.RepoRoot) >= 1
}

func newBlockedID() string {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(nonce[:])
}

func (e *Engine) blockedEpochPath() string {
	return filepath.Join(e.stateDir, "blocked-epoch")
}

func (e *Engine) syncBlockedEpoch(fingerprint string, initialize bool) (string, error) {
	path := e.blockedEpochPath()
	epoch, err := readLedger(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if !initialize {
			return "", nil
		}
	}
	if objString(epoch, "fingerprint") == fingerprint && objString(epoch, "id") != "" {
		return objString(epoch, "id"), nil
	}
	id := newBlockedID()
	if id == "" {
		return "", errors.New("blocked outcome: cannot generate epoch ID")
	}
	return id, e.writeLedger(path, canonjson.NewObject().Set("fingerprint", fingerprint).Set("id", id))
}

func (e *Engine) BeginCheckpointRed(session, fingerprint string, paths []string) string {
	if !validSessionID(session) || fingerprint == "" || len(paths) == 0 {
		return ""
	}
	path := e.statePath(session)
	defer lockLedger(path)()
	state, err := readLedger(path)
	if err != nil || !e.boundState(state, session, fingerprint) {
		return ""
	}
	epoch, err := e.syncBlockedEpoch(fingerprint, true)
	if err != nil || epoch == "" {
		return ""
	}
	id := newBlockedID()
	if id == "" {
		return ""
	}
	state.Set(redKey, canonjson.NewObject().Set("id", id).Set("epoch", epoch).
		Set("fingerprint", fingerprint).Set("paths", stringsToValues(paths)))
	if err := e.writeLedger(path, state); err != nil {
		return ""
	}
	return id
}

func (e *Engine) FinishCheckpointRed(ctx context.Context, session, id string, report recovery.Report) bool {
	if id == "" || report.Status != "blocked" || len(report.FailedChecks) == 0 ||
		(report.Code != "gate.findings" && report.Code != "gate.ratchet") {
		return false
	}
	path := e.statePath(session)
	defer lockLedger(path)()
	state, err := readLedger(path)
	if err != nil {
		return false
	}
	red := objObject(state, redKey)
	if objString(red, "id") != id || !e.currentRedState(ctx, session, state, red) {
		return false
	}
	red.Set("code", report.Code).Set("checks", stringsToValues(report.FailedChecks)).Set("at", time.Now().UTC().Format(time.RFC3339Nano))
	return e.writeLedger(path, state) == nil
}

func (e *Engine) boundState(state *canonjson.Object, session, fingerprint string) bool {
	return objString(state, "session") == session && objString(state, "repoRoot") == e.paths.RepoRoot &&
		objString(state, "trackingError") == "" && objString(objObject(state, "observed"), "fingerprint") == fingerprint
}

func (e *Engine) currentRedState(ctx context.Context, session string, state, red *canonjson.Object) bool {
	fingerprint := objString(red, "fingerprint")
	if fingerprint == "" || !e.boundState(state, session, fingerprint) {
		return false
	}
	epoch, err := readLedger(e.blockedEpochPath())
	if err != nil || objString(epoch, "fingerprint") != fingerprint || objString(epoch, "id") != objString(red, "epoch") {
		return false
	}
	current := e.snapshot(ctx)
	if current.Error != "" || current.Fingerprint != fingerprint {
		return false
	}
	owned := intersectPreserveOrder(current.Entries.Keys(), objStringArray(state, "ownedPaths"))
	pending := subtractPreserveOrder(owned, e.foreignClaims(session, current))
	return len(pending) != 0 && slices.Equal(pending, objStringArray(red, "paths"))
}

func (e *Engine) blockedPath(id string) string {
	return filepath.Join(e.stateDir, "blocked", id+".json")
}

func validRedID(id string) bool {
	_, err := hex.DecodeString(id)
	return len(id) == 32 && err == nil
}

func blockedRefusal(message string) Result {
	return Result{Stderr: []byte("blocked outcome refused: " + message + "\n"), Code: 2}
}

func (e *Engine) recordBlocked(ctx context.Context, session string, args []string) Result {
	if !e.blockedEnabled() {
		return blockedRefusal("requires a v1 or newer evaluated Substrate kit")
	}
	usage := "usage: substrate blocked --session <id> --check <check> --receipt <red-id> --decision <text>"
	if len(args) != 6 {
		return blockedRefusal(usage)
	}
	fields := make(map[string]string, 3)
	for i := 0; i < len(args); i += 2 {
		key := args[i]
		if key != "--check" && key != "--receipt" && key != "--decision" || fields[key] != "" || strings.TrimSpace(args[i+1]) == "" {
			return blockedRefusal(usage)
		}
		fields[key] = args[i+1]
	}
	check, id, decision := fields["--check"], fields["--receipt"], strings.TrimSpace(fields["--decision"])
	if !validRedID(id) {
		return blockedRefusal("provide the red receipt ID from a failing session checkpoint")
	}
	if len(decision) > 4096 || strings.ContainsFunc(decision, unicode.IsControl) || !strings.ContainsFunc(decision, unicode.IsLetter) {
		return blockedRefusal("describe the decision needed from the user in a non-empty line (up to 4096 bytes)")
	}

	path := e.statePath(session)
	defer lockLedger(path)()
	state, err := readLedger(path)
	if err != nil {
		return blockedRefusal("no current ownership ledger for this session")
	}
	red := objObject(state, redKey)
	if objString(red, "id") != id || !e.currentRedState(ctx, session, state, red) {
		return blockedRefusal("red receipt is not current for this checkout and session; rerun the session checkpoint")
	}
	if !slices.Contains(objStringArray(red, "checks"), check) {
		return blockedRefusal("the named check did not fail on this receipt")
	}
	outcomePath := e.blockedPath(id)
	if _, err := os.Lstat(outcomePath); !os.IsNotExist(err) {
		return blockedRefusal("this red receipt already has a blocked outcome or cannot be read")
	}
	outcome := canonjson.NewObject().Set("status", "blocked").Set("repoRoot", e.paths.RepoRoot).
		Set("session", session).Set("check", check).Set("receipt", id).Set("decision", decision).
		Set("red", red).Set("at", time.Now().UTC().Format(time.RFC3339Nano))
	if err := os.MkdirAll(filepath.Dir(outcomePath), 0o700); err != nil {
		return blockedRefusal("could not create blocked outcomes directory")
	}
	if err := e.writeLedger(outcomePath, outcome); err != nil {
		return blockedRefusal("could not persist blocked outcome")
	}
	body, err := marshalLine(outcome)
	if err != nil {
		return Result{Code: 2}
	}
	return Result{Stdout: body, Code: 0}
}

func (e *Engine) consumeBlocked(ctx context.Context, session string) stopOutcome {
	path := e.statePath(session)
	defer lockLedger(path)()
	state, err := readLedger(path)
	if err != nil {
		return stopOutcome{code: noBlockedOutcome}
	}
	red := objObject(state, redKey)
	id := objString(red, "id")
	if !validRedID(id) {
		return stopOutcome{code: noBlockedOutcome}
	}
	outcome, err := readLedger(e.blockedPath(id))
	if err != nil || objString(outcome, "session") != session || objString(outcome, "repoRoot") != e.paths.RepoRoot ||
		objString(outcome, "receipt") != id || objString(outcome, "status") != "blocked" ||
		!slices.Contains(objStringArray(red, "checks"), objString(outcome, "check")) ||
		!e.currentRedState(ctx, session, state, red) {
		return stopOutcome{code: noBlockedOutcome}
	}
	state.Delete(redKey)
	state.Set("stopBlocked", false)
	if err := e.writeLedger(path, state); err != nil {
		return stopOutcome{text: "blocked outcome refused: could not finalize the blocked outcome", code: 2, plain: true}
	}
	return stopOutcome{text: fmt.Sprintf("[substrate — turn blocked] %s failed (red receipt %s). Decision needed: %s. Work left uncommitted; no verification passed or approval granted.",
		objString(outcome, "check"), id, objString(outcome, "decision"))}
}
