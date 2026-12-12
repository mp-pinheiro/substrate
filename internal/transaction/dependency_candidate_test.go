package transaction_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/engineselect"
	"github.com/mp-pinheiro/substrate/internal/maintenance"
	"github.com/mp-pinheiro/substrate/internal/transaction"
	"github.com/mp-pinheiro/substrate/internal/vcs"
)

func TestDependencyLockInIsolatedCandidates(t *testing.T) {
	ctx := context.Background()
	kit, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	home, repo := filepath.Join(root, "home"), filepath.Join(root, "repo")
	for _, path := range []string{home, repo} {
		if err := os.Mkdir(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	engine := os.Getenv("SUBSTRATE_DEPENDENCY_TEST_ENGINE")
	if engine == "" {
		engine = filepath.Join(root, "substrate-engine")
		build := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags", "-X main.version=1.0.0", "-o", engine, "./cmd/substrate-engine")
		build.Dir = kit
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build temporary engine: %v\n%s", err, out)
		}
	}
	engine, err = filepath.Abs(engine)
	if err != nil {
		t.Fatal(err)
	}
	version, err := engineselect.VersionOf(engine)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("SUBSTRATE_ENGINE_BIN", engine)
	t.Setenv("SUBSTRATE_KIT_ROOT", repo)
	t.Setenv("SUBSTRATE_DEPENDENCY_BASE", "not-in-candidate")
	for _, name := range []string{"REPO_ROOT", "SUBSTRATE_DIR", "SUBSTRATE_FILE_LIST", "CI"} {
		t.Setenv(name, "")
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name string, data []byte) {
		t.Helper()
		path := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, fixture := range [][2]string{
		{".substrate/VERSION", "1.0.0\n"},
		{".substrate/vendor.json", `{"source":"worktree","version":"` + version + `"}`},
		{".substrate/engine.json", `{"version":"` + version + `","binary_sha256":"` + strings.Repeat("0", 64) + `"}`},
		{".substrate/langmap.json", `{ ".json": {"profile":"base","mode":"exempt"} }`},
		{"substrate.json", `{"profiles":["base","typescript"],"unscanned":[".substrate/**"]}`},
		{"substrate-baseline.json", `{"metrics":{},"direction":{}}`},
		{"package.json", `{"name":"app","dependencies":{"old-unlocked":"^1.0.0"}}`},
		{"package-lock.json", `{"lockfileVersion":3,"packages":{"":{"name":"app"}}}`},
	} {
		write(fixture[0], []byte(fixture[1]))
	}
	for _, fixture := range [][2]string{
		{"core/gate-lib.sh", ".substrate/gate-lib.sh"},
		{"core/status.sh", ".substrate/status.sh"},
		{"core/dependency-lock-base.sh", ".substrate/dependency-lock-base.sh"},
		{"profiles/typescript/checks.d/76-typescript-dependency-lock.sh", ".substrate/checks.d/76-typescript-dependency-lock.sh"},
		{"profiles/typescript/helpers/dependency-lock.ts", ".substrate/profiles/typescript/helpers/dependency-lock.ts"},
		{"profiles/typescript/profile.json", ".substrate/profiles/typescript/profile.json"},
		{"profiles/base/profile.json", ".substrate/profiles/base/profile.json"},
	} {
		data, err := os.ReadFile(filepath.Join(kit, fixture[0]))
		if err != nil {
			t.Fatal(err)
		}
		write(fixture[1], data)
	}
	git("init", "-q", "--initial-branch=main")
	git("config", "user.name", "substrate")
	git("config", "user.email", "substrate@localhost")
	git("add", "-A")
	git("commit", "-qm", "seed")
	base := git("rev-parse", "HEAD")
	write("package.json", []byte(`{"name":"app","dependencies":{"old-unlocked":"^1.0.0","fresh-dep":"^1.0.0"}}`))
	write("package-lock.json", []byte(`{"lockfileVersion":3,"packages":{"":{"name":"app","dependencies":{"fresh-dep":"^1.0.0"}},"node_modules/fresh-dep":{"version":"1.0.0"}}}`))
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(cwd); err != nil {
			t.Error(err)
		}
	})
	assert := func(out string, err error, fixed bool) {
		t.Helper()
		if fixed {
			if err != nil {
				t.Fatalf("fix should pass with old dependency unchanged: %v\n%s", err, out)
			}
		} else if err == nil || !strings.Contains(out, "package.json: new dependencies entry fresh-dep (^1.0.0) does not resolve") {
			t.Fatalf("stale lock must fail on the new dependency: %v\n%s", err, out)
		}
	}
	for _, fixed := range []bool{false, true} {
		paths := []string{"package.json"}
		if fixed {
			paths = append(paths, "package-lock.json")
		}
		checkpoint, err := transaction.NewCandidate(ctx, &vcs.Repo{Root: repo, Kind: vcs.KindGit}, base, paths)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(checkpoint.Cleanup)
		head := exec.Command("git", "-C", checkpoint.Dir, "rev-parse", "--verify", "HEAD")
		if err := head.Run(); err == nil {
			t.Fatal("checkpoint candidate unexpectedly has HEAD")
		}
		out, gateErr := checkpoint.RunGate(ctx)
		assert(out, gateErr, fixed)

		work := t.TempDir()
		candidate := filepath.Join(work, "candidate")
		if err := maintenance.PrepareCandidate(ctx, candidate, base, filepath.Join(work, "base.tar"), paths, nil, false, nil); err != nil {
			t.Fatal(err)
		}
		log := filepath.Join(work, "gate.log")
		gateErr = maintenance.GateCandidate(ctx, candidate, log, home, &maintenance.Context{Operation: maintenance.OpUpdate})
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatalf("read maintenance gate log: %v (gate: %v)", err, gateErr)
		}
		assert(string(data), gateErr, fixed)
	}
}
