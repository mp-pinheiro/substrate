package policy

import (
	"os"
	"path/filepath"
	"testing"
)

const envRules = `{"protected_paths":[{"match":".env*","except":[".env.example"]},{"match":"**/.env*","except":["**/.env.example"]}]}`

type ruleCase struct {
	name   string
	target func(string) map[string]any
	want   Level
	files  func(t *testing.T, root string)
}

func runRuleCases(t *testing.T, guard, cfg string, cases []ruleCase) {
	t.Helper()
	vectors := make([]parityVector, 0, len(cases))
	for _, c := range cases {
		files := c.files
		vectors = append(vectors, parityVector{name: c.name, guard: guard, payload: c.target, want: c.want, setup: func(t *testing.T, root string) {
			writeSubstrateJSON(t, root, cfg)
			if files != nil {
				files(t, root)
			}
		}})
	}
	runParityVectors(t, vectors)
}

func linkInRepo(target, link string) func(t *testing.T, root string) {
	return func(t *testing.T, root string) {
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(link)), 0o755); err != nil {
			t.Fatalf("mkdir for %s: %v", link, err)
		}
		if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
			t.Fatalf("symlink %s: %v", link, err)
		}
	}
}

func TestPathRuleExceptionsWriteHook(t *testing.T) {
	runRuleCases(t, "protect-paths", envRules, []ruleCase{
		{name: "root env file", target: filePayload(".env"), want: LevelBlock},
		{name: "root env variant", target: filePayload(".env.production"), want: LevelBlock},
		{name: "nested env variant", target: filePayload("apps/web/.env.local"), want: LevelBlock},
		{name: "root exception", target: filePayload(".env.example"), want: LevelAllow},
		{name: "nested exception", target: filePayload("apps/web/.env.example"), want: LevelAllow},
		{name: "exception named through a symlink", target: filePayload(".env.example"), want: LevelBlock, files: linkInRepo(".env.production", ".env.example")},
	})
}

func TestPathRuleExceptionsShellGuard(t *testing.T) {
	runRuleCases(t, "protect-command", envRules, []ruleCase{
		{name: "remove root env file", target: cmdPayload("rm .env", ""), want: LevelBlock},
		{name: "remove nested env variant", target: cmdPayload("rm apps/web/.env.local", ""), want: LevelBlock},
		{name: "copy exception over protected destination", target: cmdPayload("cp .env.example .env.local", ""), want: LevelBlock},
		{name: "redirect into root exception", target: cmdPayload(`printf 'A=1\n' >> .env.example`, ""), want: LevelAllow},
		{name: "attached redirect into nested exception", target: cmdPayload(`printf 'A=1\n' >>apps/web/.env.example`, ""), want: LevelAllow},
		{name: "remove root exception", target: cmdPayload("rm ./.env.example", ""), want: LevelAllow},
		{name: "glob word stays blocked", target: cmdPayload("rm .env.exampl*", ""), want: LevelBlock},
		{name: "variable word stays blocked", target: cmdPayload(`f=.env.example; printf x > "$f"`, ""), want: LevelBlock},
		{name: "substitution word stays blocked", target: cmdPayload("rm $(echo .env.example)", ""), want: LevelBlock},
		{name: "protected source next to exception", target: cmdPayload("cat .env.production > .env.example", ""), want: LevelBlock},
		{name: "read of protected file", target: cmdPayload("cat .env.production", ""), want: LevelAllow},
		{name: "exception resolving to protected file", target: cmdPayload("printf x >> .env.example", ""), want: LevelBlock, files: linkInRepo(".env.production", ".env.example")},
	})
}

func TestPathRuleExceptionResolvedPath(t *testing.T) {
	cfg := `{"protected_paths":[{"match":"**/.env*","except":["samples/.env*"]}]}`
	runRuleCases(t, "protect-paths", cfg, []ruleCase{
		{name: "exception under a real directory", target: filePayload("samples/.env.local"), want: LevelAllow},
		{name: "exception under a linked directory", target: filePayload("samples/.env.local"), want: LevelBlock, files: func(t *testing.T, root string) {
			writeRepoFile(t, root, "prod/keep", "")
			linkInRepo("prod", "samples")(t, root)
		}},
	})
}

func TestPathRuleExceptionsKeepBuiltIns(t *testing.T) {
	cfg := `{"protected_paths":[{"match":"*","except":["substrate-baseline.json",".substrate/*","gen/out.txt","substrate.json"]},{"match":"gen/*","except":["gen/out.txt"]}],"contracts":[{"name":"c","regen":"true","paths":["gen/out.txt"]}]}`
	runRuleCases(t, "protect-paths", cfg, []ruleCase{
		{name: "baseline", target: filePayload("substrate-baseline.json"), want: LevelBlock},
		{name: "vendored kit", target: filePayload(".substrate/gate.sh"), want: LevelBlock},
		{name: "contract output", target: filePayload("gen/out.txt"), want: LevelBlock},
		{name: "policy file still asks", target: filePayload("substrate.json"), want: LevelAsk},
	})
	runRuleCases(t, "protect-command", cfg, []ruleCase{
		{name: "baseline", target: cmdPayload("rm substrate-baseline.json", ""), want: LevelBlock},
		{name: "vendored kit", target: cmdPayload("rm .substrate/gate.sh", ""), want: LevelBlock},
		{name: "contract output", target: cmdPayload("rm gen/out.txt", ""), want: LevelBlock},
		{name: "policy file still asks", target: cmdPayload("rm substrate.json", ""), want: LevelAsk},
	})
}

func TestPathRuleWithoutExceptionMatchesGlob(t *testing.T) {
	cfg := `{"protected_paths":[{"match":"secrets/*"}]}`
	runRuleCases(t, "protect-paths", cfg, []ruleCase{
		{name: "listed path", target: filePayload("secrets/key.pem"), want: LevelBlock},
		{name: "other path", target: filePayload("src/key.pem"), want: LevelAllow},
	})
	runRuleCases(t, "protect-command", cfg, []ruleCase{
		{name: "listed path", target: cmdPayload("rm secrets/key.pem", ""), want: LevelBlock},
		{name: "other path", target: cmdPayload("rm src/key.pem", ""), want: LevelAllow},
	})
}

func TestPathRuleExceptionsAskPaths(t *testing.T) {
	cfg := `{"ask_paths":[{"match":"ci/*","except":["ci/README.md"]}]}`
	runRuleCases(t, "protect-paths", cfg, []ruleCase{
		{name: "listed path", target: filePayload("ci/deploy.yml"), want: LevelAsk},
		{name: "exception", target: filePayload("ci/README.md"), want: LevelAllow},
	})
	runRuleCases(t, "protect-command", cfg, []ruleCase{
		{name: "listed path", target: cmdPayload("rm ci/deploy.yml", ""), want: LevelAsk},
		{name: "exception", target: cmdPayload("rm ci/README.md", ""), want: LevelAllow},
		{name: "exception next to listed path", target: cmdPayload("mv ci/README.md ci/deploy.yml", ""), want: LevelAsk},
	})
}

func kitVersion(version string) func(t *testing.T, root string) {
	return func(t *testing.T, root string) {
		writeRepoFile(t, root, ".substrate/VERSION", version+"\n")
		profile := filepath.Join("profiles", "base", "profile.json")
		contents, err := os.ReadFile(filepath.Join("..", "..", profile))
		if err != nil {
			t.Fatal(err)
		}
		writeRepoFile(t, root, filepath.Join(".substrate", profile), string(contents))
	}
}

func expectOnBothGuards(t *testing.T, name, cfg string, want Level, files func(t *testing.T, root string)) {
	t.Helper()
	runRuleCases(t, "protect-paths", cfg, []ruleCase{{name: name, target: filePayload("notes.txt"), want: want, files: files}})
	runRuleCases(t, "protect-command", cfg, []ruleCase{{name: name, target: cmdPayload("ls", ""), want: want, files: files}})
}

func TestInvalidPathRuleFailsClosed(t *testing.T) {
	invalid := map[string]string{
		"unknown key":         `{"protected_paths":[{"match":".env*","excpet":[".env.example"]}]}`,
		"empty match":         `{"protected_paths":[{"match":""}]}`,
		"match is not text":   `{"protected_paths":[{"match":5}]}`,
		"except is not list":  `{"protected_paths":[{"match":".env*","except":".env.example"}]}`,
		"null exception list": `{"ask_paths":[{"match":"ci/*","except":null}]}`,
		"empty exception":     `{"protected_paths":[{"match":".env*","except":[""]}]}`,
		"invalid ask entry":   `{"ask_paths":[{"match":"ci/*","unless":["ci/README.md"]}]}`,
		"valid next to bad":   `{"protected_paths":["secrets/*",{"match":".env*"},{"match":null}]}`,
	}
	for name, cfg := range invalid {
		expectOnBothGuards(t, name, cfg, LevelBlock, nil)
		expectOnBothGuards(t, name+" on a 1.x kit", cfg, LevelBlock, kitVersion("1.0.0"))
	}
}

func TestEntryWithoutMatchFailsClosedFromKitOne(t *testing.T) {
	legacy := map[string]string{
		"object without match": `{"protected_paths":[{"pattern":"secrets/**"}]}`,
		"number entry":         `{"protected_paths":[42,"secrets/**"]}`,
		"null entry":           `{"ask_paths":[null]}`,
		"list is a string":     `{"protected_paths":"secrets/**"}`,
		"list is an object":    `{"ask_paths":{"ci":"ci/*"}}`,
	}
	for name, cfg := range legacy {
		expectOnBothGuards(t, name+" on a 0.x kit", cfg, LevelAllow, kitVersion("0.4.7"))
		expectOnBothGuards(t, name+" without a kit", cfg, LevelAllow, nil)
		expectOnBothGuards(t, name+" on a 1.x kit", cfg, LevelBlock, kitVersion("1.0.0"))
	}
	plain := `{"protected_paths":["secrets/**"],"ask_paths":null}`
	expectOnBothGuards(t, "plain globs on a 1.x kit", plain, LevelAllow, kitVersion("1.0.0"))
}

func TestCheckpointLeavesEveryPathUnderInvalidRule(t *testing.T) {
	root := t.TempDir()
	writeSubstrateJSON(t, root, `{"ask_paths":[{"match":"ci/*","unless":["ci/README.md"]}]}`)
	cfg, _, corrupt := loadCfgForTest(t, root)
	if corrupt {
		t.Fatal("config with an invalid rule must still load")
	}
	if got := CheckpointDecision("src/main.go", cfg, 0); got.Level != LevelAsk {
		t.Fatalf("checkpoint decision under an invalid rule = %d, want ask (%q)", got.Level, got.Message)
	}
	writeSubstrateJSON(t, root, `{"ask_paths":[{"pattern":"deploy/*"}]}`)
	cfg, _, _ = loadCfgForTest(t, root)
	for major, want := range map[int]Level{0: LevelAllow, 1: LevelAsk} {
		if got := CheckpointDecision("src/main.go", cfg, major); got.Level != want {
			t.Errorf("legacy entry on kit %d: got %v, want %v", major, got, want)
		}
	}
}
