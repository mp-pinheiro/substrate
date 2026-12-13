package gate

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGateSlopConfigChanges(t *testing.T) {
	if os.Getenv("SUBSTRATE_TEST_CONFIG_GATE") == "1" {
		os.Exit(Run(context.Background(), nil, "1.0.0-dev"))
	}
	const (
		settings   = `{"comment":{"policy":"directives"},"prose":{"include":["guide.md"]},"unscanned":[".substrate/**"]`
		badConfig  = `{"comment":{"polcy":"directives"},"unscanned":[".substrate/**"]`
		disabled   = `,"checks":{"disabled":["10-comments.sh","11-prose.sh"]}`
		langmap    = `{".sh":{"mode":"line","markers":["#"],"profile":"base"},".md":{"mode":"owned","profile":"docs","owner":"docs"},".json":{"mode":"exempt"}}`
		exempt     = `{".sh":{"mode":"exempt","profile":"base"},".md":{"mode":"exempt","profile":"docs"},".json":{"mode":"exempt"}}`
		reprofiled = `{".sh":{"mode":"line","markers":["#"],"profile":"shell"},".md":{"mode":"owned","profile":"docs","owner":"docs"},".json":{"mode":"exempt"}}`
		baseScope  = `,"scopes":{"source.sh":{"profiles":["base"]}}}`
		shellScope = `,"scopes":{"source.sh":{"profiles":["shell"]}}}`
		comment    = "source.sh:1: authored-comment:"
		prose      = "guide.md:1: prose/artifacts:"
	)
	for _, tc := range []struct {
		name, committed, candidate, baseMap, candMap string
		baseVersion, candVersion                     string
		clean                                        bool
		status                                       int
		want, reject                                 []string
	}{
		{name: "narrowed scope", candidate: settings + `,"scopes":{"source.sh":{"profiles":["docs"]}}}`, status: 1, want: []string{comment, prose}},
		{name: "candidate claim has an excluded profile", committed: settings + baseScope, candidate: settings + baseScope, candMap: reprofiled, status: 1, want: []string{comment, prose}},
		{name: "neither configuration scans a claim", committed: settings + shellScope, candidate: settings + baseScope, candMap: reprofiled, status: 1, want: []string{prose}, reject: []string{comment}},
		{name: "narrowed prose include", candidate: `{"comment":{"policy":"directives"},"prose":{"include":[]},"unscanned":[".substrate/**"]}`, status: 1, want: []string{comment, prose}},
		{name: "disabled only on candidate", candidate: settings + disabled + `}`, status: 1, want: []string{comment, prose}},
		{name: "disabled only on base", committed: settings + disabled + `}`, status: 1, want: []string{comment, prose}},
		{name: "disabled on both", committed: settings + disabled + `}`, candidate: settings + disabled + `}`, reject: []string{comment, prose}},
		{name: "disabled checks do not accept invalid candidate", committed: settings + disabled + `}`, candidate: badConfig + disabled + `}`, status: 1, want: []string{`comment: unknown key "polcy"`}},
		{name: "downgrade with slop", candVersion: "0.4.7", status: 1, want: []string{comment, prose}},
		{name: "clean rollback", candVersion: "0.4.7", candMap: `{".sh":{"mode":"line","markers":["#"],"profile":"base"},".json":{"mode":"exempt"}}`, candidate: `{"unscanned":[".substrate/**","*.md"]}`, clean: true},
		{name: "legacy kit", baseVersion: "0.4.7", candVersion: "0.4.7", candidate: badConfig + disabled + `}`, reject: []string{prose, "11-prose.sh", "unknown key"}},
		{name: "candidate exempts language claims", candMap: exempt, status: 1, want: []string{comment, prose}},
		{name: "committed exemption", baseMap: exempt, candMap: exempt, reject: []string{comment, prose}},
		{name: "recover invalid committed policy", committed: `{"comment":{"task_format":"("}}`, clean: true, want: []string{"committed substrate.json is invalid"}},
		{name: "recover invalid committed JSON", committed: `{`, clean: true, want: []string{"committed substrate.json is invalid"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			vendor := filepath.Join(root, ".substrate")
			initInventoryRepo(t, root)
			write := func(rel, content string) {
				writeInventoryFixture(t, filepath.Join(root, rel), content)
			}
			write(".substrate/profiles/base/profile.json", `{"name":"base"}`)
			write(".substrate/VERSION", gateFixtureValue(tc.baseVersion, "1.0.0")+"\n")
			write(".substrate/langmap.json", gateFixtureValue(tc.baseMap, langmap))
			write(".substrate/checks.d/99-fixture.sh", "test -f substrate.json\n")
			write("substrate.json", gateFixtureValue(tc.committed, settings+`}`))
			write("source.sh", "printf 'ready\\n'\n")
			write("guide.md", "The service is ready.\n")
			inventoryGit(t, root, "add", "--all")
			cmd := exec.Command("git", "write-tree")
			cmd.Dir = root
			base, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("write base tree: %v: %s", err, base)
			}
			t.Setenv("SUBSTRATE_DEPENDENCY_BASE", strings.TrimSpace(string(base)))
			t.Setenv("SUBSTRATE_DIR", vendor)
			t.Setenv("REPO_ROOT", root)
			t.Setenv("SUBSTRATE_FILE_LIST", "")
			t.Setenv("SUBSTRATE_CLAIMS_OUT", "")
			t.Setenv("SUBSTRATE_METRICS_OUT", "")
			write(".substrate/VERSION", gateFixtureValue(tc.candVersion, "1.0.0")+"\n")
			write(".substrate/langmap.json", gateFixtureValue(tc.candMap, langmap))
			write("substrate.json", gateFixtureValue(tc.candidate, settings+`}`))
			write(".substrate/vendor.json", `{"source":"worktree","version":"1.0.0-dev"}`)
			write(".substrate/engine.json", `{"version":"1.0.0-dev","binary_sha256":"`+strings.Repeat("0", 64)+`"}`)
			if !tc.clean {
				write("source.sh", "#"+" Retry when the service drops its connection.\nprintf 'ready\\n'\n")
				write("guide.md", "The source references oaicite in the log.\n")
			}

			status, output := captureSlopGate(t)
			if status != tc.status {
				t.Errorf("exit = %d, want %d\n%s", status, tc.status, output)
			}
			for _, want := range tc.want {
				if !strings.Contains(output, want) {
					t.Errorf("gate did not report %q:\n%s", want, output)
				}
			}
			for _, reject := range tc.reject {
				if strings.Contains(output, reject) {
					t.Errorf("gate unexpectedly reported %q:\n%s", reject, output)
				}
			}
		})
	}
}

func gateFixtureValue(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}

func captureSlopGate(t *testing.T) (int, string) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, "-test.run=^TestGateSlopConfigChanges$")
	cmd.Env = append(os.Environ(), "SUBSTRATE_TEST_CONFIG_GATE=1")
	output, err := cmd.CombinedOutput()
	if err == nil {
		return 0, string(output)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), string(output)
	}
	t.Fatal(err)
	return 0, ""
}
