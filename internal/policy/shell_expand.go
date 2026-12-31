package policy

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/bashglob"
	"github.com/mp-pinheiro/substrate/internal/config"
)

type cwdState int

const (
	cwdUnknown cwdState = iota
	cwdKnown
	cwdOutside
)

const (
	maxWordValues  = 64
	maxGlobMatches = 4096
	baselineName   = "substrate-baseline.json"
	kitDirName     = ".substrate"
	policyFileName = "substrate.json"
)

type finding struct {
	level    Level
	path     string
	label    string
	redirect bool
}

type shEnv struct {
	vars    map[string][]string
	outside map[string]bool
	tainted map[string]*finding
	cwd     string
	state   cwdState
}

func newShEnv(cwd string) *shEnv {
	env := &shEnv{vars: map[string][]string{}, outside: map[string]bool{}, tainted: map[string]*finding{}}
	if info, err := os.Stat(cwd); cwd != "" && filepath.IsAbs(cwd) && err == nil && info.IsDir() {
		env.cwd, env.state = filepath.Clean(cwd), cwdKnown
	}
	return env
}

func (e *shEnv) clone() *shEnv {
	c := &shEnv{vars: make(map[string][]string, len(e.vars)), outside: make(map[string]bool, len(e.outside)), tainted: make(map[string]*finding, len(e.tainted)), cwd: e.cwd, state: e.state}
	for k, v := range e.vars {
		c.vars[k] = v
	}
	for k, v := range e.outside {
		c.outside[k] = v
	}
	for k, v := range e.tainted {
		c.tainted[k] = v
	}
	return c
}

func (e *shEnv) forget(name string) {
	delete(e.vars, name)
	delete(e.outside, name)
	delete(e.tainted, name)
}

func (e *shEnv) abs(value string) (string, bool) {
	switch {
	case filepath.IsAbs(value):
		return filepath.Clean(value), true
	case e.state == cwdKnown:
		return filepath.Join(e.cwd, value), true
	}
	return "", false
}

type wordValue struct {
	values  []string
	static  bool
	outside bool
	glob    bool
	taint   *finding
	substs  []string
	text    string
}

func (v *wordValue) appendAll(options []string) {
	if len(options) == 0 || len(v.values)*len(options) > maxWordValues {
		v.static = false
		return
	}
	next := make([]string, 0, len(v.values)*len(options))
	for _, head := range v.values {
		for _, tail := range options {
			next = append(next, head+tail)
		}
	}
	v.values = next
}

func (j *judge) resolve(w shWord, env *shEnv) wordValue {
	v := wordValue{values: []string{""}, static: true}
	var text strings.Builder
	for i, part := range w.parts {
		switch part.kind {
		case partLiteral:
			text.WriteString(part.text)
			lit := part.text
			if part.quoted {
				v.appendAll([]string{lit})
				continue
			}
			if i == 0 && j.home != "" && (lit == "~" || strings.HasPrefix(lit, "~/")) {
				lit = j.home + lit[1:]
			}
			if strings.ContainsAny(lit, "*?[") {
				v.glob = true
			}
			v.appendAll(braceExpand(lit))
		case partVar:
			text.WriteString("$" + part.text)
			if f := env.tainted[part.text]; f != nil && w.soleExpansion() != nil {
				v.taint = f
			}
			switch {
			case part.text == "PWD" && env.state == cwdKnown:
				v.appendAll([]string{env.cwd})
			case part.text == "HOME" && j.home != "":
				v.appendAll([]string{j.home})
			case len(env.vars[part.text]) > 0:
				v.appendAll(env.vars[part.text])
			default:
				v.static = false
				v.outside = v.outside || (i == 0 && env.outside[part.text])
			}
		case partSubst:
			text.WriteString(part.text)
			v.substs = append(v.substs, part.text)
			if strings.TrimSpace(part.text) == "pwd" && env.state == cwdKnown {
				v.appendAll([]string{env.cwd})
			} else {
				v.static = false
			}
		}
	}
	v.text = text.String()
	return v
}

func braceExpand(lit string) []string {
	open := strings.IndexByte(lit, '{')
	if open < 0 {
		return []string{lit}
	}
	depth, closeAt := 0, -1
	var commas []int
	for i := open; i < len(lit) && closeAt < 0; i++ {
		switch lit[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				closeAt = i
			}
		case ',':
			if depth == 1 {
				commas = append(commas, i)
			}
		}
	}
	if closeAt < 0 || len(commas) == 0 {
		return []string{lit}
	}
	if len(commas) >= maxWordValues {
		return []string{lit}
	}
	var out []string
	start := open + 1
	tails := braceExpand(lit[closeAt+1:])
	for _, end := range append(commas, closeAt) {
		mids := braceExpand(lit[start:end])
		if len(out)+len(tails)*len(mids) > maxWordValues {
			return []string{lit}
		}
		for _, tail := range tails {
			for _, mid := range mids {
				out = append(out, lit[:open]+mid+tail)
			}
		}
		start = end + 1
	}
	return out
}

func (j *judge) classifyWord(v wordValue, env *shEnv) *finding {
	if v.taint != nil {
		return v.taint
	}
	if !v.static {
		return nil
	}
	for _, value := range v.values {
		if f := j.classifyValue(value, v.glob, env); f != nil {
			return f
		}
	}
	return nil
}

func (j *judge) classifyValue(value string, glob bool, env *shEnv) *finding {
	if value == "" {
		return nil
	}
	abs := ""
	switch {
	case filepath.IsAbs(value):
		abs = filepath.Clean(value)
	case env.state == cwdKnown:
		abs = filepath.Join(env.cwd, value)
	case env.state == cwdOutside:
		return nil
	case glob:
		return j.classifyGlobText(value)
	default:
		return j.classifyText(value)
	}
	if !glob || !strings.ContainsAny(abs, "*?[") {
		return j.classifyAbs(abs, strings.HasSuffix(value, "/"))
	}
	pattern := strings.ReplaceAll(abs, "**", "*")
	if dir := filepath.Dir(pattern[:strings.IndexAny(pattern, "*?[")] + "x"); !j.dirReaches(dir) && !guardDirectory(dir) {
		return nil
	}
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil
	}
	for i, match := range matches {
		if i >= maxGlobMatches {
			break
		}
		if hiddenFromGlob(pattern, match) {
			continue
		}
		if f := j.classifyAbs(match, false); f != nil {
			return f
		}
	}
	return nil
}

func (j *judge) classifyAbs(abs string, dirHint bool) *finding {
	var guard *finding
	for _, candidate := range [2]string{abs, j.realPath(abs)} {
		if guard == nil {
			guard = guardFinding(candidate)
		}
		if guard != nil && guard.level == LevelBlock {
			return guard
		}
		root, own := j.governedRoot(candidate)
		if root == "" || root == candidate {
			continue
		}
		rel, err := filepath.Rel(root, candidate)
		if err != nil {
			continue
		}
		cfg := j.cfg
		if j.bash != nil {
			cfg = j.bash.use(root)
		} else if !own {
			cfg = nil
		}
		dir := dirHint
		if !dir && cfg != nil && cfg.Present {
			info, statErr := os.Stat(candidate)
			dir = statErr == nil && info.IsDir()
		}
		if f := classifyRel(rel, cfg, dir); f != nil {
			return f
		}
	}
	return guard
}

func (j *judge) realPath(abs string) string {
	dir := filepath.Dir(abs)
	resolvedDir, seen := j.dirs[dir]
	if !seen {
		var ok bool
		if resolvedDir, ok = readlinkF(dir); !ok {
			resolvedDir = dir
		}
		j.dirs[dir] = resolvedDir
	}
	leaf := filepath.Join(resolvedDir, filepath.Base(abs))
	if info, err := os.Lstat(leaf); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if resolved, ok := readlinkF(leaf); ok {
			return resolved
		}
	}
	return leaf
}

func (j *judge) governedRoot(path string) (string, bool) {
	if j.bash != nil {
		if root := j.bash.root(filepath.Dir(path)); root != nil {
			if rel, err := filepath.Rel(root.path, path); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
				return root.path, true
			}
		}
		return "", false
	}
	if j.repoRoot != "" && (path == j.repoRoot || strings.HasPrefix(path, j.repoRoot+"/")) {
		return j.repoRoot, true
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		known, seen := j.roots[dir]
		if !seen {
			_, err := os.Stat(filepath.Join(dir, kitDirName, "VERSION"))
			known = err == nil
			j.roots[dir] = known
		}
		if known {
			return dir, false
		}
		if dir == filepath.Dir(dir) {
			return "", false
		}
	}
}

func hasKitComponent(rel string) bool {
	return rel == kitDirName || strings.HasPrefix(rel, kitDirName+"/") ||
		strings.HasSuffix(rel, "/"+kitDirName) || strings.Contains(rel, "/"+kitDirName+"/")
}

func classifyRel(rel string, cfg *config.Config, dir bool) *finding {
	base := filepath.Base(rel)
	switch {
	case hasKitComponent(rel):
		return &finding{level: LevelBlock, path: rel, label: "vendored kit"}
	case base == baselineName:
		return &finding{level: LevelBlock, path: rel, label: "baseline"}
	}
	listed := cfg != nil && cfg.Present
	probes := []string{rel}
	if dir {
		probes = append(probes, rel+"/")
	}
	if listed {
		for _, probe := range probes {
			if cfg.Protects(probe) {
				return &finding{level: LevelBlock, path: rel, label: "protected_paths"}
			}
		}
		for _, c := range cfg.Contracts {
			if c.MatchOutput(dir, rel) != "" {
				return &finding{level: LevelBlock, path: rel, label: "contract"}
			}
		}
	}
	if f := builtInAsk(rel, base); f != nil {
		return f
	}
	if listed {
		for _, probe := range probes {
			if cfg.Asks(probe) {
				return &finding{level: LevelAsk, path: rel, label: "ask_paths"}
			}
			if cfg.VerifierAsks != nil && cfg.VerifierAsks(probe) {
				return &finding{level: LevelAsk, path: rel, label: "verifier configuration"}
			}
		}
	}
	return nil
}

func builtInAsk(rel, base string) *finding {
	for _, name := range agentInstructionFiles {
		if base == name {
			return &finding{level: LevelAsk, path: rel, label: "instructions"}
		}
	}
	if rel == policyFileName {
		return &finding{level: LevelAsk, path: rel, label: "policy"}
	}
	return guardFinding(rel)
}

func (j *judge) classifyText(value string) *finding {
	rel := strings.TrimPrefix(filepath.Clean(value), "./")
	for strings.HasPrefix(rel, "../") {
		rel = rel[3:]
	}
	cfg := j.cfg
	if j.bash != nil {
		root := j.bash.target
		if root == nil {
			root = j.bash.defaultRoot
		}
		cfg = j.bash.activate(root)
	}
	if f := classifyRel(rel, cfg, strings.HasSuffix(value, "/")); f != nil {
		return f
	}
	if filepath.Base(rel) == policyFileName {
		return &finding{level: LevelAsk, path: rel, label: "policy"}
	}
	if cfg == nil || !cfg.Present {
		return nil
	}
	for _, g := range cfg.ProtectedPaths {
		if lit := literalPrefix(g); lit != "" && strings.Contains(value, lit) {
			return &finding{level: LevelBlock, path: lit, label: "protected_paths"}
		}
	}
	for _, g := range cfg.AskPaths {
		if lit := literalPrefix(g); lit != "" && strings.Contains(value, lit) {
			return &finding{level: LevelAsk, path: lit, label: "ask_paths"}
		}
	}
	return nil
}

func (j *judge) classifyGlobText(pattern string) *finding {
	base := filepath.Base(pattern)
	for _, component := range strings.Split(filepath.Dir(pattern), "/") {
		if globNames(component, kitDirName) {
			return &finding{level: LevelBlock, path: pattern, label: "vendored kit"}
		}
	}
	if globNames(base, kitDirName) {
		return &finding{level: LevelBlock, path: pattern, label: "vendored kit"}
	}
	if globNames(base, baselineName) {
		return &finding{level: LevelBlock, path: pattern, label: "baseline"}
	}
	for _, name := range agentInstructionFiles {
		if globNames(base, name) {
			return &finding{level: LevelAsk, path: pattern, label: "instructions"}
		}
	}
	if globNames(base, policyFileName) {
		return &finding{level: LevelAsk, path: pattern, label: "policy"}
	}
	return nil
}

func globNames(pattern, name string) bool {
	if !bashglob.Match(pattern, name) {
		return false
	}
	run := 0
	for i := range len(pattern) {
		if strings.IndexByte("*?[]", pattern[i]) >= 0 {
			run = 0
			continue
		}
		run++
		if run >= 5 && strings.Contains(name, pattern[i-run+1:i+1]) {
			return true
		}
	}
	return false
}
