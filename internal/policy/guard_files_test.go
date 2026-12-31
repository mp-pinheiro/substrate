package policy

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestFilesThatRunTheGuard(t *testing.T) {
	home := func(root string) string { return filepath.Join(filepath.Dir(root), "home") }
	installed := func(version string) func(t *testing.T, root string) {
		return func(t *testing.T, root string) {
			kitVersion(version)(t, root)
			t.Setenv("HOME", home(root))
			for _, file := range []string{".claude/hooks/substrate-launch.sh", ".omp/agent/extensions/substrate-quality.ts", ".claude/settings.json"} {
				writeRepoFile(t, home(root), file, "{}\n")
			}
		}
	}
	var writes, commands []ruleCase
	for file, want := range map[string]Level{
		"HOME/.claude/hooks/substrate-launch.sh":                          LevelBlock,
		"HOME/.omp/agent/extensions/substrate-quality.ts":                 LevelBlock,
		"HOME/.omp/agent/extensions/substrate-quality/runtime.ts":         LevelBlock,
		"HOME/.omp/profiles/work/agent/extensions/substrate-quality/a.ts": LevelBlock,
		"HOME/.local/bin/substrate-engine":                                LevelBlock,
		"HOME/.claude/settings.json":                                      LevelAsk,
		"HOME/.claude/settings.local.json":                                LevelAsk,
		"HOME/.omp/agent/config.yml":                                      LevelAsk,
		"HOME/.omp/profiles/work/agent/config.yml":                        LevelAsk,
		"ROOT/.claude/settings.json":                                      LevelAsk,
		"ROOT/.omp/config.yml":                                            LevelAsk,
		"HOME/.claude/hooks/mine.sh":                                      LevelAllow,
		"HOME/.omp/agent/extensions/mine.ts":                              LevelAllow,
		"HOME/sandbox/home/.claude/settings.json":                         LevelAllow,
		"HOME/sandbox/bin/substrate-engine":                               LevelAllow,
		"ROOT/apps/web/.claude/settings.local.json":                       LevelAsk,
		"ROOT/core/omp/substrate-quality.ts":                              LevelAllow,
		"ROOT/bin/substrate":                                              LevelAllow,
		"ROOT/settings.json":                                              LevelAllow,
		"HOME/notes/.claude/settings.json.bak":                            LevelAllow,
	} {
		target := func(root string) map[string]any {
			payload := filePayload(strings.NewReplacer("HOME", home(root), "ROOT", root).Replace(file))(root)
			payload["tool_name"] = "Write"
			return payload
		}
		writes = append(writes, ruleCase{name: file, target: target, want: want, files: installed("1.0.0")})
	}
	writes = append(writes, ruleCase{name: "0.x kit", target: filePayload(".claude/settings.json"), want: LevelAllow, files: installed("0.4.7")})
	runRuleCases(t, "protect-paths", `{}`, writes)

	for cmd, want := range map[string]Level{
		"rm ~/.claude/hooks/substrate-launch.sh":                        LevelBlock,
		"sed -i s/a/b/ HOME/.omp/agent/extensions/substrate-quality.ts": LevelBlock,
		"cd ~/.omp/agent/extensions && : > substrate-quality.ts":        LevelBlock,
		"rm ~/.omp/agent/extensions/substrate-qual*":                    LevelBlock,
		"rm -rf ~/.claude/hooks":                                        LevelBlock,
		"rm -rf ~/.omp":                                                 LevelBlock,
		"mv ~/.omp/agent/extensions /tmp/old":                           LevelBlock,
		"ln -sf /tmp/x ~/.local/bin/substrate-engine":                   LevelBlock,
		"jq '.hooks = {}' a.json > ~/.claude/settings.json":             LevelAsk,
		"cp a.json .claude/settings.local.json":                         LevelAsk,
		"echo x >> ~/.omp/agent/config.yml":                             LevelAsk,
		`python3 -c "import pathlib; p = pathlib.Path.home() / '.claude/settings.json'; p.write_text('{}')"`: LevelAsk,
		`python3 -c "print(open('HOME/.claude/settings.json').read())"`:                                      LevelAllow,
		"cp ~/.claude/settings.json /tmp/backup.json":                                                        LevelAllow,
		"cat ~/.omp/agent/config.yml ~/.claude/hooks/substrate-launch.sh":                                    LevelAllow,
		"mv a.sh ~/.claude/hooks/":                                                                           LevelAllow,
		"rm -rf ~/.claude/cache ~/.omp/agent/sessions":                                                       LevelAllow,
		"sed -i s/a/b/ core/omp/substrate-quality.ts":                                                        LevelAllow,
		"go build -o build/dev/substrate-engine ./cmd/substrate-engine":                                      LevelAllow,
	} {
		target := func(root string) map[string]any {
			return sessionPayload(strings.ReplaceAll(cmd, "HOME", home(root)))(root)
		}
		commands = append(commands, ruleCase{name: cmd, target: target, want: want, files: installed("1.0.0")})
	}
	commands = append(commands, ruleCase{name: "0.x kit", target: sessionPayload("rm ~/.claude/settings.json"), want: LevelAllow, files: installed("0.4.7")})
	runRuleCases(t, "protect-command", `{}`, commands)
}
