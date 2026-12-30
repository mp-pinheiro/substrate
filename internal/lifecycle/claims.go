package lifecycle

import (
	"os"
	"path/filepath"
	"syscall"

	"github.com/mp-pinheiro/substrate/internal/canonjson"
	"github.com/mp-pinheiro/substrate/internal/checkout"
)

const maxToolWindows = 64

func closeToolWindow(state *canonjson.Object, phase toolPhase, current *Snapshot) []string {
	list, ok := state.Get("toolWindows")
	if !ok || phase.id == "" {
		return nil
	}
	items, _ := list.([]canonjson.Value)
	var windows []canonjson.Value
	var during []string
	for _, item := range items {
		window, ok := item.(*canonjson.Object)
		if !ok {
			continue
		}
		if objString(window, "id") != phase.id {
			windows = append(windows, window)
			continue
		}
		if phase.event == "PostToolUse" {
			during = computeChanged(objObject(window, "entries"), current.Entries)
		}
	}
	setOptionalList(state, "toolWindows", windows)
	return during
}

func openToolWindow(state *canonjson.Object, phase toolPhase, current *Snapshot) {
	if phase.event != "PreToolUse" || phase.id == "" {
		return
	}
	list, _ := state.Get("toolWindows")
	windows, _ := list.([]canonjson.Value)
	windows = append(windows, canonjson.NewObject().Set("id", phase.id).Set("entries", current.Entries))
	if len(windows) > maxToolWindows {
		windows = windows[len(windows)-maxToolWindows:]
	}
	state.Set("toolWindows", windows)
}

func updateClaims(state *canonjson.Object, changed, during, files []string, current *Snapshot) {
	lapsed := subtractPreserveOrder(changed, during)
	held := subtractPreserveOrder(intersectPreserveOrder(objStringArray(state, "claimedPaths"), current.Entries.Keys()), lapsed)
	fresh := intersectPreserveOrder(during, objStringArray(state, "ownedPaths"))
	unchanged := subtractPreserveOrder(held, changed)
	edited := append(intersectPreserveOrder(objStringArray(state, "editedPaths"), unchanged), intersectPreserveOrder(files, fresh)...)
	setOptionalList(state, "claimedPaths", stringsToValues(sortedUnique(append(held, fresh...))))
	setOptionalList(state, "editedPaths", stringsToValues(sortedUnique(edited)))
}

func (e *Engine) editedFiles(phase toolPhase) []string {
	if len(phase.files) == 0 {
		return nil
	}
	root := checkout.Canonical(e.paths.RepoRoot)
	var files []string
	for _, path := range phase.files {
		if !filepath.IsAbs(path) {
			path = filepath.Join(phase.cwd, path)
		}
		if file, err := filepath.Rel(root, checkout.Canonical(path)); err == nil && filepath.IsLocal(file) {
			files = append(files, file)
		}
	}
	return files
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
	var edited []string
	if state, err := readLedger(own); err == nil {
		edited = standingPaths(state, "editedPaths", current)
	}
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
		outranked := subtractPreserveOrder(edited, standingPaths(other, "editedPaths", current))
		contested = append(contested, subtractPreserveOrder(standingPaths(other, "claimedPaths", current), outranked)...)
	}
	return sortedUnique(contested)
}

func standingPaths(state *canonjson.Object, key string, current *Snapshot) []string {
	seen := objObject(objObject(state, "observed"), "entries")
	if seen == nil {
		return nil
	}
	var standing []string
	for _, path := range objStringArray(state, key) {
		now, dirty := current.Entries.Get(path)
		then, observed := seen.Get(path)
		if dirty && observed && then == now {
			standing = append(standing, path)
		}
	}
	return standing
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
	if res.Code != 0 && toolPhaseFromPayload(payload).event == "PreToolUse" {
		return Result{Code: 0}
	}
	return res
}
