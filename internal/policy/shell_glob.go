package policy

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
)

const maxDirectoryEntries = 20_000

type shellGlob struct {
	pattern string
	effect  pathEffect
}

func preferFinding(a, b *finding) *finding {
	if a == nil || b != nil && b.level > a.level {
		return b
	}
	return a
}

func (j *judge) classifyGlob(pattern string, effect pathEffect) *finding {
	key := shellGlob{pattern, effect}
	if f, ok := j.globs[key]; ok {
		return f
	}
	if j.globs == nil {
		j.globs = make(map[shellGlob]*finding)
	}
	wild := strings.IndexAny(pattern, "*?[")
	split := strings.LastIndexByte(pattern[:wild], '/') + 1
	dir := filepath.Clean(pattern[:split])
	if !j.dirReaches(dir) && !guardDirectory(dir) {
		j.globs[key] = nil
		return nil
	}
	parts := strings.Split(pattern[split:], "/")
	for _, part := range parts {
		if _, err := filepath.Match(part, ""); err != nil {
			j.globs[key] = nil
			return nil
		}
	}
	var found *finding
	matched := 0
	stopped, limited := j.walkGlob(dir, parts, func(path string) bool {
		matched++
		if effect == writeTree {
			found = preferFinding(found, j.classifyTree(path, false))
		} else {
			found = preferFinding(found, j.classifyAbs(path, false, effect == writePathspec))
		}
		return matched == maxGlobMatches || found != nil && found.level == LevelBlock
	})
	if limited || stopped && matched == maxGlobMatches {
		found = preferFinding(found, j.classifyGlobText(pattern))
	}
	j.globs[key] = found
	return found
}

func (j *judge) walkGlob(dir string, parts []string, visit func(string) bool) (stop, limited bool) {
	part := parts[0]
	if !strings.ContainsAny(part, "*?[") {
		path := filepath.Join(dir, part)
		info, err := os.Lstat(path)
		if err != nil {
			return false, false
		}
		if len(parts) == 1 {
			return visit(path), false
		}
		if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return j.walkGlob(path, parts[1:], visit)
		}
		return false, false
	}
	return j.walkChildren(dir, func(entry os.DirEntry) (bool, bool) {
		name := entry.Name()
		if name[0] == '.' && part[0] != '.' {
			return false, false
		}
		if matched, _ := filepath.Match(part, name); !matched {
			return false, false
		}
		if len(parts) == 1 {
			return visit(filepath.Join(dir, name)), false
		}
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			return j.walkGlob(filepath.Join(dir, name), parts[1:], visit)
		}
		return false, false
	})
}

func (j *judge) walkChildren(dir string, visit func(os.DirEntry) (bool, bool)) (stop, limited bool) {
	if j.scanEntries == 0 {
		return false, true
	}
	f, err := os.Open(dir)
	if err != nil {
		return false, false
	}
	defer func() { _ = f.Close() }()
	for j.scanEntries > 0 {
		entries, err := f.ReadDir(min(j.scanEntries, 128))
		j.scanEntries -= len(entries)
		for _, entry := range entries {
			stopped, childLimited := visit(entry)
			limited = limited || childLimited
			if stopped {
				return true, limited
			}
		}
		if err != nil {
			return false, limited
		}
	}
	return false, true
}

func (j *judge) ownRoot() string {
	if j.bash == nil {
		return j.repoRoot
	}
	if j.bash.defaultRoot == nil {
		return ""
	}
	return j.bash.defaultRoot.path
}

func (j *judge) classifyTree(abs string, dirHint bool) *finding {
	found := j.classifyAbs(abs, dirHint, true)
	if found != nil && found.level == LevelBlock {
		return found
	}
	if own := j.ownRoot(); own != "" && strings.HasPrefix(own+"/", strings.TrimSuffix(abs, "/")+"/") {
		return &finding{level: LevelBlock, path: kitDirName, label: "vendored kit"}
	}
	root, _ := j.governedRoot(filepath.Join(abs, "x"))
	if root == "" || root == abs {
		return found
	}
	cfg := j.cfg
	if j.bash != nil {
		cfg = j.bash.use(root)
	} else if root != j.repoRoot {
		cfg = nil
	}
	if cfg == nil || !cfg.Present {
		return found
	}
	holds := func(patterns []string, rules []config.PathRule) bool {
		for _, rule := range rules {
			patterns = append(patterns[:len(patterns):len(patterns)], rule.Match)
		}
		for _, pattern := range patterns {
			dir := filepath.Join(root, filepath.Dir(literalPrefix(pattern)+"x"))
			if strings.HasPrefix(dir+"/", abs+"/") {
				if _, err := os.Lstat(dir); err == nil {
					return true
				}
			}
		}
		return false
	}
	rel := strings.TrimPrefix(abs, root+"/")
	switch {
	case holds(cfg.ProtectedPaths, cfg.ProtectedRules):
		return &finding{level: LevelBlock, path: rel, label: "protected_paths"}
	case found == nil && holds(cfg.AskPaths, cfg.AskRules):
		return &finding{level: LevelAsk, path: rel, label: "ask_paths"}
	}
	return found
}
