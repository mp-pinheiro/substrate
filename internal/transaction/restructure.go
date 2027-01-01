package transaction

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mp-pinheiro/substrate/internal/canonjson"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/lifecycle"
	"github.com/mp-pinheiro/substrate/internal/logx"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

// RunRestructure implements the restructure transaction (jj-only split/describe/squash).
func RunRestructure(ctx context.Context, args []string) int {
	opts, code := parseRestructureArgs(args)
	if code != 0 {
		return code
	}

	repoRoot, err := resolveRepoRoot()
	if err != nil {
		logx.Err().Line("restructure blocked: %v", err)
		return ExitPreflight
	}

	for _, message := range []string{opts.message, opts.message2} {
		if err := CheckMessage(repoRoot, message); err != nil {
			logx.Err().Line("restructure blocked: %v", err)
			return ExitPreflight
		}
	}

	if _, err := os.Stat(filepath.Join(repoRoot, ".jj")); err != nil || !xshell.Have("jj") {
		logx.Err().Line("restructure blocked: requires a Jujutsu repository (`.jj` + `jj` on PATH)")
		return ExitPreflight
	}

	repo, err := DetectRepo(repoRoot)
	if err != nil {
		logx.Err().Line("restructure blocked: %v", err)
		return ExitPreflight
	}

	metadataDir, err := ResolveMetadataDir(ctx, repo)
	if err != nil {
		logx.Err().Line("restructure blocked: no repository metadata found")
		return ExitPreflight
	}

	targetChange := resolveChange(ctx, repo, opts.revision)
	if targetChange == "" {
		logx.Err().Line("restructure blocked: revision does not resolve to exactly one commit: %s", opts.revision)
		return ExitPreflight
	}

	var allowedChanges []string
	if opts.session != "" {
		stateDir := lifecycle.StateDir(metadataDir, repoRoot)
		allowedChanges = readSessionChanges(stateDir, opts.session)
	} else {
		allowedChanges = opts.allowChanges
	}
	if len(allowedChanges) == 0 {
		logx.Err().Line("restructure blocked: no session-authored commits to restructure; checkpoint first")
		return ExitPreflight
	}
	if !isAllowedRestructure(targetChange, allowedChanges) {
		logx.Err().Line("restructure blocked: %s is not an agent session-authored commit", opts.revision)
		return ExitPreflight
	}

	stop := watchInterruption(ctx, repoRoot)
	return stop.finish(runRestructure(ctx, stop, repo, metadataDir, targetChange, allowedChanges, opts))
}

func inspectDeadRestructure(ctx context.Context, dead deadLock) (string, []string) {
	before, started := dead.note(lockBaseNote)
	if !started {
		return nothingChanged, nil
	}
	if now := jjOpID(ctx, &vcs.Repo{Root: dead.root, Kind: vcs.KindJJ}, "--ignore-working-copy"); now != before {
		return "", []string{fmt.Sprintf("it started from jj operation %.12s and the repository is now at operation %.12s", before, now)}
	}
	return nothingChanged, nil
}

func runRestructure(ctx context.Context, stop interruption, repo *vcs.Repo, metadataDir, targetChange string, allowedChanges []string, opts restructureOpts) int {
	lock, err := lockRepo(stop, repo.Root, filepath.Join(metadataDir, "substrate-restructure.lock"), inspectDeadRestructure)
	if err != nil {
		logx.Err().Line("restructure blocked: %v", err)
		return ExitPreflight
	}
	defer lock.release()
	ctx = lock.shared(ctx)

	pendingBefore := sortedDiffNames(ctx, repo)
	tipBefore := jjTip(ctx, repo)
	opBefore := jjOpID(ctx, repo)
	if tipBefore == "" || opBefore == "" {
		logx.Err().Line("restructure blocked: cannot capture the current operation state")
		return ExitPreflight
	}
	if err := lock.note(lockBaseNote, []byte(opBefore)); err != nil {
		logx.Err().Line("restructure blocked: %v", err)
		return ExitPreflight
	}

	own := &ownOperations{repo: repo, before: opBefore, tip: tipBefore}
	if err := executeRestructure(ctx, own, metadataDir, opts, targetChange, allowedChanges, pendingBefore, tipBefore); err != nil {
		outcome, undoErr := own.undo(context.WithoutCancel(ctx))
		if undoErr != nil {
			logx.Err().Line("restructure failed: %v; its changes were not undone: %v\nnext: find the restructure in jj op log and run jj op revert on it", err, undoErr)
			return 1
		}
		logx.Err().Line("restructure failed: %v; %s", err, outcome)
		return 1
	}

	if opts.json {
		receiptJSON := readReceipt(metadataDir)
		logx.Out().Line("%s", receiptJSON)
	} else {
		logx.Out().Line("restructured: %s (%s)", targetChange, opts.op)
	}
	return 0
}

type restructureOpts struct {
	op           string
	revision     string
	into         string
	message      string
	message2     string
	session      string
	json         bool
	paths        []string
	allowChanges []string
}

func parseRestructureArgs(args []string) (restructureOpts, int) {
	var opts restructureOpts
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--op":
			i++
			if i >= len(args) {
				rsUsage()
				return opts, ExitPreflight
			}
			opts.op = args[i]
		case "--revision":
			i++
			if i >= len(args) {
				rsUsage()
				return opts, ExitPreflight
			}
			opts.revision = args[i]
		case "--into":
			i++
			if i >= len(args) {
				rsUsage()
				return opts, ExitPreflight
			}
			opts.into = args[i]
		case "--message":
			i++
			if i >= len(args) {
				rsUsage()
				return opts, ExitPreflight
			}
			opts.message = args[i]
		case "--message2":
			i++
			if i >= len(args) {
				rsUsage()
				return opts, ExitPreflight
			}
			opts.message2 = args[i]
		case "--path":
			i++
			if i >= len(args) {
				rsUsage()
				return opts, ExitPreflight
			}
			opts.paths = append(opts.paths, args[i])
		case "--session":
			i++
			if i >= len(args) {
				rsUsage()
				return opts, ExitPreflight
			}
			opts.session = args[i]
		case "--allow-change":
			i++
			if i >= len(args) {
				rsUsage()
				return opts, ExitPreflight
			}
			opts.allowChanges = append(opts.allowChanges, args[i])
		case "--json":
			opts.json = true
		default:
			rsUsage()
			return opts, ExitPreflight
		}
	}
	switch opts.op {
	case "split", "describe", "squash":
	default:
		rsUsage()
		return opts, ExitPreflight
	}
	if opts.revision == "" {
		rsUsage()
		return opts, ExitPreflight
	}
	if opts.message != "" && !convCommitRe.MatchString(opts.message) {
		logx.Err().Line("restructure blocked: message must follow Conventional Commits — type(scope): subject")
		return opts, ExitPreflight
	}
	if opts.message2 != "" && !convCommitRe.MatchString(opts.message2) {
		logx.Err().Line("restructure blocked: --message2 must follow Conventional Commits")
		return opts, ExitPreflight
	}
	return opts, 0
}

func rsUsage() {
	logx.Err().Line("usage: substrate-engine restructure --op split|describe|squash --revision <rev> --message \"type(scope): subject\" [--message2 \"type(scope): subject\"] [--into <rev>] [--path <p> ...] (--session <id> | --allow-change <change-id> ...) [--json]")
}

type ownOperations struct {
	repo     *vcs.Repo
	before   string
	tip      string
	commands []string
}

func (o *ownOperations) run(ctx context.Context, command []string, args ...string) error {
	o.commands = append(o.commands, "jj "+strings.Join(command, " ")+" ")
	if err := xshell.Check(xshell.RunIn(ctx, o.repo.Root, "jj", slices.Concat(command, args)...)); err != nil {
		return fmt.Errorf("jj %s rejected the transaction: %w", command[0], err)
	}
	return nil
}

func (o *ownOperations) list(ctx context.Context) ([]string, error) {
	if len(o.commands) == 0 {
		return nil, nil
	}
	res, err := xshell.RunInC(ctx, o.repo.Root, "jj", "--ignore-working-copy", "op", "log", "--no-graph", "--limit", "200",
		"-T", `id.short(64) ++ "\0" ++ if(snapshot, "", attributes) ++ " \0"`)
	if err = xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("jj op log: %w", err)
	}
	var ids []string
	fields := strings.Split(string(res.Stdout), "\x00")
	for i := 0; i+1 < len(fields) && fields[i] != o.before; i += 2 {
		if slices.ContainsFunc(o.commands, func(command string) bool { return strings.Contains(fields[i+1], command) }) {
			ids = append(ids, fields[i])
		}
	}
	return ids, nil
}

func (o *ownOperations) undo(ctx context.Context) (string, error) {
	ids, err := o.list(ctx)
	if err != nil {
		return "", err
	}
	if len(ids) == 0 {
		return "nothing was changed", nil
	}
	for _, id := range ids {
		if err := xshell.Check(xshell.RunIn(ctx, o.repo.Root, "jj", "op", "revert", id)); err != nil {
			return "", fmt.Errorf("jj op revert %.12s: %w", id, err)
		}
	}
	if err := o.replaceTip(ctx); err != nil {
		return "", err
	}
	if doubled := setDifferenceSorted(o.divergent(ctx, "--at-operation", o.before), o.divergent(ctx)); len(doubled) != 0 {
		return "its changes were undone, and jj shows two versions of " + strings.Join(doubled, ", ") + " because that commit changed meanwhile", nil
	}
	return "its changes were undone", nil
}

func (o *ownOperations) divergent(ctx context.Context, flags ...string) []string {
	res, err := xshell.RunInC(ctx, o.repo.Root, "jj", append(flags, "log", "--no-graph", "-r", "mutable()", "-T", `if(divergent, change_id.short() ++ "\n")`)...)
	if err != nil || res.Code != 0 {
		return nil
	}
	return slices.Compact(splitNonEmpty(string(res.Stdout)))
}

func (o *ownOperations) replaceTip(ctx context.Context) error {
	res, err := xshell.RunInC(ctx, o.repo.Root, "jj", "log", "--no-graph", "-r", "("+o.tip+" & ::visible_heads()) ~ @", "-T", "if(divergent, change_id)")
	if err = xshell.Check(res, err); err != nil {
		return fmt.Errorf("jj log: %w", err)
	}
	change := strings.TrimSpace(string(res.Stdout))
	if change == "" {
		return nil
	}
	for _, args := range [][]string{
		{"rebase", "-s", "change_id(" + change + ") ~ " + o.tip, "-d", "parents(" + o.tip + ")"},
		{"abandon", o.tip},
	} {
		if err := xshell.Check(xshell.RunIn(ctx, o.repo.Root, "jj", args...)); err != nil {
			return fmt.Errorf("jj %s: %w", args[0], err)
		}
	}
	return nil
}

func executeRestructure(ctx context.Context, own *ownOperations, metadataDir string, opts restructureOpts, targetChange string, allowedChanges []string, pendingBefore, tipBefore string) error {
	repo := own.repo
	var newChanges []string
	conflictsBefore, err := conflictedChanges(ctx, repo)
	if err != nil {
		return err
	}

	switch opts.op {
	case "split":
		if len(opts.paths) == 0 {
			return fmt.Errorf("split requires --path")
		}
		childrenBefore, _ := childrenChanges(ctx, repo, targetChange)
		if err := own.run(ctx, []string{"split", "-r", targetChange}, append([]string{"-m", opts.message, "--"}, vcs.JJPrefixPatterns(opts.paths)...)...); err != nil {
			return err
		}
		childrenAfter, _ := childrenChanges(ctx, repo, targetChange)
		remainder := setDifferenceSorted(childrenBefore, childrenAfter)
		if len(remainder) != 1 {
			return fmt.Errorf("could not identify the remainder commit")
		}
		if opts.message2 != "" {
			if err := own.run(ctx, []string{"describe", "-r", remainder[0]}, "-m", opts.message2); err != nil {
				return err
			}
		}
		newChanges = append(newChanges, remainder[0])

	case "describe":
		if err := own.run(ctx, []string{"describe", "-r", targetChange}, "-m", opts.message); err != nil {
			return err
		}

	case "squash":
		if opts.into == "" {
			return fmt.Errorf("squash requires --into")
		}
		destChange := resolveChange(ctx, repo, opts.into)
		if destChange == "" {
			return fmt.Errorf("--into does not resolve to exactly one commit: %s", opts.into)
		}
		if !isAllowedRestructure(destChange, allowedChanges) {
			return fmt.Errorf("%s is not an agent session-authored commit", opts.into)
		}
		if destChange == targetChange {
			return fmt.Errorf("squash source and destination are the same commit")
		}
		if err := own.run(ctx, []string{"squash", "--from", targetChange, "--into", destChange}, "-m", opts.message); err != nil {
			return err
		}
	}

	conflictsAfter, err := conflictedChanges(ctx, repo)
	if err != nil {
		return err
	}
	if conflicts := setDifferenceSorted(conflictsBefore, conflictsAfter); len(conflicts) != 0 {
		return fmt.Errorf("the operation produced conflicts in %s", strings.Join(conflicts, ", "))
	}
	pendingAfter := sortedDiffNames(ctx, repo)
	if pendingBefore != pendingAfter {
		return fmt.Errorf("pending working-copy paths changed")
	}
	changed, err := jjDiffRange(ctx, repo, tipBefore, "@")
	if err != nil {
		return err
	}
	if changed != "" {
		return fmt.Errorf("the working-copy tree changed")
	}

	newRevision := jjParentTip(ctx, repo)
	targetCommit := resolveCommitID(ctx, repo, targetChange)
	if targetCommit == "" {
		targetCommit = "abandoned"
	}

	operations, _ := own.list(ctx)
	now := time.Now().UTC().Format("2006-01-02T15:04:05Z")
	receipt := fmt.Sprintf(
		`{"operation":"restructure","op":"%s","changeId":"%s","commit":"%s","newChangeIds":%s,"revision":"%s","fromOperation":"%s","operations":%s,"vcs":"jj","noPush":true,"at":"%s","status":"restructured"}`,
		opts.op, targetChange, targetCommit, jsonList(newChanges), newRevision, own.before, jsonList(operations), now,
	)

	receiptDir := filepath.Join(metadataDir, "substrate")
	_ = os.MkdirAll(receiptDir, 0755)
	receiptPath := filepath.Join(receiptDir, "restructure-receipt.json")
	if err := xshell.WriteFileAtomicPreservingMode(receiptPath, []byte(receipt+"\n"), 0600); err != nil {
		return fmt.Errorf("restructure incomplete: receipt write failed")
	}

	if opts.session != "" {
		stateDir := lifecycle.StateDir(metadataDir, repo.Root)
		_ = updateSessionAfterRestructure(stateDir, repo, opts.session, newRevision, newChanges)
	}

	return nil
}

func jsonList(values []string) string {
	if len(values) == 0 {
		return "[]"
	}
	data, _ := json.Marshal(values)
	return string(data)
}

func resolveChange(ctx context.Context, repo *vcs.Repo, rev string) string {
	res, err := xshell.RunIn(ctx, repo.Root, "jj", "log", "-r", rev, "--no-graph", "-T", "change_id ++ \"\\n\"")
	if err != nil || res.Code != 0 {
		return ""
	}
	lines := splitNonEmpty(string(res.Stdout))
	if len(lines) != 1 {
		return ""
	}
	return lines[0]
}

func isAllowedRestructure(change string, allowed []string) bool {
	for _, a := range allowed {
		if a == change {
			return true
		}
	}
	return false
}

func childrenChanges(ctx context.Context, repo *vcs.Repo, change string) ([]string, error) {
	res, err := xshell.RunInC(ctx, repo.Root, "jj", "log", "-r", "children("+change+")", "--no-graph", "-T", "change_id ++ \"\\n\"")
	if err = xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("restructure: children: %w", err)
	}
	return splitNonEmpty(string(res.Stdout)), nil
}

func sortedDiffNames(ctx context.Context, repo *vcs.Repo) string {
	res, err := xshell.RunInC(ctx, repo.Root, "jj", "diff", "--name-only")
	if err != nil || res.Code != 0 {
		return ""
	}
	return strings.TrimSpace(string(res.Stdout))
}

func jjTip(ctx context.Context, repo *vcs.Repo) string {
	res, err := xshell.RunIn(ctx, repo.Root, "jj", "log", "-r", "@", "--no-graph", "-T", "commit_id")
	if err != nil || res.Code != 0 {
		return ""
	}
	return strings.TrimSpace(string(res.Stdout))
}

func jjParentTip(ctx context.Context, repo *vcs.Repo) string {
	res, err := xshell.RunIn(ctx, repo.Root, "jj", "log", "-r", "@-", "--no-graph", "-T", "commit_id")
	if err != nil || res.Code != 0 {
		return ""
	}
	return strings.TrimSpace(string(res.Stdout))
}

func jjOpID(ctx context.Context, repo *vcs.Repo, flags ...string) string {
	res, err := xshell.RunIn(ctx, repo.Root, "jj", append(flags, "op", "log", "-n", "1", "--no-graph", "-T", "id.short(64)")...)
	if err != nil || res.Code != 0 {
		return ""
	}
	return strings.TrimSpace(string(res.Stdout))
}

func conflictedChanges(ctx context.Context, repo *vcs.Repo) ([]string, error) {
	res, err := xshell.RunInC(ctx, repo.Root, "jj", "log", "-r", "conflicts()", "--no-graph", "-T", "change_id.short() ++ \"\\n\"")
	if err = xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("restructure: conflicts: %w", err)
	}
	return splitNonEmpty(string(res.Stdout)), nil
}

func jjDiffRange(ctx context.Context, repo *vcs.Repo, from, to string) (string, error) {
	res, err := xshell.RunIn(ctx, repo.Root, "jj", "diff", "--from", from, "--to", to, "--name-only")
	if err = xshell.Check(res, err); err != nil {
		return "", fmt.Errorf("restructure: diff range: %w", err)
	}
	return strings.TrimSpace(string(res.Stdout)), nil
}

func resolveCommitID(ctx context.Context, repo *vcs.Repo, change string) string {
	res, err := xshell.RunIn(ctx, repo.Root, "jj", "log", "-r", change, "--no-graph", "-T", "commit_id")
	if err != nil || res.Code != 0 {
		return ""
	}
	return strings.TrimSpace(string(res.Stdout))
}

func setDifferenceSorted(a, b []string) []string {
	set := make(map[string]bool, len(a))
	for _, s := range a {
		set[s] = true
	}
	var out []string
	for _, s := range b {
		if !set[s] {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func splitNonEmpty(raw string) []string {
	var out []string
	for _, l := range strings.Split(raw, "\n") {
		l = strings.TrimSpace(l)
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

func readSessionChanges(stateDir, session string) []string {
	data, err := os.ReadFile(filepath.Join(stateDir, session+".json"))
	if err != nil {
		return nil
	}
	var state struct {
		SessionChanges []string `json:"sessionChanges"`
	}
	_ = json.Unmarshal(data, &state)
	return state.SessionChanges
}

func updateSessionAfterRestructure(stateDir string, repo *vcs.Repo, session, newRevision string, newChangeIDs []string) error {
	statePath := filepath.Join(stateDir, session+".json")
	data, err := os.ReadFile(statePath)
	if err != nil {
		return fmt.Errorf("restructure: read state: %w", err)
	}
	var state map[string]interface{}
	if err := json.Unmarshal(data, &state); err != nil {
		return fmt.Errorf("restructure: unmarshal state: %w", err)
	}
	state["completedCommit"] = newRevision
	v1 := kitver.Major(repo.Root) >= 1
	for _, key := range []string{"observed", "initial"} {
		snap, ok := state[key].(map[string]interface{})
		if !ok {
			continue
		}
		snap["revision"] = newRevision
		if v1 {
			entries := canonjson.NewObject()
			paths, _ := snap["entries"].(map[string]interface{})
			for path, value := range paths {
				entries.Set(path, value)
			}
			stamp, err := lifecycle.SnapshotFingerprint(newRevision, entries)
			if err != nil {
				return fmt.Errorf("restructure: fingerprint %s: %w", key, err)
			}
			snap["fingerprint"] = stamp
		}
	}
	existing := make(map[string]bool)
	if sc, ok := state["sessionChanges"].([]interface{}); ok {
		for _, c := range sc {
			if s, ok := c.(string); ok {
				existing[s] = true
			}
		}
	}
	for _, c := range newChangeIDs {
		existing[c] = true
	}
	var merged []string
	for c := range existing {
		merged = append(merged, c)
	}
	sort.Strings(merged)
	state["sessionChanges"] = merged
	newData, _ := json.Marshal(state)
	newData = append(newData, '\n')
	if err := xshell.WriteFileAtomicPreservingMode(statePath, newData, 0600); err != nil {
		return fmt.Errorf("restructure: write state: %w", err)
	}
	return nil
}

func readReceipt(metadataDir string) string {
	path := filepath.Join(metadataDir, "substrate", "restructure-receipt.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return "{}"
	}
	return strings.TrimSpace(string(data))
}
