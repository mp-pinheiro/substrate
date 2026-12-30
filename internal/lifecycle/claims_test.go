package lifecycle

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/canonjson"
	"github.com/mp-pinheiro/substrate/internal/config"
)

func observeTool(state *canonjson.Object, event, id string, current *Snapshot) {
	phase := toolPhase{event: event, id: id}
	updateClaims(state, nil, closeToolWindow(state, phase, current), nil, current)
	openToolWindow(state, phase, current)
}

func TestToolWindowClaimsOnlyChangesInsideIt(t *testing.T) {
	state := canonjson.NewObject().Set("ownedPaths", stringsToValues([]string{"mine.sh", "theirs.sh"}))
	observeTool(state, "PreToolUse", "t1", snapshotFixture("rev", "fp1", "", map[string]string{"theirs.sh": "file:b1"}))
	observeTool(state, "PostToolUse", "t1", snapshotFixture("rev", "fp2", "", map[string]string{"mine.sh": "file:a1", "theirs.sh": "file:b1"}))
	if got := objStringArray(state, "claimedPaths"); !stringSliceEqual(got, []string{"mine.sh"}) {
		t.Fatalf("claimedPaths = %v, want [mine.sh]: theirs.sh changed before the tool started", got)
	}
	if _, open := state.Get("toolWindows"); open {
		t.Fatal("the finished tool's window stayed in the ledger")
	}
}

func TestParallelToolWindowsStayApart(t *testing.T) {
	state := canonjson.NewObject().Set("ownedPaths", stringsToValues([]string{"a.sh", "b.sh"}))
	empty := snapshotFixture("rev", "fp0", "", nil)
	observeTool(state, "PreToolUse", "t1", empty)
	observeTool(state, "PreToolUse", "t2", empty)
	observeTool(state, "PostToolUse", "t1", snapshotFixture("rev", "fp1", "", map[string]string{"a.sh": "file:a"}))
	if got := objStringArray(state, "claimedPaths"); !stringSliceEqual(got, []string{"a.sh"}) {
		t.Fatalf("claimedPaths after t1 = %v, want [a.sh]", got)
	}
	observeTool(state, "PostToolUse", "t2", snapshotFixture("rev", "fp2", "", map[string]string{"a.sh": "file:a", "b.sh": "file:b"}))
	if got := objStringArray(state, "claimedPaths"); !stringSliceEqual(got, []string{"a.sh", "b.sh"}) {
		t.Fatalf("claimedPaths after t2 = %v, want [a.sh b.sh]: closing t1 dropped the t2 window", got)
	}
}

func TestForeignClaimsCountOnlyCurrentClaimsFromThisCheckout(t *testing.T) {
	dir := t.TempDir()
	e := &Engine{paths: config.Paths{RepoRoot: "/repo"}, stateDir: dir}
	write := func(session, root string, claimed []string, seen map[string]string) {
		t.Helper()
		doc := canonjson.NewObject().
			Set("session", session).
			Set("repoRoot", root).
			Set("observed", canonjson.NewObject().Set("entries", entriesObj(seen))).
			Set("claimedPaths", stringsToValues(claimed))
		if err := e.writeLedger(filepath.Join(dir, session+".json"), doc); err != nil {
			t.Fatal(err)
		}
	}
	write("me", "/repo", []string{"mine.sh"}, map[string]string{"mine.sh": "file:m"})
	write("other", "/repo", []string{"theirs.sh", "rewritten.sh"}, map[string]string{"theirs.sh": "file:t", "rewritten.sh": "file:old"})
	write("other-worktree", "/elsewhere", []string{"mine.sh"}, map[string]string{"mine.sh": "file:m"})
	current := snapshotFixture("rev", "fp", "", map[string]string{"mine.sh": "file:m", "theirs.sh": "file:t", "rewritten.sh": "file:new"})
	if got := e.foreignClaims("me", current); !stringSliceEqual(got, []string{"theirs.sh"}) {
		t.Fatalf("foreignClaims = %v, want [theirs.sh]", got)
	}
}

func TestStateDirKeepsLinkedCheckoutsApart(t *testing.T) {
	main := t.TempDir()
	linked := t.TempDir()
	meta := filepath.Join(main, ".git")
	shared := filepath.Join(meta, "substrate", "agent-sessions")
	if got := StateDir(meta, main); got != shared {
		t.Fatalf("main checkout state dir = %s, want %s", got, shared)
	}
	own := StateDir(meta, linked)
	if own == shared || filepath.Dir(own) != shared {
		t.Fatalf("linked checkout state dir = %s, want its own subdirectory of %s", own, shared)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(linked, alias); err != nil {
		t.Fatal(err)
	}
	if got := StateDir(meta, alias); got != own {
		t.Fatalf("a symlinked path to the linked checkout got %s, want %s", got, own)
	}
}
