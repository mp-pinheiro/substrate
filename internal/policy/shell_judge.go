package policy

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
)

const maxNestDepth = 8

type shArg struct {
	word shWord
	val  wordValue
}

type judge struct {
	cfg            *config.Config
	repoRoot       string
	home           string
	roots          map[string]bool
	dirs           map[string]string
	findings       []*finding
	produced       *finding
	sanctioned     int
	others         int
	targets        map[*config.Config][]codeTarget
	depth          int
	baselineUpdate bool
	vcsDecision    Decision
	bash           *bashJudgment

	checkpointSessions   []string
	checkpointCalls      int
	checkpointUnresolved bool
	appended             int
	unsafe               int
	start                string
}

func newJudge(cfg *config.Config, repoRoot string) *judge {
	return &judge{cfg: cfg, repoRoot: repoRoot, home: os.Getenv("HOME"), roots: map[string]bool{}, dirs: map[string]string{}}
}

func judgeShell(in Input, cfg *config.Config) *judge {
	list, ok := parseShell(in.Command)
	if !ok {
		return nil
	}
	j := newJudge(cfg, in.RepoRoot)
	j.list(list, j.begin(EffectiveCwd(in.RepoRoot, in.Cwd)))
	return j
}

func (j *judge) begin(cwd string) *shEnv {
	env := newShEnv(cwd)
	j.start = env.cwd
	return env
}

func SanctionedSubstrateCommand(cmd string, cfg *config.Config, repoRoot, cwd string) bool {
	list, ok := parseShell(cmd)
	if !ok {
		return false
	}
	j := newJudge(cfg, repoRoot)
	j.list(list, newShEnv(cwd))
	return len(j.findings) == 0 && j.sanctioned > 0 && j.others == 0
}

func (j *judge) add(f *finding) {
	if f != nil {
		j.findings = append(j.findings, f)
	}
}

func (j *judge) nested(src string, env *shEnv) *finding {
	list, ok := parseShell(src)
	if !ok || j.depth >= maxNestDepth {
		j.add(opaque(src, j.shellConfig(env)))
		return nil
	}
	saved := j.produced
	j.produced = nil
	j.depth++
	j.list(list, env)
	j.depth--
	produced := j.produced
	j.produced = saved
	return produced
}

func (j *judge) list(l *shList, env *shEnv) {
	for _, p := range l.pipelines {
		var upstream *finding
		var upstreamText strings.Builder
		cwd, state := env.cwd, env.state
		isolate := p.background || len(p.cmds) > 1
		for _, c := range p.cmds {
			produced, text := j.command(c, env, upstream, upstreamText.String())
			if isolate {
				env.cwd, env.state = cwd, state
			}
			if produced != nil {
				upstream = produced
			}
			upstreamText.WriteString(text)
		}
	}
}

func (j *judge) resolveArg(w shWord, env *shEnv) shArg {
	v := j.resolve(w, env)
	for _, src := range v.substs {
		if produced := j.nested(src, env.clone()); produced != nil && w.soleExpansion() != nil {
			v.taint = produced
		}
	}
	return shArg{word: w, val: v}
}

func (j *judge) command(c *shCommand, env *shEnv, upstream *finding, upstreamText string) (*finding, string) {
	for _, r := range c.redirects {
		j.redirect(r, env)
	}
	if c.group != nil {
		scope := env
		if c.subshell {
			scope = env.clone()
		}
		if c.function {
			j.unsafe++
		}
		j.list(c.group, scope)
		return nil, ""
	}
	if c.loopVar != "" {
		j.bind(c.loopVar, c.loopWords, env)
		return nil, ""
	}
	if len(c.words) == 0 {
		if len(c.assigns) > 0 {
			j.unsafe++
		}
		for _, a := range c.assigns {
			j.assign(a, env)
		}
		return nil, ""
	}
	for _, a := range c.assigns {
		j.resolveArg(a.value, env)
	}
	argv := make([]shArg, len(c.words))
	var text strings.Builder
	for i, w := range c.words {
		argv[i] = j.resolveArg(w, env)
		text.WriteString(argv[i].val.text)
		text.WriteByte(' ')
	}
	unwrapped, scope := unwrapCommand(argv, env)
	if len(c.assigns) > 0 || len(unwrapped) != len(argv) || &unwrapped[0] != &argv[0] {
		j.unsafe++
	} else if !helpSafeProgram(argv, func() bool { return j.gitStatusHere(env) }) {
		j.unsafe++
	}
	if len(unwrapped) == 0 {
		return nil, text.String()
	}
	return j.program(c, unwrapped, scope, upstream, upstreamText), text.String()
}

func (j *judge) assign(a shAssign, env *shEnv) {
	env.forget(a.name)
	if a.array != nil {
		j.bind(a.name, a.array, env)
		return
	}
	arg := j.resolveArg(a.value, env)
	switch {
	case arg.val.taint != nil:
		env.tainted[a.name] = arg.val.taint
	case arg.val.static:
		env.vars[a.name] = arg.val.values
	case arg.val.outside || isMktemp(a.value):
		env.outside[a.name] = true
	}
}

func isMktemp(w shWord) bool {
	sole := w.soleExpansion()
	return sole != nil && sole.kind == partSubst && strings.HasPrefix(strings.TrimSpace(sole.text), "mktemp")
}

func (j *judge) bind(name string, words []shWord, env *shEnv) {
	env.forget(name)
	var values []string
	var governed *finding
	literal := true
	for _, w := range words {
		arg := j.resolveArg(w, env)
		if f := j.classifyWord(arg.val, env); f != nil && governed == nil {
			governed = f
		}
		if !arg.val.static || arg.val.glob || arg.val.taint != nil {
			literal = false
			continue
		}
		values = append(values, arg.val.values...)
	}
	switch {
	case literal && len(values) > 0 && len(values) <= maxWordValues:
		env.vars[name] = values
	case governed != nil:
		env.tainted[name] = governed
	}
}

func (j *judge) redirect(r shRedirect, env *shEnv) {
	switch r.op {
	case "<<", "<<-":
		if !r.literal {
			j.heredocSubstitutions(r.body, env)
		}
		return
	case "<", "<<<", "<&":
		j.resolveArg(r.target, env)
		return
	}
	arg := j.resolveArg(r.target, env)
	if target := arg.val.first(); r.op == ">&" && (target == "-" || strings.Trim(target, "0123456789") == "") {
		return
	}
	if !arg.val.static {
		j.others++
	}
	if f := j.classifyWord(arg.val, env); f != nil {
		j.add(&finding{level: f.level, path: f.path, label: f.label, redirect: true})
	}
}

func (j *judge) heredocSubstitutions(body string, env *shEnv) {
	lx := &shLexer{src: body + `"`}
	var w shWord
	lx.doubleQuoted(&w)
	if lx.failed {
		return
	}
	j.resolveArg(w, env)
}

func (j *judge) stdinText(c *shCommand, env *shEnv) (string, bool) {
	for _, r := range c.redirects {
		switch r.op {
		case "<<", "<<-":
			return r.body, true
		case "<<<":
			return j.resolve(r.target, env).first(), true
		}
	}
	return "", false
}

func (j *judge) program(c *shCommand, argv []shArg, env *shEnv, upstream *finding, upstreamText string) *finding {
	j.checkpointUnresolved = j.checkpointUnresolved || hiddenCheckpoint(argv)
	name := programName(argv[0].val)
	if j.bash != nil && env.state == cwdKnown && name != "git" && name != "jj" &&
		name != "cd" && name != "pushd" && name != "popd" && name != "eval" && !shShells()[name] {
		j.bash.record(j.bash.root(env.cwd))
	}
	args := argv[1:]
	flat := make([]string, len(args))
	for i, a := range args {
		flat[i] = a.val.first()
	}
	switch {
	case name == "substrate" || name == "substrate-engine":
		j.sanctioned++
	case name == "cd" || shAssignWords()[name] || readOnlyCommand(argv) || (name == "tee" && allStatic(args)):
	default:
		j.others++
	}
	switch {
	case name == "cd" || name == "pushd":
		j.chdir(flat, env)
	case name == "popd":
		env.state = cwdUnknown
	case shAssignWords()[name]:
		for _, a := range args {
			if varName, value, ok := splitAssign(a.word); ok {
				j.assign(shAssign{name: varName, value: value}, env)
			}
		}
	case name == "read" || name == "mapfile" || name == "readarray":
		for _, target := range operandsOf(flat) {
			env.forget(target)
			if upstream != nil {
				env.tainted[target] = upstream
			}
		}
	case name == "eval":
		j.nested(strings.Join(flat, " "), env)
	case name == "trap" && len(flat) > 0:
		j.nested(flat[0], env.clone())
	case shShells()[name]:
		j.shell(c, args, flat, env, upstreamText)
	case name == "source" || name == ".":
		if len(args) > 1 {
			j.operands(args[1:], env, true)
		}
	case shInlineCode[name] != nil:
		j.interpreter(c, name, args, flat, env, upstreamText)
	case name == "xargs" || name == "parallel":
		if rest, scope := wrappedCommand(args, env); len(rest) > 0 && !readOnlyCommand(rest) {
			j.add(upstream)
			j.appended++
			j.program(c, rest, scope, nil, "")
			j.appended--
		}
	case name == "find" || name == "fd":
		return j.find(args, flat, env)
	case name == "sed":
		if sedInPlace(flat) {
			j.operands(sedFileOperands(args), env, false)
		}
	case name == "awk" || name == "gawk" || name == "mawk":
		j.awk(args, flat, env)
	case name == "git" || name == "jj":
		return j.vcs(name, args, flat, env)
	case name == "tar":
		j.tar(args, flat, env)
	case name == "dd":
		j.operands(args, env, false)
	case name == "substrate" || name == "substrate-engine":
		switch {
		case len(args) == 0:
		case !shellExact(args[0]):
			j.checkpointUnresolved = j.checkpointUnresolved || mayNameCheckpoint(args[0])
		case flat[0] == "checkpoint":
			j.checkpoint(argv)
		}
		if name == "substrate" && len(flat) > 0 && flat[0] == "baseline" && (len(flat) == 1 || containsString(flat[1:], "--update")) {
			j.baselineUpdate = true
		}
		if name == "substrate-engine" && len(flat) > 1 && flat[0] == "baseline" && flat[1] == "merge" {
			j.add(&finding{level: LevelBlock, label: "baseline merge driver"})
		}
	case shNameProducers()[name] || ((name == "grep" || name == "rg") && hasShortFlag(flat, 'l')):
		produced := j.firstGoverned(args, env, name == "echo" || name == "printf")
		if produced != nil {
			j.produced = produced
		}
		return produced
	case readOnlyProgram(name, flat):
	case name == "man" || name == "bat" || name == "delta":
		for _, pager := range pagerCommands(name, flat) {
			j.nested(pager, env.clone())
		}
	case outputOperand(name, flat) >= 0:
		at := outputOperand(name, flat)
		j.operands(args[at:at+1], env, false)
	case shDestinations()[name]:
		j.destination(args, flat, env)
	default:
		j.guardRemoval(name, args, env)
		j.operands(args, env, !shFileOperands()[name])
	}
	return nil
}

func (j *judge) chdir(flat []string, env *shEnv) {
	ops := operandsOf(flat)
	if len(ops) == 0 {
		env.cwd, env.state = j.home, cwdKnown
		if j.bash != nil {
			j.bash.visit(env.cwd)
		}
		return
	}
	target := ops[0]
	if strings.HasPrefix(target, "$") {
		name := strings.Trim(strings.SplitN(target[1:], "/", 2)[0], "{}")
		if env.outside[name] {
			env.state = cwdOutside
			return
		}
	}
	if !filepath.IsAbs(target) {
		if env.state != cwdKnown {
			if env.state != cwdOutside {
				env.state = cwdUnknown
			}
			return
		}
		target = filepath.Join(env.cwd, target)
	}
	if info, err := os.Stat(target); err != nil || !info.IsDir() || strings.Contains(target, "$") {
		env.state = cwdUnknown
		return
	}
	env.cwd, env.state = filepath.Clean(target), cwdKnown
	if j.bash != nil {
		j.bash.visit(env.cwd)
	}
}

func (j *judge) firstGoverned(args []shArg, env *shEnv, splitWords bool) *finding {
	for _, a := range args {
		if f := j.classifyWord(a.val, env); f != nil {
			return f
		}
		if !splitWords || !a.val.static {
			continue
		}
		for _, value := range a.val.values {
			for _, token := range strings.Fields(value) {
				if !pathShaped(token) {
					continue
				}
				if f := j.classifyValue(token, false, env); f != nil {
					return f
				}
			}
		}
	}
	return nil
}

func (j *judge) operands(args []shArg, env *shEnv, outputOnly bool) {
	for i, a := range args {
		isOutput := (i > 0 && outputFlag(args[i-1].val.first())) || outputAssignment(a.val.first())
		if outputOnly && !isOutput {
			continue
		}
		if a.val.taint != nil {
			j.add(a.val.taint)
			continue
		}
		if !a.val.static {
			continue
		}
		for _, value := range a.val.values {
			j.add(j.operandFinding(value, a.val.glob, env))
		}
	}
}

func outputFlag(name string) bool {
	return shOutputFlags()[name] || longFlagMatches(name, "--output")
}

func outputAssignment(arg string) bool {
	eq := strings.IndexByte(arg, '=')
	return eq > 0 && outputFlag(arg[:eq])
}

func (j *judge) operandFinding(value string, glob bool, env *shEnv) *finding {
	if !strings.HasPrefix(value, "-") {
		if f := j.classifyValue(value, glob, env); f != nil {
			return f
		}
	}
	for _, candidate := range pathCandidates(value) {
		if !pathShaped(candidate) {
			continue
		}
		if f := j.classifyValue(candidate, glob && strings.ContainsAny(candidate, "*?["), env); f != nil {
			return f
		}
	}
	return nil
}

func (j *judge) destination(args []shArg, flat []string, env *shEnv) {
	if dir := flagValue(flat, "-t"); dir != "" {
		j.intoDirectory(dir, args, env)
		return
	}
	last := -1
	for i, head := range flat {
		if head == "" || head[0] != '-' {
			last = i
		}
	}
	if last < 0 {
		return
	}
	j.operands(args[last:last+1], env, false)
	if dest := args[last].val; dest.static && len(dest.values) == 1 {
		j.intoDirectory(dest.values[0], args[:last], env)
	}
}

func (j *judge) intoDirectory(dir string, sources []shArg, env *shEnv) {
	abs, ok := env.abs(dir)
	if !ok {
		return
	}
	if info, err := os.Stat(abs); (err != nil || !info.IsDir()) && !strings.HasSuffix(dir, "/") {
		return
	}
	j.add(j.classifyAbs(abs, true))
	for _, src := range sources {
		if src.val.static && len(src.val.values) == 1 && !strings.HasPrefix(src.val.values[0], "-") {
			j.add(j.classifyAbs(filepath.Join(abs, filepath.Base(src.val.values[0])), false))
		}
	}
}

func wrappedCommand(args []shArg, env *shEnv) ([]shArg, *shEnv) {
	for i, a := range args {
		head := a.val.first()
		if strings.HasPrefix(head, "-") || (i > 0 && xargsValueFlags()[args[i-1].val.first()]) {
			continue
		}
		return unwrapCommand(args[i:], env)
	}
	return nil, env
}

func readOnlyCommand(argv []shArg) bool {
	name := programName(argv[0].val)
	rest := make([]string, len(argv)-1)
	for i, a := range argv[1:] {
		rest[i] = a.val.first()
	}
	return readOnlyProgram(name, rest) || (name == "sed" && !sedInPlace(rest)) || (shShells()[name] && hasShortFlag(rest, 'n'))
}

func (j *judge) shellConfig(env *shEnv) *config.Config {
	if j.bash == nil {
		return j.cfg
	}
	switch env.state {
	case cwdKnown:
		return j.bash.use(env.cwd)
	case cwdOutside:
		return nil
	default:
		return j.bash.activate(j.bash.defaultRoot)
	}
}

func opaque(text string, cfg *config.Config) *finding {
	if strings.Contains(text, baselineName) {
		return &finding{level: LevelBlock, path: baselineName, label: "baseline"}
	}
	if reKitMention.MatchString(text) {
		return &finding{level: LevelBlock, path: kitDirName, label: "vendored kit"}
	}
	for _, needle := range codeNeedles(cfg) {
		if strings.Contains(text, needle) {
			return &finding{level: LevelBlock, path: needle, label: "protected_paths"}
		}
	}
	for _, name := range agentInstructionFiles {
		if strings.Contains(text, name) {
			return &finding{level: LevelAsk, path: name, label: "instructions"}
		}
	}
	if strings.Contains(text, policyFileName) {
		return &finding{level: LevelAsk, path: policyFileName, label: "policy"}
	}
	return nil
}

func codeNeedles(cfg *config.Config) []string {
	var needles []string
	if cfg == nil || !cfg.Present {
		return nil
	}
	for _, g := range cfg.ProtectedPaths {
		if lit := literalPrefix(g); lit != "" {
			needles = append(needles, lit)
		}
	}
	for _, r := range cfg.ProtectedRules {
		if lit := literalPrefix(r.Match); lit != "" {
			needles = append(needles, lit)
		}
	}
	for _, c := range cfg.Contracts {
		for _, p := range c.Paths {
			if p != "" {
				needles = append(needles, p)
			}
		}
	}
	return needles
}
