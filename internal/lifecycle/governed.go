package lifecycle

import (
	"path/filepath"

	"github.com/mp-pinheiro/substrate/internal/kitver"
)

func PathState(repoRoot, path string) string {
	return classifyPath(repoRoot, path, kitver.Major(repoRoot) >= 1)
}

func InitialEntries(metadataDir, repoRoot, session string) map[string]string {
	if !validSessionID(session) {
		return nil
	}
	state, err := readLedger(filepath.Join(StateDir(metadataDir, repoRoot), session+".json"))
	if err != nil {
		return nil
	}
	entries := objObject(objObject(state, "initial"), "entries")
	if entries == nil {
		return nil
	}
	out := make(map[string]string, len(entries.Keys()))
	for _, key := range entries.Keys() {
		if value, ok := entries.Get(key); ok {
			if text, ok := value.(string); ok {
				out[key] = text
			}
		}
	}
	return out
}
