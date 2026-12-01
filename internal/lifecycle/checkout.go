package lifecycle

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
)

func StateDir(metadataDir, repoRoot string) string {
	dir := filepath.Join(metadataDir, "substrate", "agent-sessions")
	root := canonicalPath(repoRoot)
	if canonicalPath(filepath.Dir(metadataDir)) == root {
		return dir
	}
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(dir, hex.EncodeToString(sum[:8]))
}

func canonicalPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}
