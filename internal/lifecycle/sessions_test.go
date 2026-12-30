package lifecycle

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/vcs"
)

type sharedCheckout struct {
	t          *testing.T
	engine     *Engine
	root, away string
}

func newSharedCheckout(t *testing.T) *sharedCheckout {
	t.Helper()
	noMaintenance, err := exec.LookPath("false")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SUBSTRATE_ENGINE_BIN", noMaintenance)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	c := &sharedCheckout{t: t, root: t.TempDir(), away: t.TempDir()}
	c.git("init", "-q", "-b", "main")
	c.git("config", "user.name", "substrate")
	c.git("config", "user.email", "substrate@localhost")
	c.write(filepath.Join(".substrate", "VERSION"), "1.0.0\n")
	c.commit(".")
	paths, err := config.DiscoverFromSubstrateDir(filepath.Join(c.root, ".substrate"))
	if err != nil {
		t.Fatal(err)
	}
	c.engine = New(paths, &vcs.Repo{Root: c.root, Kind: vcs.KindGit})
	return c
}

func (c *sharedCheckout) git(args ...string) string {
	c.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", c.root}, args...)...).CombinedOutput()
	if err != nil {
		c.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (c *sharedCheckout) commit(paths ...string) string {
	c.t.Helper()
	c.git(append([]string{"add", "--"}, paths...)...)
	c.git("commit", "-q", "-m", "test: commit")
	return c.git("rev-parse", "HEAD")
}

func (c *sharedCheckout) write(name, body string) {
	c.t.Helper()
	path := filepath.Join(c.root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		c.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		c.t.Fatal(err)
	}
}

func (c *sharedCheckout) hook(action string, payload map[string]any) Result {
	c.t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		c.t.Fatal(err)
	}
	return c.engine.Run(context.Background(), []string{action}, body)
}

func (c *sharedCheckout) start(sessions ...string) {
	c.t.Helper()
	for _, session := range sessions {
		if res := c.hook("start", map[string]any{"session_id": session}); res.Code != 0 {
			c.t.Fatalf("start %s: %s", session, res.Stderr)
		}
	}
}

func (c *sharedCheckout) phase(event, session, call, cwd string, input map[string]any) {
	c.t.Helper()
	res := c.hook("observe", map[string]any{
		"session_id": session, "hook_event_name": event, "tool_use_id": call, "cwd": cwd, "tool_input": input,
	})
	if res.Code != 0 {
		c.t.Fatalf("%s %s: %s", event, session, res.Stderr)
	}
}

func (c *sharedCheckout) command(session, cwd string, effect func()) {
	c.t.Helper()
	c.phase("PreToolUse", session, "command", cwd, nil)
	effect()
	c.phase("PostToolUse", session, "command", cwd, nil)
}

func (c *sharedCheckout) edit(session, name, body string) {
	c.t.Helper()
	input := map[string]any{"file_path": filepath.Join(c.root, name)}
	c.phase("PreToolUse", session, "edit", c.root, input)
	c.write(name, body)
	c.phase("PostToolUse", session, "edit", c.root, input)
}

func (c *sharedCheckout) complete(session, commit string, handoff ...string) {
	c.t.Helper()
	if res := c.engine.Complete(context.Background(), session, commit, handoff); res.Code != 0 {
		c.t.Fatalf("complete %s: %s", session, res.Stderr)
	}
}

func (c *sharedCheckout) expect(session string, pending, contested []string) {
	c.t.Helper()
	res := c.engine.Status(context.Background(), session)
	var got struct {
		PendingOwned   []string `json:"pendingOwned"`
		ContestedPaths []string `json:"contestedPaths"`
	}
	if err := json.Unmarshal(res.Stdout, &got); err != nil {
		c.t.Fatalf("status %s: %v\n%s", session, err, res.Stderr)
	}
	if !stringSliceEqual(got.PendingOwned, pending) || !stringSliceEqual(got.ContestedPaths, contested) {
		c.t.Errorf("%s can commit %v and leaves %v to another session, want %v and %v", session, got.PendingOwned, got.ContestedPaths, pending, contested)
	}
}

func TestSessionsSharingACheckout(t *testing.T) {
	quiet := func() {}
	cases := map[string]func(*sharedCheckout){
		"a running command does not take another session's edit": func(c *sharedCheckout) {
			c.start("editor", "runner")
			c.phase("PreToolUse", "runner", "long", c.root, nil)
			c.edit("editor", "notes.txt", "one\n")
			c.phase("PostToolUse", "runner", "long", c.root, nil)
			c.expect("editor", []string{"notes.txt"}, nil)
			c.expect("runner", nil, []string{"notes.txt"})
		},
		"an earlier edit does not win a file another session's command rewrote": func(c *sharedCheckout) {
			c.start("editor", "rewriter")
			c.edit("editor", "notes.txt", "one\n")
			c.phase("PreToolUse", "editor", "long", c.root, nil)
			c.command("rewriter", c.root, func() { c.write("notes.txt", "two\n") })
			c.phase("PostToolUse", "editor", "long", c.root, nil)
			c.expect("editor", nil, []string{"notes.txt"})
			c.expect("rewriter", nil, []string{"notes.txt"})
		},
		"an edit made while this session's own command runs keeps its rank": func(c *sharedCheckout) {
			c.start("editor", "runner")
			c.phase("PreToolUse", "runner", "long", c.root, nil)
			c.phase("PreToolUse", "editor", "long", c.root, nil)
			c.edit("editor", "notes.txt", "one\n")
			c.phase("PostToolUse", "editor", "long", c.root, nil)
			c.phase("PostToolUse", "runner", "long", c.root, nil)
			c.expect("editor", []string{"notes.txt"}, nil)
		},
		"a formatter keeps the file with the session that ran it": func(c *sharedCheckout) {
			c.start("editor", "peer")
			c.edit("editor", "notes.txt", "one\n")
			c.command("editor", c.root, func() { c.write("notes.txt", "ONE\n") })
			c.command("peer", c.root, quiet)
			c.expect("editor", []string{"notes.txt"}, nil)
			c.expect("peer", nil, []string{"notes.txt"})
		},
		"two overlapping commands leave the file to the user": func(c *sharedCheckout) {
			c.start("first", "second")
			c.phase("PreToolUse", "second", "long", c.root, nil)
			c.command("first", c.root, func() { c.write("generated.txt", "one\n") })
			c.phase("PostToolUse", "second", "long", c.root, nil)
			c.expect("first", nil, []string{"generated.txt"})
			c.expect("second", nil, []string{"generated.txt"})
		},
		"the last session to edit a shared file gets it": func(c *sharedCheckout) {
			c.start("first", "second")
			c.edit("first", "shared.txt", "one\n")
			c.edit("second", "shared.txt", "two\n")
			c.command("first", c.root, quiet)
			c.expect("second", []string{"shared.txt"}, nil)
			c.expect("first", nil, []string{"shared.txt"})
		},
		"a checkpoint keeps the claim on a file left for the user": func(c *sharedCheckout) {
			c.start("editor", "peer")
			c.edit("editor", "done.txt", "one\n")
			c.edit("editor", "held.txt", "one\n")
			c.complete("editor", c.commit("done.txt"), "held.txt")
			c.command("peer", c.root, quiet)
			c.command("editor", c.root, quiet)
			c.expect("peer", nil, []string{"held.txt"})
			c.expect("editor", nil, nil)
		},
		"a checkpoint does not give up a file another session blocked": func(c *sharedCheckout) {
			c.start("editor", "runner")
			c.edit("editor", "done.txt", "one\n")
			c.phase("PreToolUse", "runner", "long", c.root, nil)
			c.command("editor", c.root, func() { c.write("generated.txt", "one\n") })
			c.phase("PostToolUse", "runner", "long", c.root, nil)
			c.complete("editor", c.commit("done.txt"))
			c.expect("editor", nil, []string{"generated.txt"})
			c.hook("end", map[string]any{"session_id": "runner"})
			c.command("editor", c.root, quiet)
			c.expect("editor", []string{"generated.txt"}, nil)
		},
		"a session from another repository owns only what its own calls change": func(c *sharedCheckout) {
			c.start("visitor", "local")
			c.write("hand.txt", "typed by the user\n")
			c.command("visitor", c.away, quiet)
			c.expect("visitor", nil, nil)
			c.command("visitor", c.away, func() { c.write("made.txt", "one\n") })
			c.expect("visitor", []string{"made.txt"}, nil)
			c.command("local", filepath.Join(c.root, ".substrate"), quiet)
			c.expect("local", []string{"hand.txt"}, []string{"made.txt"})
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) { run(newSharedCheckout(t)) })
	}
}

func TestStopIgnoresAnotherCommitWhenNothingIsPending(t *testing.T) {
	c := newSharedCheckout(t)
	c.start("idle")
	c.write("theirs.txt", "one\n")
	c.commit("theirs.txt")
	res := c.hook("stop", map[string]any{"session_id": "idle", "stop_hook_active": false})
	if res.Code != 0 || len(res.Stdout)+len(res.Stderr) != 0 {
		t.Fatalf("stop blocked a session with no work of its own: code %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
}
