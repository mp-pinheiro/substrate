package lifecycle

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/canonjson"
)

func TestSessionCheckouts(t *testing.T) {
	main := t.TempDir()
	meta := filepath.Join(main, ".git")
	child := filepath.Join(main, ".workspaces", "child")
	other := t.TempDir()
	seed := func(dir, root, session string, owned ...string) SessionCheckout {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, session+".json")
		ledger := canonjson.NewObject().Set("repoRoot", root).Set("ownedPaths", stringsToValues(owned))
		if err := (&Engine{}).writeLedger(path, ledger); err != nil {
			t.Fatal(err)
		}
		return SessionCheckout{Root: root, Session: session, StatePath: path, OwnedPaths: owned}
	}
	mainDir, childDir := StateDir(meta, main), StateDir(meta, child)
	mainSession := seed(mainDir, main, "claude-1", "main.txt")
	childSession := seed(childDir, child, "claude-1", "nested/child.txt")
	baseOmp := seed(mainDir, main, "substrate-omp-task-1111111111111111", "main.txt")
	childOmp := seed(childDir, child, "substrate-omp-task-2222222222222222", "child.txt")
	unrelated := seed(StateDir(meta, other), other, "substrate-omp-tasker-3333333333333333", "other.txt")
	seed(filepath.Join(childDir, "blocked"), child, "claude-1", "not-a-ledger.txt")
	seed(filepath.Join(mainDir, "blocked"), main, "claude-1", "not-a-ledger.txt")

	for _, tc := range []struct {
		session string
		want    map[string]SessionCheckout
	}{
		{"claude-1", byLedger(mainSession, childSession)},
		{"substrate-omp-task-", byLedger(baseOmp, childOmp)},
		{"substrate-omp-task-2222222222222222", byLedger(childOmp)},
		{"", byLedger(mainSession, childSession, baseOmp, childOmp, unrelated)},
	} {
		checkouts, err := SessionCheckouts(meta, tc.session)
		if err != nil {
			t.Fatal(err)
		}
		if got := byLedger(checkouts...); len(checkouts) != len(tc.want) || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("SessionCheckouts(%q) = %+v, want %+v", tc.session, checkouts, tc.want)
		}
	}

	if err := os.WriteFile(childSession.StatePath, []byte("not a ledger"), 0o600); err != nil {
		t.Fatal(err)
	}
	checkouts, err := SessionCheckouts(meta, "claude-1")
	if err == nil || !reflect.DeepEqual(checkouts, []SessionCheckout{mainSession}) {
		t.Fatalf("session discovery lost the readable checkout or hid the corrupt ledger: %+v, %v", checkouts, err)
	}
}

func byLedger(checkouts ...SessionCheckout) map[string]SessionCheckout {
	byPath := make(map[string]SessionCheckout, len(checkouts))
	for _, c := range checkouts {
		byPath[c.StatePath] = c
	}
	return byPath
}
