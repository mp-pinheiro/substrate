package policy

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/bashglob"
	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

const (
	guardInstalled = "installed guard"
	guardSettings  = "guard settings"
)

type guardFile struct {
	pattern string
	level   Level
}

var (
	guardHomeFiles = []guardFile{
		{".claude/hooks/substrate-launch.sh", LevelBlock},
		{".omp/*extensions/substrate-quality", LevelBlock},
		{".omp/*extensions/substrate-quality.ts", LevelBlock},
		{".omp/*extensions/substrate-quality/*", LevelBlock},
		{".local/bin/substrate-engine", LevelBlock},
		{".claude/settings.json", LevelAsk},
		{".claude/settings.local.json", LevelAsk},
		{".omp/agent/config.yml", LevelAsk},
		{".omp/profiles/*/agent/config.yml", LevelAsk},
	}
	guardRepositoryFiles = []guardFile{
		{"/.claude/settings.json", LevelAsk},
		{"/.claude/settings.local.json", LevelAsk},
		{"*/.claude/settings.json", LevelAsk},
		{"*/.claude/settings.local.json", LevelAsk},
		{"/.omp/config.yml", LevelAsk},
	}
	reGuardMention = lazyre.MustCompile(`\.claude/(?:hooks/substrate-launch\.sh|settings(?:\.local)?\.json)` +
		`|\.omp/(?:[^\s'"]*extensions/substrate-quality|(?:agent/|profiles/[^\s'"]+/agent/)?config\.yml)`)
	reCodeWrite = lazyre.MustCompile(`\bopen\s*\([^;\n]*['"](?:[wax]b?|r\+)['"]|\b(?:write|dump|unlink|remove|rename|replace|truncate|rmtree|rm|copy|move|symlink|chmod)\w*\s*\(`)
)

func belowHome(path string) (string, bool) {
	home := os.Getenv("HOME")
	if home == "" {
		return "", false
	}
	if rest, ok := strings.CutPrefix(path, home+"/"); ok {
		return rest, true
	}
	resolved, err := filepath.EvalSymlinks(home)
	if err != nil {
		return "", false
	}
	return strings.CutPrefix(path, resolved+"/")
}

func guardFinding(path string) *finding {
	name, files := "/"+path, guardRepositoryFiles
	if filepath.IsAbs(path) {
		if running, err := os.Executable(); err == nil && running == path {
			return &finding{level: LevelBlock, path: path, label: guardInstalled}
		}
		rest, ok := belowHome(path)
		if !ok {
			return nil
		}
		name, files = rest, guardHomeFiles
	}
	for _, file := range files {
		if !bashglob.Match(file.pattern, name) {
			continue
		}
		label := guardSettings
		if file.level == LevelBlock {
			label = guardInstalled
		}
		return &finding{level: file.level, path: path, label: label}
	}
	return nil
}

func guardWriteDecision(repoRoot, path string) Decision {
	f := guardFinding(path)
	if f == nil && !filepath.IsAbs(path) {
		f = guardFinding(filepath.Join(repoRoot, path))
	}
	switch {
	case f == nil:
		return allow()
	case f.level == LevelBlock:
		return block("blocked: %s is part of Substrate's installed guard, and only its installer changes it; the user can run substrate bootstrap\n", path)
	default:
		return ask("%s can switch off the hooks that run Substrate. Approve only after reviewing the change.", path)
	}
}

func guardDirectory(dir string) bool {
	rest, ok := belowHome(dir + "/")
	return ok && (strings.HasPrefix(rest, ".claude/") || strings.HasPrefix(rest, ".omp/") || rest == ".local/bin/")
}

func (j *judge) guardRemoval(name string, args []shArg, env *shEnv) {
	if name == "mv" && len(args) > 0 {
		args = args[:len(args)-1]
	} else if name != "rm" {
		return
	}
	for _, arg := range args {
		if !arg.val.static {
			continue
		}
		for _, value := range arg.val.values {
			abs, ok := env.abs(value)
			if !ok {
				continue
			}
			for _, installed := range [...]string{"/.claude/hooks/substrate-launch.sh", "/.omp/agent/extensions/substrate-quality.ts"} {
				if file := j.home + installed; strings.HasPrefix(file, strings.TrimSuffix(abs, "/")+"/") {
					if _, err := os.Lstat(file); err == nil {
						j.add(&finding{level: LevelBlock, path: file, label: guardInstalled})
					}
				}
			}
		}
	}
}

func guardCode(code string) *finding {
	mention := reGuardMention.FindString(code)
	if mention == "" || !reCodeWrite.MatchString(code) {
		return nil
	}
	return &finding{level: LevelAsk, path: mention, label: guardSettings}
}
