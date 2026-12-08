package hook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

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
)

type scanCall struct {
	session  string
	tool     string
	command  string
	filePath string
	cwd      string
}

func parseScanCall(payload []byte) *scanCall {
	v, failed := decodePayload(payload)
	if failed {
		return nil
	}
	tool, _ := jqAlt(v, "tool_name")
	if tool == "" {
		return nil
	}
	call := &scanCall{tool: strings.ToLower(tool)}
	call.session, _ = jqAlt(v, "session_id")
	call.command, _ = jqAlt(v, "tool_input.command")
	call.filePath, _ = jqAlt(v, "tool_input.file_path", "tool_input.notebook_path", "tool_input.path")
	sessionCwd, _ := jqAlt(v, "cwd")
	toolCwd, _ := jqAlt(v, "tool_input.cwd")
	call.cwd = policy.EffectiveCwd(sessionCwd, toolCwd)
	return call
}

func scanKitMajor(ctx context.Context, repo *vcs.Repo, root string, changes []vcs.Change) int {
	major := kitver.Major(root)
	for _, c := range changes {
		if c.Path != kitVersionPath {
			continue
		}
		if base, ok := repo.BaseContent(ctx, c.Path); ok && kitver.ParseMajor(base) > major {
			major = kitver.ParseMajor(base)
		}
	}
	return major
}

func deletedProtected(kind vcs.Kind, cfg *config.Config, changes []vcs.Change) string {
	var report strings.Builder
	for _, c := range changes {
		if isDeleteStatus(kind, c.Status) && cfg.Protects(c.Path) {
			fmt.Fprintf(&report, "protected path deleted outside the write hook: %s. Restore it.\n", c.Path)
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
	kit  bool
	ask  bool
	path string
}

func approvalFor(call *scanCall, cfg *config.Config, root string) scanApproval {
	switch call.tool {
	case "write", "edit", "multiedit", "notebookedit":
		target := call.filePath
		if !filepath.IsAbs(target) && call.cwd != "" {
			target = filepath.Join(call.cwd, target)
		}
		if rel, err := filepath.Rel(root, target); err == nil {
			return scanApproval{path: rel}
		}
	case "substrate_checkpoint", "substrate_update", "substrate_restructure":
		return scanApproval{kit: true, ask: true}
	case "bash":
		if policy.SanctionedSubstrateCommand(call.command, cfg, root, call.cwd) {
			return scanApproval{kit: true, ask: true}
		}
		in := policy.Input{Command: call.command, RepoRoot: root, Cwd: call.cwd, SessionID: call.session, HookEvent: "PreToolUse"}
		if policy.ProtectCommand(in, cfg, true, false).Level == policy.LevelAsk {
			return scanApproval{ask: true}
		}
	}
	return scanApproval{}
}

func (a scanApproval) covers(path string, level policy.Level) bool {
	if level == policy.LevelBlock {
		return a.kit
	}
	return a.ask || a.path == path
}

func governedReport(ctx context.Context, root string, repo *vcs.Repo, cfg *config.Config, call *scanCall, changes []vcs.Change) string {
	if call == nil || call.session == "" {
		return ""
	}
	metadataDir, err := repo.MetadataDir(ctx)
	if err != nil {
		return ""
	}
	level := func(path string) policy.Level { return policy.CheckpointDecision(path, cfg).Level }
	governed := func(path string) bool { return level(path) == policy.LevelBlock || level(path) == policy.LevelAsk }

	statePath := governedStatePath(metadataDir, root)
	state := loadGovernedState(statePath)
	before, _ := json.Marshal(state)
	state.adoptSession(call.session, lifecycle.InitialEntries(metadataDir, root, call.session), governed)

	approval := scanApproval{}
	approvalKnown := false
	pending := map[string]bool{}
	var lines []string
	for _, c := range changes {
		pathLevel := level(c.Path)
		if pathLevel != policy.LevelBlock && pathLevel != policy.LevelAsk {
			continue
		}
		pending[c.Path] = true
		current := deletedPathState
		if !isDeleteStatus(repo.Kind, c.Status) {
			current = lifecycle.PathState(root, c.Path)
		}
		if state.Accepted[c.Path] == current {
			continue
		}
		if !approvalKnown {
			approval, approvalKnown = approvalFor(call, cfg, root), true
		}
		if approval.covers(c.Path, pathLevel) {
			state.Accepted[c.Path] = current
			delete(state.Flagged, c.Path)
			continue
		}
		delete(state.Accepted, c.Path)
		state.Flagged[c.Path] = current
		if pathLevel == policy.LevelBlock {
			lines = append(lines, fmt.Sprintf("governed path changed outside the Substrate workflow: %s. Restore it; if this session did not change it, tell the user.\n", c.Path))
		} else {
			lines = append(lines, fmt.Sprintf("%s needs the user's approval and changed without it. Restore it or hand the change to the user.\n", c.Path))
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
