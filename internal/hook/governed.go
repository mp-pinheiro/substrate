package hook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/canonjson"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/lifecycle"
	"github.com/mp-pinheiro/substrate/internal/policy"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

const (
	kitVersionPath   = ".substrate/VERSION"
	maxSeenSessions  = 64
	deletedPathState = "deleted"
	protectedChange  = "Protected path %s %s. If you made the change, ask the user to undo it. Otherwise leave it alone and tell the user.\n"
)

type scanCall struct {
	session      string
	tool         string
	command      string
	filePath     string
	paths        []string
	cwd          string
	failed       bool
	failureEvent bool
}

func parseScanCall(payload hookPayload) *scanCall {
	if payload.malformed {
		return nil
	}
	v := payload.value
	tool, _ := jqAlt(v, "tool_name")
	event, _ := jqAlt(v, "hook_event_name")
	if tool == "" && event != "PostToolUse" && event != "PostToolUseFailure" {
		return nil
	}
	call := &scanCall{tool: strings.ToLower(tool)}
	failedTool, _ := jqAlt(v, "tool_failed")
	call.failureEvent = event == "PostToolUseFailure"
	call.failed = call.failureEvent || failedTool == "true"
	call.session, _ = jqAlt(v, "session_id")
	call.command, _ = jqAlt(v, "tool_input.command")
	call.filePath, _ = jqAlt(v, "tool_input.file_path", "tool_input.notebook_path", "tool_input.path")
	if obj, ok := v.(*canonjson.Object); ok {
		if input, ok := obj.Get("tool_input"); ok {
			if fields, ok := input.(*canonjson.Object); ok {
				value, _ := fields.Get("paths")
				if paths, ok := value.([]canonjson.Value); ok {
					for _, path := range paths {
						if path, ok := path.(string); ok && filepath.IsAbs(path) {
							call.paths = append(call.paths, path)
						}
					}
				}
			}
		}
	}
	sessionCwd, _ := jqAlt(v, "cwd")
	toolCwd, _ := jqAlt(v, "tool_input.cwd")
	call.cwd = policy.EffectiveCwd(sessionCwd, toolCwd)
	return call
}

func scanChanges(ctx context.Context, repo *vcs.Repo, root string) ([]vcs.Change, int, error) {
	major := kitver.Major(root)
	if major < 1 {
		changes, err := repo.ChangedSummary(ctx)
		if err != nil {
			return nil, major, fmt.Errorf("read changed paths: %w", err)
		}
		for _, c := range changes {
			if c.Path == kitVersionPath {
				if base, ok := repo.BaseContent(ctx, c.Path, ""); ok {
					major = kitver.ParseMajor(base)
				}
				break
			}
		}
		if major < 1 {
			return changes, major, nil
		}
	}
	changes, err := repo.LiteralChanges(ctx)
	if err != nil {
		return nil, major, fmt.Errorf("read governed paths: %w", err)
	}
	return changes, major, nil
}

func deletedProtected(root string, kind vcs.Kind, cfg *config.Config, changes []vcs.Change) string {
	var report strings.Builder
	for _, c := range changes {
		if isDeleteStatus(kind, c.Status) && cfg.Protects(c.Path) {
			if _, err := os.Lstat(filepath.Join(root, c.Path)); !os.IsNotExist(err) {
				continue
			}
			fmt.Fprintf(&report, protectedChange, c.Path, "was deleted")
		}
	}
	return report.String()
}

type governedState struct {
	Accepted map[string]string `json:"accepted"`
	Flagged  map[string]string `json:"flagged"`
	Sessions []string          `json:"sessions"`
}

func governedStatePath(metadataDir, root string) string {
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(metadataDir, "substrate", "governed-scan-"+hex.EncodeToString(sum[:8])+".json")
}

func loadGovernedState(path string) *governedState {
	state := &governedState{}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, state)
	}
	if state.Accepted == nil {
		state.Accepted = map[string]string{}
	}
	if state.Flagged == nil {
		state.Flagged = map[string]string{}
	}
	return state
}

func (s *governedState) adoptSession(session string, initial map[string]string, governed func(string) bool) {
	for _, seen := range s.Sessions {
		if seen == session {
			return
		}
	}
	s.Sessions = append(s.Sessions, session)
	if len(s.Sessions) > maxSeenSessions {
		s.Sessions = s.Sessions[len(s.Sessions)-maxSeenSessions:]
	}
	for path, state := range initial {
		if governed(path) && s.Flagged[path] != state {
			s.Accepted[path] = state
		}
	}
}

type scanApproval struct {
	paths []string
	kit   bool
	ask   bool
	path  string
}

func (call *scanCall) isEditTool() bool {
	switch call.tool {
	case "write", "edit", "multiedit", "notebookedit", "apply_patch":
		return true
	}
	return false
}

func (call *scanCall) editApproval(root string) scanApproval {
	target := call.filePath
	if !filepath.IsAbs(target) {
		target = policy.OMPLocalOperand(target, true)
	}
	target = policy.ResolveOMPWritePath(call.cwd, target)
	approval := scanApproval{path: relativeEditPath(root, target)}
	for _, path := range call.paths {
		if rel := relativeEditPath(root, path); rel != "" && rel != approval.path {
			approval.paths = append(approval.paths, rel)
		}
	}
	return approval
}

func approvalFor(call *scanCall, cfg *config.Config, root string) scanApproval {
	if call.failed && call.tool != "bash" {
		return scanApproval{}
	}
	if call.isEditTool() {
		return call.editApproval(root)
	}
	switch call.tool {
	case "substrate_checkpoint", "substrate_update", "substrate_restructure":
		return scanApproval{kit: true, ask: true}
	case "bash":
		if !call.failed && policy.SanctionedSubstrateCommand(call.command, cfg, root, call.cwd) {
			return scanApproval{kit: true, ask: true}
		}
		in := policy.Input{Command: call.command, RepoRoot: root, Cwd: call.cwd, SessionID: call.session, HookEvent: "PreToolUse"}
		if policy.ProtectCommand(in, cfg, true, false).Level == policy.LevelAsk {
			return scanApproval{ask: true}
		}
	}
	return scanApproval{}
}

func relativeEditPath(root, path string) string {
	rel, err := filepath.Rel(root, policy.WriteTargetPath(root, path))
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return ""
	}
	return rel
}

func (a scanApproval) covers(path string, level policy.Level) bool {
	if level == policy.LevelBlock {
		return a.kit
	}
	return a.ask || a.path == path || slices.Contains(a.paths, path)
}

type scanTarget struct {
	level       policy.Level
	contract    *config.Contract
	regenerated bool
	protected   bool
}

func targetFor(path string, cfg *config.Config, regen policy.Regeneration) scanTarget {
	if cfg.Protects(path) {
		return scanTarget{level: policy.LevelBlock, protected: true}
	}
	t := scanTarget{level: policy.CheckpointDecision(path, cfg, 1).Level}
	if t.level == policy.LevelBlock {
		return t
	}
	for i := range cfg.Contracts {
		contract := &cfg.Contracts[i]
		if contract.MatchOutput(false, path) != "" {
			if t.contract == nil {
				t.level, t.contract = policy.LevelBlock, contract
			}
			if regen.Matches(contract.Regen) {
				t.regenerated = true
				break
			}
		}
	}
	return t
}

func (t scanTarget) governed() bool {
	return t.level == policy.LevelBlock || t.level == policy.LevelAsk
}

func governedReport(ctx context.Context, root string, repo *vcs.Repo, cfg *config.Config, call *scanCall, changes []vcs.Change) string {
	if call == nil {
		return ""
	}
	metadataDir, err := repo.MetadataDir(ctx)
	if err != nil {
		return fmt.Sprintf("governed scan: cannot locate repository metadata: %v\n", err)
	}
	var regen policy.Regeneration
	if len(cfg.Contracts) != 0 && call.tool == "bash" && !call.failed {
		regen = policy.BashRegeneration(call.command, call.cwd, root)
	}

	statePath := governedStatePath(metadataDir, root)
	state := loadGovernedState(statePath)
	before, _ := json.Marshal(state)
	if call.session != "" {
		state.adoptSession(call.session, lifecycle.InitialEntries(metadataDir, root, call.session), func(path string) bool {
			return targetFor(path, cfg, regen).governed()
		})
	}

	approval := scanApproval{}
	approvalKnown := false
	pending := map[string]bool{}
	var lines []string
	for _, c := range changes {
		target := targetFor(c.Path, cfg, regen)
		if !target.governed() {
			continue
		}
		pending[c.Path] = true
		if call.session == "" && target.contract == nil {
			continue
		}
		current := lifecycle.PathState(root, c.Path)
		if state.Accepted[c.Path] == current {
			delete(state.Flagged, c.Path)
			continue
		}
		approved := target.regenerated
		if target.contract == nil && !target.protected {
			if !approvalKnown {
				approval, approvalKnown = approvalFor(call, cfg, root), true
			}
			approved = approval.covers(c.Path, target.level)
		}
		if approved {
			state.Accepted[c.Path] = current
			delete(state.Flagged, c.Path)
			continue
		}
		state.Flagged[c.Path] = current
		if target.protected {
			action := "changed"
			if current == deletedPathState {
				action = "was deleted"
			}
			lines = append(lines, fmt.Sprintf(protectedChange, c.Path, action))
			continue
		}
		delete(state.Accepted, c.Path)
		if target.contract != nil {
			action := "changed"
			if current == deletedPathState {
				action = "deleted"
			}
			lines = append(lines, fmt.Sprintf("contract output %s outside its declared regeneration: %s. Run this command from the repository root:\n%s\n", action, c.Path, strings.TrimSpace(target.contract.Regen)))
		} else if target.level == policy.LevelBlock {
			lines = append(lines, fmt.Sprintf("governed path changed outside the Substrate workflow: %s. Ask the user to restore it.\n", c.Path))
		} else {
			lines = append(lines, fmt.Sprintf("%s changed, and no approval was recorded. Ask the user to review the change.\n", c.Path))
		}
	}
	for path := range state.Accepted {
		if !pending[path] {
			delete(state.Accepted, path)
		}
	}
	for path := range state.Flagged {
		if !pending[path] {
			delete(state.Flagged, path)
		}
	}
	if after, err := json.Marshal(state); err == nil && string(after) != string(before) {
		if os.MkdirAll(filepath.Dir(statePath), 0o755) == nil {
			_ = xshell.WriteFileAtomic(statePath, append(after, '\n'), 0o600)
		}
	}
	sort.Strings(lines)
	return strings.Join(lines, "")
}
