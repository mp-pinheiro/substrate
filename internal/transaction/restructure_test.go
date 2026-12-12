package transaction

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/lifecycle"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

func TestCheckpointAfterRestructureKeepsPendingOwnership(t *testing.T) {
	if _, err := exec.LookPath("jj"); err != nil {
		t.Skip("jj not on PATH")
	}
	ctx := context.Background()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	home := t.TempDir()
	run := func(dir, name string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	engine := os.Getenv("SUBSTRATE_ENGINE_BIN")
	if engine == "" {
		engine = filepath.Join(t.TempDir(), "substrate-engine")
		run(filepath.Join(cwd, "../.."), "go", "build", "-trimpath", "-buildvcs=false", "-ldflags", "-X main.version=1.0.0", "-o", engine, "./cmd/substrate-engine")
	}
	engine, err = filepath.Abs(engine)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SUBSTRATE_ENGINE_BIN", engine)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("JJ_CONFIG", filepath.Join(home, "jj.toml"))
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, key := range []string{"REPO_ROOT", "SUBSTRATE_DIR", "SUBSTRATE_KIT_ROOT", "SUBSTRATE_FILE_LIST", "GIT_DIR", "GIT_WORK_TREE", "CI"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	version := run(root, engine, "version")
	sha, err := xshell.SHA256File(engine)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		".substrate/VERSION":                    "1.0.0\n",
		".substrate/vendor.json":                `{"source":"worktree","version":"` + version + `"}`,
		".substrate/engine.json":                `{"version":"` + version + `","binary_sha256":"` + sha + `"}`,
		".substrate/langmap.json":               `{}`,
		".substrate/profiles/base/profile.json": `{}`,
		".substrate/checks.d/70-passing.sh":     "true\n",
		"substrate.json":                        `{"profiles":["base"],"unscanned":["*","**/*"]}`,
		"substrate-baseline.json":               `{"metrics":{},"direction":{}}`,
		"work.txt":                              "seed work\n",
		"pending.txt":                           "seed pending\n",
	} {
		write(path, body)
	}
	run(root, "jj", "git", "init", "--colocate")
	run(root, "jj", "config", "set", "--repo", "user.name", "substrate")
	run(root, "jj", "config", "set", "--repo", "user.email", "substrate@localhost")
	run(root, "jj", "commit", "-m", "test: seed restructure fixture")
	run(root, "jj", "bookmark", "create", "main", "-r", "@-")
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(cwd); err != nil {
			t.Error(err)
		}
	})
	paths := config.Paths{RepoRoot: root, SubstrateDir: filepath.Join(root, ".substrate")}
	ledger := lifecycle.New(paths, &vcs.Repo{Root: root, Kind: vcs.KindJJ})
	const session = "restructure-checkpoint"
	observe := func(action string) {
		t.Helper()
		if result := ledger.Run(ctx, []string{action}, []byte(`{"session_id":"`+session+`"}`)); result.Code != 0 {
			t.Fatalf("%s ownership: exit %d: %s", action, result.Code, result.Stderr)
		}
	}
	checkpoint := func(message string) {
		t.Helper()
		if code := RunCheckpoint(ctx, []string{"--session", session, "--message", message}); code != 0 {
			t.Fatalf("checkpoint %q: exit %d", message, code)
		}
	}
	observe("start")
	write("work.txt", "checkpointed work\n")
	observe("observe")
	checkpoint("fix: checkpoint before restructure")
	write("pending.txt", "pending work survives restructure\n")
	observe("observe")
	if code := RunRestructure(ctx, []string{"--session", session, "--op", "describe", "--revision", "@-", "--message", "fix: reword the prior checkpoint"}); code != 0 {
		t.Fatalf("restructure: exit %d", code)
	}
	checkpoint("fix: checkpoint work pending during restructure")
	if got := run(root, "jj", "file", "show", "-r", "@-", "pending.txt"); got != "pending work survives restructure" {
		t.Fatalf("checkpointed pending.txt = %q", got)
	}
}
