package maintenance

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifierPolicyCandidateAdoption(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	candidate := filepath.Join(root, "candidate")
	bin := filepath.Join(root, "substrate-engine")
	if err := os.MkdirAll(home, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("SUBSTRATE_ENGINE_BIN", bin)
	t.Setenv("SUBSTRATE_FILE_LIST", "")
	t.Setenv("REPO_ROOT", "")
	t.Setenv("SUBSTRATE_DIR", "")
	kitRoot := filepath.Join("..", "..")
	build := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags", "-X main.version=1.0.0", "-o", bin, "./cmd/substrate-engine")
	build.Dir = kitRoot
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build engine: %v\n%s", err, out)
	}
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(candidate, name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, profile := range []string{"base", "python"} {
		name := filepath.Join(profile, "profile.json")
		data, err := os.ReadFile(filepath.Join(kitRoot, "profiles", name))
		if err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(".substrate", "profiles", name), string(data))
	}
	write(".substrate/VERSION", "1.0.0\n")
	write(".substrate/vendor.json", `{"source":"worktree","version":"1.0.0"}`)
	write(".substrate/engine.json", `{"version":"1.0.0","binary_sha256":"`+strings.Repeat("0", 64)+`"}`)
	write(".substrate/langmap.json", `{".py":{"profile":"python","mode":"exempt"},".json":{"profile":"base","mode":"exempt"}}`)
	write(".substrate/checks.d/70-fixture.sh", `printf '%s\n' '{"name":"reviewed","value":1,"dir":"lo"}' > "$METRICS"`)
	write("substrate.json", `{"profiles":["base","python"],"unscanned":[".substrate/**"]}`)
	write("test_case.py", "import pytest\n\n@pytest.mark.skip\ndef test_case():\n    pass\n")
	baseline := `{"metrics":{"reviewed":1},"direction":{"reviewed":"lo"}}`
	write("substrate-baseline.json", baseline)
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", candidate}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("add", "-A")
	git("update-ref", dependencyBaseRef, git("write-tree"))
	log := filepath.Join(root, "gate.log")
	check := func(accept bool, want string) {
		t.Helper()
		err := GateCandidate(context.Background(), candidate, log, home, &Context{Operation: OpUpdate, AcceptBaseline: accept})
		data, readErr := os.ReadFile(log)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(string(data), want)) {
			t.Fatalf("accept=%t: %v\n%s", accept, err, data)
		}
	}
	check(false, "test_case.py:3: pytest.mark.skip")
	check(true, "")
	check(false, "")
	write("test_other.py", "import pytest\n\n@pytest.mark.xfail\ndef test_other():\n    pass\n")
	check(true, "test_other.py:3: pytest.mark.xfail")
	write("substrate-baseline.json", `{"metrics":{"reviewed":1,"skipped-tests:test_case.py":0},"direction":{}}`)
	check(true, "test_case.py:3: pytest.mark.skip (skipped-test markers: 1, ceiling 0)")
}
