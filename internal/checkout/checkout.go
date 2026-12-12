package checkout

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
)

func Canonical(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

func Key(root string) string {
	sum := sha256.Sum256([]byte(Canonical(root)))
	return hex.EncodeToString(sum[:8])
}

func OwnsMetadata(metadataDir, root string) bool {
	return Canonical(filepath.Dir(metadataDir)) == Canonical(root)
}

func Dir(metadataDir, root string) string {
	return filepath.Join(metadataDir, "substrate", "checkouts", Key(root))
}
