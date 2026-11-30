package lifecycle

import (
	"os"
	"path/filepath"
	"syscall"

	"github.com/mp-pinheiro/substrate/internal/canonjson"
)

const maxToolWindows = 64

func applyToolPhase(state *canonjson.Object, event, toolUseID string, current *Snapshot) {
	var windows []canonjson.Value
	var opened *canonjson.Object
	if list, ok := state.Get("toolWindows"); ok {
		items, _ := list.([]canonjson.Value)
		for _, item := range items {
			window, ok := item.(*canonjson.Object)
			if !ok {
				continue
			}
			if toolUseID != "" && objString(window, "id") == toolUseID {
				opened = window
				continue
			}
			windows = append(windows, window)
		}
	}
	claimed := objStringArray(state, "claimedPaths")
	switch {
	case event == "PreToolUse" && toolUseID != "":
		windows = append(windows, canonjson.NewObject().Set("id", toolUseID).Set("entries", current.Entries))
		if len(windows) > maxToolWindows {
			windows = windows[len(windows)-maxToolWindows:]
		}
	case event == "PostToolUse" && opened != nil:
		claimed = append(claimed, computeChanged(objObject(opened, "entries"), current.Entries)...)
	}
	claimed = intersectPreserveOrder(sortedUnique(claimed), objStringArray(state, "ownedPaths"))
	setOptionalList(state, "toolWindows", windows)
	setOptionalList(state, "claimedPaths", stringsToValues(claimed))
}

func setOptionalList(state *canonjson.Object, key string, values []canonjson.Value) {
	if len(values) == 0 {
		state.Delete(key)
		return
	}
	state.Set(key, values)
}

func (e *Engine) foreignClaims(session string, current *Snapshot) []string {
	own := e.statePath(session)
	ledgers, _ := filepath.Glob(filepath.Join(e.stateDir, "*.json"))
	var contested []string
	for _, path := range ledgers {
		if path == own {
			continue
		}
		other, err := readLedger(path)
		if err != nil || objString(other, "repoRoot") != e.paths.RepoRoot {
			continue
		}
		seen := objObject(objObject(other, "observed"), "entries")
		if seen == nil {
			continue
		}
		for _, claimed := range objStringArray(other, "claimedPaths") {
			now, dirty := current.Entries.Get(claimed)
			then, observed := seen.Get(claimed)
			if dirty && observed && then == now {
				contested = append(contested, claimed)
			}
		}
	}
	return sortedUnique(contested)
}

func lockLedger(statePath string) func() {
	dir, err := os.Open(filepath.Dir(statePath))
	if err != nil {
		return func() {}
	}
	if syscall.Flock(int(dir.Fd()), syscall.LOCK_EX) != nil {
		_ = dir.Close()
		return func() {}
	}
	return func() { _ = dir.Close() }
}

func neverBlockTool(payload []byte, res Result) Result {
	if event, _ := toolPhaseFromPayload(payload); event == "PreToolUse" && res.Code != 0 {
		return Result{Code: 0}
	}
	return res
}
