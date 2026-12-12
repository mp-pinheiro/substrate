package receipt

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/checkout"
)

func writeKitVersion(t *testing.T, root, version string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, ".substrate"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".substrate", "VERSION"), []byte(version+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPathKeepsSecondaryCheckoutReceiptsApart(t *testing.T) {
	ctx := context.Background()
	main := initGitFixture(t)
	runGit(t, main, "add", "-A")
	runGit(t, main, "commit", "-qm", "seed")
	worktree := filepath.Join(t.TempDir(), "feature")
	runGit(t, main, "worktree", "add", "-q", "-b", "feature", worktree)
	common := filepath.Join(main, ".git")
	shared := filepath.Join(common, "substrate", "gate-receipt.json")
	for _, tc := range []struct {
		version, root, want string
	}{
		{"1.0.0", main, shared},
		{"1.0.0", worktree, filepath.Join(checkout.Dir(common, worktree), "gate-receipt.json")},
		{"0.4.7", worktree, shared},
	} {
		writeKitVersion(t, tc.root, tc.version)
		got, err := Path(ctx, tc.root)
		if err != nil {
			t.Fatalf("Path(%s) on %s: %v", tc.root, tc.version, err)
		}
		if checkout.Canonical(got) != checkout.Canonical(tc.want) {
			t.Errorf("Path(%s) on %s = %s, want %s", tc.root, tc.version, got, tc.want)
		}
	}
}
