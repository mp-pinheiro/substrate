package policy

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func guardCases(t *testing.T, name, cfg, version string, cases map[string]Level, payload func(string) func(string) map[string]any, files ...string) {
	t.Helper()
	setup := func(t *testing.T, root string) {
		kitRepo(version)(t, root)
		for _, file := range files {
			writeRepoFile(t, root, file, "")
		}
	}
	rules := make([]ruleCase, 0, len(cases))
	for cmd, want := range cases {
		rules = append(rules, ruleCase{name: name + ": " + cmd, target: payload(cmd), want: want, files: setup})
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
		`gh pr create --body "Please run substrate verify before pushing"`,
		`gh pr create --body "Please run substrate checkpoint before pushing"`,
		`gh pr create --body "Please run substrate restructure to fix history"`,
		`echo substrate checkpoint`,
		`printf '%s\n' --update-baseline --accept-regression --tighten`,
		`cat <<'EOF' > notes.md
Run substrate verify before pushing, then use --tighten.
EOF`,
		`npx jest --update-baseline`,
		"git restore --staged .substrate/VERSION",
		"git reset HEAD substrate-baseline.json",
		"git archive HEAD .substrate | tar -tf -",
		"git clean -ndx .substrate",
		"git apply --stat --check .substrate/fix.patch",
		"git commit --help",
		"git commit --dry-run",
		"jj describe --help",
		"substrate verify --help",
		"substrate restructure --help",
		"git bisect run bash .substrate/gate.sh",
		`gzip -c substrate-baseline.json > /tmp/b.gz`,
		`dd if=substrate-baseline.json of=/tmp/backup.json`,
		`unzip -p a.zip substrate-baseline.json`,
		`touch -r substrate-baseline.json notes.md`,
		`chmod --reference=substrate-baseline.json notes.md`,
		`truncate -r substrate-baseline.json notes.md`,
		`tar -xzf a -C /tmp/kit .substrate/VERSION`,
		`find .substrate -type f | xargs git diff --stat --`,
		`find .substrate -type f -exec cp {} /tmp/copies/ \;`,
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
		"cp -t.substrate README.md",
		"cp --target-directory=.substrate README.md",
		"curl -so .substrate/VERSION https://example.com/x",
		"git diff --output=substrate-baseline.json",
		"git archive -o substrate-baseline.json HEAD",
		"git restore --staged --worktree .substrate/VERSION",
		"git restore -- --staged .substrate/VERSION",
		"git apply --check --apply .substrate/fix.patch",
		"git commit -m --help",
		"git commit -n",
		"echo x | substrate verify",
		"substrate verify | cat",
		"bash -c 'substrate verify'",
		"substrate restructure --session wrong",
		"substrate checkpoint --session wrong",
		"substrate-engine gate --tighten | cat",
		`TMP="$(pwd)" substrate-engine gate --tighten`,
		`find .substrate -type f -exec mv {} /tmp/copies/ \;`,
		`find .substrate -type f -exec cp README.md {} \;`,
		`echo .substrate/VERSION | xargs -I{} cp README.md {}`,
		`xargs -I{} cp README.md {} < <(echo .substrate/VERSION)`,
		`fd VERSION .substrate -x chmod +x`,
		`tar -xzf a -C . .substrate/VERSION`,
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
		"rm AGENTS.md":                                                         LevelAsk,
		"echo x >> docs/CLAUDE.md":                                             LevelAsk,
		"sed -i s/a/b/ substrate.json":                                         LevelAsk,
		"mv /tmp/new.json substrate.json":                                      LevelAsk,
		"git checkout substrate.json":                                          LevelAsk,
		"rm ci/deploy.yml":                                                     LevelAsk,
		"rm ci/README.md":                                                      LevelAllow,
		"cat ci/deploy.yml":                                                    LevelAllow,
		"rm AGENTS.md substrate-baseline.json":                                 LevelBlock,
		"substrate-engine gate --tighten":                                      LevelAsk,
		"make gate --tighten":                                                  LevelBlock,
		`python3 -c "open('CLAUDE.md','a').write('x')"`:                        LevelAsk,
		`python3.12 -c "open('CLAUDE.md', mode='w')"`:                          LevelAsk,
		`python3 -Bc "p = 'ci/deploy.yml'; open(p, mode='w')"`:                 LevelAsk,
		`uv run python -c "Path('substrate.json').write_text('{}')"`:           LevelAsk,
		`bun -e "await Bun.write('AGENTS.md', 'x')"`:                           LevelAsk,
		`python -c "subprocess.run(['touch','CLAUDE.md'])"`:                    LevelAsk,
		`python -c "subprocess.run(['cat','CLAUDE.md'])"`:                      LevelAllow,
		`python -c "Path('ci/README.md').write_text('x')"`:                     LevelAllow,
		`ruby -pi -e 'gsub(/a/, "b")' CLAUDE.md`:                               LevelAsk,
		`yq -i '.a = 1' ci/deploy.yml`:                                         LevelAsk,
		`git diff --output=CLAUDE.md`:                                          LevelAsk,
		`echo x > "${OUT:-CLAUDE.md}"`:                                         LevelAsk,
		`OUT=notes.md; echo x > "${OUT:-CLAUDE.md}"`:                           LevelAllow,
		`cd sub && echo x > "$(git rev-parse --show-toplevel)/substrate.json"`: LevelAsk,
	}, sessionPayload, ".git/HEAD", "sub/readme.txt")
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
		"python3 -c \"import os; os.remove('secrets/key.pem')\"":                                     LevelBlock,
		`node -e "require('fs').writeFileSync(process.env.OUT, '.env')"`:                             LevelAllow,
		`python3 -c "import os; os.makedirs(os.environ['OUT'], exist_ok=True)"`:                      LevelAllow,
		`node -e "require('fs').writeFileSync('.env.example', '')"`:                                  LevelAllow,
		`node -e "require('fs').writeFileSync('.env.local', '')"`:                                    LevelBlock,
		`python3 -c "shutil.copy('substrate-baseline.json', '/tmp/backup.json')"`:                    LevelAllow,
		`python3 -c "shutil.copy('/tmp/backup.json', 'substrate-baseline.json')"`:                    LevelBlock,
		`python3 -c "html = '<a href=\"x\">.substrate/</a>'"`:                                        LevelAllow,
		"python3 - <<'PY'\nfrom pathlib import Path\np = Path('gen/out.txt')\np.write_text('x')\nPY": LevelBlock,
	}, sessionPayload)
}

func TestWholeCommandGuardDirectoryAndRevisionOperands(t *testing.T) {
	cfg := `{"protected_paths":["migrations/*.sql"],"ask_paths":["deploy/**"],"contracts":[{"name":"c","regen":"true","paths":["src/generated"]}]}`
	guardCases(t, "kit 1.x", cfg, "1.0.0", map[string]Level{
		"cp /tmp/new.ts src/":                                      LevelAllow,
		"cp /tmp/generated src/":                                   LevelBlock,
		"mv /tmp/new.ts src/":                                      LevelAllow,
		"mv src /tmp/old-src":                                      LevelBlock,
		"chmod -R u+w src":                                         LevelBlock,
		"git stash push -- src":                                    LevelBlock,
		"rg -l foo src | xargs sed -i s/foo/bar/":                  LevelAllow,
		`grep -rl 'CLAUDE.md' src | xargs sed -i s/foo/bar/`:       LevelAllow,
		"find src -name '*.pyc' -delete":                           LevelAllow,
		"rm -rf migrations":                                        LevelBlock,
		"rm -rf notes":                                             LevelAllow,
		"rm -rf deploy":                                            LevelAsk,
		"rm -rf .":                                                 LevelBlock,
		"rm -rf ../elsewhere/clone":                                LevelAllow,
		"mv ../elsewhere/clone /tmp/old-clone":                     LevelAllow,
		"rm -rf ../elsewhere/clone/.substrate":                     LevelBlock,
		"chmod -R u+w .":                                           LevelAllow,
		"chown -R 1000:1000 .":                                     LevelAllow,
		"git checkout deploy/fix-tls":                              LevelAllow,
		"git checkout deploy/config.yml":                           LevelAsk,
		"git checkout HEAD~1 deploy/config.yml":                    LevelAsk,
		"git switch deploy/main":                                   LevelAllow,
		"git merge --no-ff deploy/main":                            LevelAllow,
		"git rebase deploy/main":                                   LevelAllow,
		"git checkout -b deploy/main":                              LevelAllow,
		"git worktree add -b deploy/new /tmp/checkout deploy/main": LevelAllow,
		"git worktree add .substrate/worktree deploy/main":         LevelBlock,
		"git cherry-pick deploy/main":                              LevelAllow,
		"git reset --hard deploy/main":                             LevelAllow,
		"jj new deploy/main":                                       LevelAllow,
		"jj edit deploy/main":                                      LevelAllow,
		"jj rebase -d deploy/main":                                 LevelAllow,
		"git ls-files deploy | xargs npx prettier --check":         LevelAllow,
		"git ls-files deploy | xargs npx prettier --write":         LevelAsk,
	}, sessionPayload, "src/generated/out.ts", "migrations/001.sql", "notes/CLAUDE.md", "deploy/config.yml", "../elsewhere/clone/.substrate/VERSION")
}

func TestWholeCommandGuardInlineCode(t *testing.T) {
	cfg := `{"protected_paths":["gen/**",".env"],"ask_paths":["deploy/**"]}`
	python := func(code string) string { return "python3 - <<'PY'\n" + code + "\nPY" }
	cases := map[string]Level{
		python("p=Path('README.md'); p.write_text(p.read_text().replace('gen/old','gen/new'))"):                      LevelAllow,
		python("s=open('README.md').read().replace('AGENTS.md','CLAUDE.md')"):                                        LevelAllow,
		python("print(open('src/a').read().replace('.env','x'))"):                                                    LevelAllow,
		python("open('.gitignore','a').write('.env')"):                                                               LevelAllow,
		python("path='gen/x'; print(path.replace('/','.'))"):                                                         LevelAllow,
		python("print(open('.claude/settings.json').read().replace('a','b'))"):                                       LevelAllow,
		python("import re; re.compile('gen/x').sub('gen/y', s); log.write('gen/x')"):                                 LevelAllow,
		python("d = tmp; open(f'{d}/gen/x','w')"):                                                                    LevelAllow,
		python("import os; os.system('cat gen/x > /tmp/copy')"):                                                      LevelAllow,
		`node -e "const s=require('fs').readFileSync('a.md','utf8').replace('gen/x','gen/y'); /a/.exec('rm gen/x')"`: LevelAllow,
		python("import os; os.system('echo a > gen/x')"):                                                             LevelBlock,
		python("import subprocess; subprocess.run('echo a > gen/x', shell=True)"):                                    LevelBlock,
		python("import subprocess; subprocess.check_call(['rm', 'gen/x'])"):                                          LevelBlock,
		python("open(f'gen/x','w')"):                                                                                 LevelBlock,
		python("open(r'gen/x', mode='a')"):                                                                           LevelBlock,
		python("open('gen/'+'x','w')"):                                                                               LevelBlock,
		python("d='gen'; open(f'{d}/x','w')"):                                                                        LevelBlock,
		python("import io, codecs; codecs.open('gen/x','w')"):                                                        LevelBlock,
		python("open(os.path.join('gen','x'),'w')"):                                                                  LevelBlock,
		python("(Path('gen')/'x').write_text('a')"):                                                                  LevelBlock,
		python("p = Path('gen') / 'x'\nwith p.open('w') as f: pass"):                                                 LevelBlock,
		python("json.dump(d, open('deploy/a.json','w'))"):                                                            LevelAsk,
		python("p = pathlib.Path.home() / '.claude/settings.json'; p.write_text('{}')"):                              LevelAsk,
		python("p = os.path.expanduser('~/.claude/settings.json'); open(p,'w')"):                                     LevelAsk,
		`node -e 'require("child_process").execSync("echo a >gen/x")'`:                                               LevelBlock,
		`node -e 'require("child_process").spawnSync("rm", ["-rf", "gen/x"])'`:                                       LevelBlock,
		`node -e "const os=require('os'); require('fs').writeFileSync(os.homedir()+'/.claude/settings.json','')"`:    LevelAsk,
		`awk 'BEGIN{system("echo a >gen/x")}'`:                                                                       LevelBlock,
		`awk 'BEGIN{print "a" > "gen/x"}'`:                                                                           LevelBlock,
		`perl -e 'open(F,">gen/x")'`:                                                                                 LevelBlock,
		`perl -e 'open F, ">>gen/x"'`:                                                                                LevelBlock,
		`perl -e 'open(my $f, ">", "gen/x")'`:                                                                        LevelBlock,
		`perl -e 'unlink "gen/x"'`:                                                                                   LevelBlock,
		`perl -e 'open(F,"<gen/x")'`:                                                                                 LevelAllow,
		`lua -e 'io.open("gen/x","w")'`:                                                                              LevelBlock,
		`HOME=/tmp/h bash -c 'echo {} > ~/.claude/settings.json'`:                                                    LevelAllow,
		`env HOME=/tmp/h bash -c 'echo {} > ~/.claude/settings.json'`:                                                LevelAllow,
		`T=$(mktemp -d); env HOME="$T/h" bash -c 'echo {} > ~/.claude/settings.json'`:                                LevelAllow,
		`X=$(cat where); env HOME="$X" bash -c 'echo {} > ~/.claude/settings.json'`:                                  LevelAsk,
		`X=$(cat where); HOME="$X" bash -c 'echo {} > ~/.claude/settings.json'`:                                      LevelAsk,
		python("import subprocess as sp; sp.run(['rm', 'gen/x'])"):                                                   LevelBlock,
		`node -e 'require("child_process").execFileSync("rm", ["gen/x"])'`:                                           LevelBlock,
		`bash -c 'echo {} > ~/.claude/settings.json'`:                                                                LevelAsk,
	}
	guardCases(t, "kit 1.x", cfg, "1.0.0", cases, sessionPayload, "gen/x", "deploy/a.json")
}

func TestWholeCommandGuardStaysFast(t *testing.T) {
	text := strings.Repeat("a line that names docs/guide.md and gen/x\n", 3000)
	nested := "x"
	for range 200 {
		nested = `${a:-"` + nested + `"}`
	}
	for name, cmd := range map[string]string{
		"long text": "python3 - <<'PY'\ntext='''" + text + "'''\nopen('docs/a.md','w').write(text)\nPY",
		"defaults":  `echo "` + nested + `"`,
		"doubling":  "python3 - <<'PY'\na='x'\n" + strings.Repeat("a=a+a\n", 40) + "open(a,'w')\nPY",
	} {
		start := time.Now()
		judgeShell(Input{Command: cmd, RepoRoot: t.TempDir(), HookEvent: "PreToolUse"}, nil)
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("%s took %s", name, took)
		}
	}
}

func TestWholeCommandGuardTemporaryFolders(t *testing.T) {
	guardCases(t, "kit 1.x", `{}`, "1.0.0", map[string]Level{
		`d=$(mktemp -d); git -C "$d" init -q && git -C $d add -A && git -C "$d" -c user.name=x commit -qm base`:         LevelAllow,
		`d=$(mktemp -d); git -C "$d/repo" commit -qm base`:                                                              LevelAllow,
		`d=$(mktemp -d) && (cd "$d" && for m in a b; do (cd "$m" && echo x > CLAUDE.md); done)`:                         LevelAllow,
		`d=$(mktemp -d); r="$d/repo"; cd "$r" && echo x > CLAUDE.md`:                                                    LevelAllow,
		`export HOME=$(mktemp -d); cp a.sh ~/.claude/hooks/substrate-launch.sh; echo x > "$HOME/.claude/settings.json"`: LevelAllow,
		`export HOME=/tmp/sandbox/home; echo x > ~/.claude/settings.json`:                                               LevelAllow,
		`echo x > ~/.claude/settings.json`:                                                                              LevelAsk,
		`rsync -a --exclude .substrate --exclude=/CLAUDE.md --exclude substrate-baseline.json ./ sub/`:                  LevelAllow,
		`rsync -a ./ /tmp/scratch-copy/`:                                                                                LevelAllow,
		`rsync -a ./ sub/`:                                                                                              LevelBlock,
		`d=$(mktemp -d); git -C "$d" status; git commit -qm x`:                                                          LevelBlock,
		`d=$(mktemp -d); git -C "$d" --work-tree=. checkout HEAD~1 -- substrate-baseline.json`:                          LevelAllow,
		`git -C "$unknown" commit -qm x`:                                                                                LevelBlock,
	}, sessionPayload)
}

func TestWholeCommandGuardKeepsNewAbsoluteDirectory(t *testing.T) {
	newDir := filepath.Join(t.TempDir(), "new")
	guardCases(t, "kit 1.x", `{}`, "1.0.0", map[string]Level{
		`mkdir -p '` + newDir + `' && cd '` + newDir + `' && echo x > CLAUDE.md`: LevelAllow,
		`cd '` + newDir + `'; echo x > CLAUDE.md`:                                LevelAsk,
		`! cd '` + newDir + `' && echo x > CLAUDE.md`:                            LevelAsk,
		`cd '` + newDir + `' && echo x > notes.md; echo x > CLAUDE.md`:           LevelAsk,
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

func TestWholeCommandGuardGlobBudget(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, "tree/branch/notes.md", "")
	const command = "rm tree/*/substrate-base*.json"
	list, ok := parseShell(command)
	if !ok {
		t.Fatal("cannot parse fixture command")
	}
	for _, c := range []struct {
		budget int
		want   Level
	}{
		{maxDirectoryEntries, LevelAllow},
		{1, LevelBlock},
	} {
		in := Input{RepoRoot: root, Cwd: root, Command: command}
		j := newJudge(nil, root)
		j.scanEntries = c.budget
		j.list(list, j.begin(root))
		if got := wholeCommandDecision(in, nil, j); got.Level != c.want {
			t.Errorf("budget %d: verdict %v, want %v", c.budget, got, c.want)
		}
	}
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
