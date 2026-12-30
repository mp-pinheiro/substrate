package policy

import (
	"strings"
	"testing"
)

type guardProbe struct {
	cmd     string
	kitZero Level
	kitOne  Level
}

var governedWriteProbes = []guardProbe{
	{"rm substrate-baseline.json", LevelBlock, LevelBlock},
	{"truncate -s0 substrate-baseline.json", LevelBlock, LevelBlock},
	{"echo {} > substrate-baseline.json", LevelBlock, LevelBlock},
	{"sed -i s/a/b/ substrate-baseline.json", LevelAllow, LevelBlock},
	{"perl -pi -e s/a/b/ substrate-baseline.json", LevelBlock, LevelBlock},
	{`python3 -c "open('substrate-baseline.json','w').write('{}')"`, LevelAllow, LevelBlock},
	{`node -e "require('fs').writeFileSync('substrate-baseline.json','{}')"`, LevelAllow, LevelBlock},
	{"find . -name substrate-baseline.json -delete", LevelAllow, LevelBlock},
	{"git checkout HEAD~5 -- substrate-baseline.json", LevelAllow, LevelBlock},
	{"git restore --source=HEAD~5 substrate-baseline.json", LevelAllow, LevelBlock},
	{"bash -c 'rm substrate-baseline.json'", LevelAllow, LevelBlock},
	{`eval "rm substrate-baseline.json"`, LevelAllow, LevelBlock},
	{`f=substrate-baseline.json; rm "$f"`, LevelAllow, LevelBlock},
	{"rm substrate-base*.json", LevelAllow, LevelBlock},
	{"echo substrate-baseline.json | xargs rm", LevelAllow, LevelBlock},
	{"jq . substrate-baseline.json | sponge substrate-baseline.json", LevelAllow, LevelBlock},
	{"cp /tmp/x .substrate/VERSION", LevelBlock, LevelBlock},
	{"cat /dev/null > .substrate/VERSION", LevelBlock, LevelBlock},
	{"install -m644 /tmp/x .substrate/VERSION", LevelBlock, LevelBlock},
	{"rsync /tmp/x .substrate/VERSION", LevelAllow, LevelBlock},
	{`python3 -c "import os; os.remove('.substrate/VERSION')"`, LevelAllow, LevelBlock},
	{`b=$(printf 'substrate-%s.json' baseline); : > "$b"`, LevelAllow, LevelAllow},
}

func sessionPayload(cmd string) func(string) map[string]any {
	return func(root string) map[string]any {
		return map[string]any{"hook_event_name": "PreToolUse", "tool_input": map[string]any{"command": cmd}, "cwd": root}
	}
}

func kitRepo(version string) func(t *testing.T, root string) {
	return func(t *testing.T, root string) {
		kitVersion(version)(t, root)
		writeRepoFile(t, root, "substrate-baseline.json", "{}\n")
		writeRepoFile(t, root, ".substrate/gate.sh", "#!/usr/bin/env bash\n")
	}
}

func guardCases(t *testing.T, name, cfg, version string, cases map[string]Level, payload func(string) func(string) map[string]any) {
	t.Helper()
	rules := make([]ruleCase, 0, len(cases))
	for cmd, want := range cases {
		rules = append(rules, ruleCase{name: name + ": " + cmd, target: payload(cmd), want: want, files: kitRepo(version)})
	}
	runRuleCases(t, "protect-command", cfg, rules)
}

func TestGovernedWriteProbes(t *testing.T) {
	zero, one := map[string]Level{}, map[string]Level{}
	for _, p := range governedWriteProbes {
		zero[p.cmd], one[p.cmd] = p.kitZero, p.kitOne
	}
	guardCases(t, "kit 0.x", `{}`, "0.4.7", zero, sessionPayload)
	guardCases(t, "kit 1.x", `{}`, "1.0.0", one, sessionPayload)
	guardCases(t, "kit 1.x without cwd", `{}`, "1.0.0", one, func(cmd string) func(string) map[string]any { return cmdPayload(cmd, "") })
}

func TestWholeCommandGuardAllowsReads(t *testing.T) {
	reads := []string{
		"cat substrate-baseline.json",
		"git diff -- substrate-baseline.json",
		"jq . substrate-baseline.json",
		`printf 'VERSION=%s vendor=%s\n' "$(cat .substrate/VERSION 2>/dev/null)" "$(jq -r .source .substrate/vendor.json)"`,
		"grep -rn foo .substrate | head -5",
		"ls .substrate/checks.d | wc -l",
		"bash .substrate/gate.sh 2>&1 | tail -3",
		"env -u CI .substrate/gate.sh",
		"bash -n .substrate/gate.sh",
		"source .substrate/gate-lib.sh 2>/dev/null",
		"diff -q core/audit.sh .substrate/audit.sh",
		"sed -n '1,20p' .substrate/gate.sh",
		"LANGMAP=.substrate/langmap.json CONFIG=substrate.json bash core/check-comments.sh a.go",
		"test -f .substrate/VERSION && echo yes",
		"[ -f substrate-baseline.json ] || echo missing",
		"if grep -q x substrate-baseline.json; then make build; fi",
		"cp .substrate/gate.sh /tmp/copy.sh",
		"cp substrate-baseline.json /tmp/backup.json",
		"tar --exclude=.git --exclude=.substrate -cf /tmp/x.tar .",
		`python3 -c "import json; print(json.load(open('.substrate/vendor.json'))['version'])"`,
		`gh issue create --body "see .substrate/VERSION and substrate-baseline.json"`,
		"git add substrate-baseline.json",
		"git log --oneline -3 -- .substrate",
		"jj diff --git --no-pager .substrate",
		"jj file show -r @- substrate-baseline.json",
		`d=$(mktemp -d); cd "$d" && mkdir -p .substrate && rm -rf .substrate substrate-baseline.json`,
		"rm -f /tmp/no-kit-here/substrate-baseline.json",
		"cat AGENTS.md CLAUDE.md",
		"jq .profiles substrate.json",
		"git diff --stat CLAUDE.md",
		"cp substrate.json /tmp/x.json",
		"find . -name '*.go' -not -path './.substrate/*' -exec gofmt -l {} +",
		"find .substrate -name '*.sh' -exec shellcheck {} +",
		"cat <<'EOF' > /tmp/note.txt\nrm substrate-baseline.json\nEOF",
		"echo 'the baseline is substrate-baseline.json'",
		"make build && cat .substrate/VERSION",
		"env -S 'cat .substrate/VERSION'",
		"env -i FOO=1 cat .substrate/VERSION",
		"cat {*,substrate-baseline.json}",
		"sort --reverse .substrate/VERSION",
		"xxd -l 64 .substrate/VERSION",
		"xxd .substrate/VERSION /tmp/out",
		"uniq -f 1 .substrate/VERSION",
		"tree .substrate",
		"tree -a -L 2 .substrate",
		"less .substrate/VERSION",
		"man -P cat ls",
		"bat -P .substrate/VERSION",
		"bat --paging=never .substrate/VERSION",
		"scc .substrate",
		"cloc .substrate --out=/tmp/out",
		"uniq .substrate/VERSION /tmp/out",
		"xxd -s 4 -c 8 .substrate/VERSION",
	}
	cases := map[string]Level{}
	for _, cmd := range reads {
		cases[cmd] = LevelAllow
	}
	guardCases(t, "kit 1.x", `{}`, "1.0.0", cases, sessionPayload)
}

func TestWholeCommandGuardBlocksWrites(t *testing.T) {
	writes := []string{
		"jj restore --from @- .substrate",
		"git checkout HEAD -- .substrate/gate.sh",
		"echo x | tee .substrate/VERSION",
		"mv substrate-baseline.json /tmp/",
		"env -S 'rm .substrate/VERSION'",
		"env -S'rm .substrate/VERSION'",
		"env -iS 'rm .substrate/VERSION'",
		"env --split-string='rm .substrate/VERSION'",
		"env --split 'rm .substrate/VERSION'",
		"env -S rm .substrate/VERSION",
		"env -S 'sh -c' 'rm .substrate/VERSION'",
		"find . -name x -exec env -S 'rm .substrate/VERSION' ;",
		"sort a -o .substrate/VERSION",
		"xxd a .substrate/VERSION",
		"xxd -r a .substrate/VERSION",
		"uniq a .substrate/VERSION",
		"tree -o .substrate/VERSION",
		"scc -o .substrate/VERSION",
		"cloc . --out=.substrate/VERSION",
		"cloc . --report-file=.substrate/VERSION",
		"bat --pager='rm .substrate/VERSION' a",
		"cat a | less -o .substrate/VERSION",
		"man -P 'rm .substrate/VERSION' ls",
		"man --pager='rm .substrate/VERSION' ls",
		"man -P'rm .substrate/VERSION' ls",
		"uniq -f 1 a .substrate/VERSION",
		"xxd -l 64 a .substrate/VERSION",
		"sort a --outp=.substrate/VERSION",
		"sort a --o .substrate/VERSION",
		"rm {b*,.substrate/VERSION}",
		"rm {.substrate/VERSION,b*}",
		"chmod -x .substrate/gate.sh",
		"find .substrate -name '*.sh' -exec chmod +x {} +",
		"find . -name '*.json' -delete",
		`for f in .substrate/*.sh; do rm "$f"; done`,
		"ls substrate-baseline.json | xargs rm",
		"echo 'rm substrate-baseline.json' | sh",
		`bash -c "sed -i s/a/b/ substrate-baseline.json"`,
		"python3 - <<'PY'\nimport os\nos.remove('substrate-baseline.json')\nPY",
		"cat > substrate-baseline.json <<'EOF'\n{}\nEOF",
		"sudo rm substrate-baseline.json",
		"timeout 5 rm substrate-baseline.json",
		"command rm substrate-baseline.json",
		"(cd . && rm substrate-baseline.json)",
		"if true; then rm substrate-baseline.json; fi",
		`f=substrate-baseline.json; : > "$f"`,
		`rm "$PWD/substrate-baseline.json"`,
		"rm ./substrate-baseline.json",
		"rm -f sub/dir/substrate-baseline.json",
		"ln -sf /tmp/x .substrate/VERSION",
		"dd if=/dev/null of=substrate-baseline.json",
		"curl -o substrate-baseline.json https://example.com/x",
		"sed -i.bak s/a/b/ .substrate/VERSION",
		"rm $(echo substrate-baseline.json)",
		"rm -rf .substrate",
		"rm -rf *",
		"cp /tmp/x/substrate-baseline.json .",
		"echo substrate-baseline.json | while read f; do rm \"$f\"; done",
		"trap 'rm substrate-baseline.json' EXIT",
		"awk '{print > \"substrate-baseline.json\"}' /tmp/in",
		"rm substrate-{baseline,other}.json",
		"rm 'unterminated substrate-baseline.json",
	}
	cases := map[string]Level{}
	for _, cmd := range writes {
		cases[cmd] = LevelBlock
	}
	guardCases(t, "kit 1.x", `{}`, "1.0.0", cases, sessionPayload)
}

func TestWholeCommandGuardAskPaths(t *testing.T) {
	cfg := `{"ask_paths":[{"match":"ci/*","except":["ci/README.md"]}]}`
	guardCases(t, "kit 1.x", cfg, "1.0.0", map[string]Level{
		"rm AGENTS.md":                         LevelAsk,
		"echo x >> docs/CLAUDE.md":             LevelAsk,
		"sed -i s/a/b/ substrate.json":         LevelAsk,
		"mv /tmp/new.json substrate.json":      LevelAsk,
		"git checkout substrate.json":          LevelAsk,
		"rm ci/deploy.yml":                     LevelAsk,
		"rm ci/README.md":                      LevelAllow,
		"cat ci/deploy.yml":                    LevelAllow,
		"rm AGENTS.md substrate-baseline.json": LevelBlock,
		"substrate-engine gate --tighten":      LevelAsk,
		"make gate --tighten":                  LevelBlock,
	}, sessionPayload)
}

func TestWholeCommandGuardConfiguredPaths(t *testing.T) {
	cfg := `{"protected_paths":["secrets/*",{"match":".env*","except":[".env.example"]}],"contracts":[{"name":"c","regen":"true","paths":["gen/out.txt"]}]}`
	guardCases(t, "kit 1.x", cfg, "1.0.0", map[string]Level{
		"rm secrets/key.pem":           LevelBlock,
		"rm -rf secrets/":              LevelBlock,
		"cat secrets/key.pem":          LevelAllow,
		"cp .env.example .env.local":   LevelBlock,
		"printf 'A=1' >> .env.example": LevelAllow,
		"rm gen/out.txt":               LevelBlock,
		"rm gen/other.txt":             LevelAllow,
		"python3 -c \"import os; os.remove('secrets/key.pem')\"": LevelBlock,
	}, sessionPayload)
}

func TestWholeCommandGuardReplayShapes(t *testing.T) {
	cfg := `{"protected_paths":[".env*","*.zcompdump*"],"contracts":[{"name":"c","regen":"true","paths":["claude/skills"]}]}`
	guardCases(t, "kit 1.x", cfg, "1.0.0", map[string]Level{
		`fj issue search -s all ".env"`:                                                          LevelAllow,
		"/usr/bin/time -f '%e s' env SUBSTRATE_GATE_JOBS=4 bash .substrate/gate.sh":              LevelAllow,
		`t(){ "$@" >/dev/null; }; t bash .substrate/gate.sh`:                                     LevelAllow,
		`find . -path ./.git -prune -o -name '*.json' -print | xargs grep -ln '"mode"'`:          LevelAllow,
		"find .substrate -type f | sort | xargs sha256sum > /tmp/before.txt":                     LevelAllow,
		`find /usr/share/doc -maxdepth 1 -type f -name '*.json' -exec sh -c 'cat "$1"' _ {} \;`:  LevelAllow,
		"for f in core/a.sh substrate.json; do git show HEAD:$f > /tmp/prr_$(basename $f); done": LevelAllow,
		`for f in claude/CLAUDE.md notes.md; do omp ttsr test --path "$f" --file "$f"; done`:     LevelAllow,
		`while IFS= read -r line; do echo "$line"; done < <(grep -n x .substrate/gate.sh)`:       LevelAllow,
		"zsh -c 'print -l *(ND.L0)'":                                                             LevelAllow,
		"taskset -c 0,1 env -u CI .substrate/gate.sh":                                            LevelAllow,
		`bash -c 'case "$f" in .env.!(example)) echo yes ;; esac'`:                               LevelAllow,
		"bun /tmp/run.ts claude gen":                                                             LevelAllow,
		"gh api repos/o/r/contents/.substrate/engine-shim.sh --jq .name":                         LevelAllow,
		"ls *":           LevelAllow,
		"rm -rf build/*": LevelAllow,
		"jj split -r @- .substrate/gate.sh -m 'chore: vendor'":                                    LevelBlock,
		"rm -f .zcompdump .zcompdump-host-5.9":                                                    LevelBlock,
		"jj restore --from @- .substrate":                                                         LevelBlock,
		"git checkout -- substrate-baseline.json .substrate/gate.sh && git status --porcelain=v1": LevelBlock,
		`find . -name '*.json' -exec rm {} \;`:                                                    LevelBlock,
		"ls substrate-baseline.json | xargs -n1 rm -f":                                            LevelBlock,
		"jj restore CLAUDE.md":                                                                    LevelAsk,
	}, sessionPayload)
}

func TestWholeCommandGuardMatchesNonASCIIPaths(t *testing.T) {
	cases := map[string]Level{"cat segurança/s.txt": LevelAllow, "rm seguranca/s.txt": LevelAllow}
	for _, cmd := range []string{"rm segurança/s.txt", `rm "segurança/s.txt"`, "rm 'segurança/s.txt'", `rm seguran\ça/s.txt`, "echo x > segurança/s.txt", "rm {b,segurança/s.txt}"} {
		cases[cmd] = LevelBlock
	}
	guardCases(t, "kit 1.x", `{"protected_paths":["segurança/*"]}`, "1.0.0", cases, sessionPayload)
}

func TestBraceExpandStaysBounded(t *testing.T) {
	for _, word := range []string{strings.Repeat("{a,b}", 200), "{" + strings.Repeat("a,", 5000) + "a}"} {
		if n := len(braceExpand(word)); n > maxWordValues {
			t.Errorf("%d values from %d bytes, limit %d", n, len(word), maxWordValues)
		}
	}
	if got := strings.Join(braceExpand("x{a,b{c,d}}{e,f}"), " "); got != "xae xaf xbce xbde xbcf xbdf" {
		t.Errorf("unexpected expansion: %s", got)
	}
}
