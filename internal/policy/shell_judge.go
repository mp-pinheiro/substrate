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
	cfg                *config.Config
	repoRoot           string
	home               string
	roots              map[string]bool
	dirs               map[string]string
	findings           []*finding
	produced           *finding
	sanctioned         int
	others             int
	globs              map[shellGlob]*finding
	scanEntries        int
	depth              int
	baselineUpdate     bool
	baselineStandalone bool
	verifyDenied       bool
	vcsDecision        Decision
	bash               *bashJudgment

	entered              bool
	andNext              bool
	single               *shCommand
	checkpointScript     bool
	restructureScript    bool
	restructureSessions  []string
	checkpointSessions   []string
	checkpointCalls      int
	checkpointUnresolved bool
	appended             int
	unsafe               int
	start                string
}

func newJudge(cfg *config.Config, repoRoot string) *judge {
	return &judge{cfg: cfg, repoRoot: repoRoot, home: os.Getenv("HOME"), roots: map[string]bool{}, dirs: map[string]string{}, scanEntries: maxDirectoryEntries}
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
		j.opaqueSubstrate(src)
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
	if !j.entered {
		j.entered = true
		if len(l.pipelines) == 1 && len(l.pipelines[0].cmds) == 1 && !l.pipelines[0].background {
			j.single = l.pipelines[0].cmds[0]
		}
	}
	outerAnd := j.andNext
	for _, p := range l.pipelines {
		var upstream *finding
		var upstreamText strings.Builder
		cwd, state, assumed := env.cwd, env.state, env.cwdAssumed
		isolate := p.background || len(p.cmds) > 1
		j.andNext = p.andNext && !p.background && len(p.cmds) == 1 && !p.cmds[0].negated
		for i, c := range p.cmds {
			produced, text := j.command(c, env, upstream, upstreamText.String(), i+1 < len(p.cmds))
			if isolate {
				env.cwd, env.state, env.cwdAssumed = cwd, state, assumed
			}
			if produced != nil {
				upstream = produced
			}
			upstreamText.WriteString(text)
		}
		if !p.andNext && env.cwdAssumed {
			env.state, env.cwdAssumed = cwdUnknown, false
		}
	}
	j.andNext = outerAnd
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

func (j *judge) command(c *shCommand, env *shEnv, upstream *finding, upstreamText string, collectOutput bool) (*finding, string) {
	for _, r := range c.redirects {
		if input := j.redirect(r, env); input != nil {
			upstream = input
		}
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
	for i, w := range c.words {
		argv[i] = j.resolveArg(w, env)
	}
	unwrapped, scope := j.unwrapCommand(argv, env)
	wrapped := len(unwrapped) != len(argv) || &unwrapped[0] != &argv[0]
	if wrapped && j.single == c {
		j.single = nil
	}
	if len(c.assigns) > 0 || wrapped || !helpSafeProgram(argv, func() bool { return j.gitStatusHere(env) }) {
		j.unsafe++
	}
	if len(unwrapped) == 0 {
		return nil, ""
	}
	if name := programName(unwrapped[0].val); len(c.assigns) > 0 && (shShells()[name] || interpreterName(name) != "") {
		scope = scope.clone()
		for _, a := range c.assigns {
			j.assign(a, scope)
		}
	}
	produced := j.program(c, unwrapped, scope, upstream, upstreamText)
	if collectOutput {
		return produced, j.literalOutput(c, unwrapped, scope)
	}
	return produced, ""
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

func (j *judge) redirect(r shRedirect, env *shEnv) *finding {
	switch r.op {
	case "<<", "<<-":
		if !r.literal {
			j.heredocSubstitutions(r.body, env)
		}
		return nil
	case "<":
		return j.resolveArg(r.target, env).val.taint
	case "<<<", "<&":
		j.resolveArg(r.target, env)
		return nil
	}
	arg := j.resolveArg(r.target, env)
	if target := arg.val.first(); r.op == ">&" && (target == "-" || strings.Trim(target, "0123456789") == "") {
		return nil
	}
	if !arg.val.static {
		j.others++
	}
	if f := j.classifyWord(arg.val, env); f != nil {
		j.add(&finding{level: f.level, path: f.path, label: f.label, redirect: true})
	}
	return nil
}

func (j *judge) heredocSubstitutions(body string, env *shEnv) {
	lx := &shLexer{src: body}
	var w shWord
	lx.quotedText(&w, true)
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

func (j *judge) literalOutput(c *shCommand, argv []shArg, env *shEnv) string {
	name := programName(argv[0].val)
	args := argv[1:]
	switch name {
	case "cat":
		if len(args) == 0 || len(args) == 1 && args[0].val.first() == "-" {
			text, _ := j.stdinText(c, env)
			return text
		}
		return ""
	case "echo", "printf":
		for _, arg := range args {
			if !arg.val.static || arg.val.glob || len(arg.val.values) != 1 {
				return ""
			}
		}
	default:
		return ""
	}
	separator, suffix := " ", "\n"
	if len(args) > 0 {
		first := args[0].val.first()
		if name == "echo" && first == "-n" {
			args = args[1:]
			suffix = ""
		} else if name == "printf" {
			args = args[1:]
			switch first {
			case "%s":
				separator, suffix = "", ""
			case `%s\n`:
				separator = "\n"
			default:
				if !strings.Contains(first, "%") {
					return ansiCString(first)
				}
				return ""
			}
		}
	}
	var output strings.Builder
	for i, arg := range args {
		if i > 0 {
			output.WriteString(separator)
		}
		output.WriteString(arg.val.first())
	}
	output.WriteString(suffix)
	return output.String()
}

func (j *judge) program(c *shCommand, argv []shArg, env *shEnv, upstream *finding, upstreamText string) *finding {
	name := programName(argv[0].val)
	j.checkpointUnresolved = j.checkpointUnresolved || hiddenCheckpoint(name, argv)
	interpreter := interpreterName(name)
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
		j.chdir(args, env)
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
		if len(args) > 0 {
			j.substrateScript(flat[0], args[1:])
			j.operands(args[1:], env, true)
		}
	case interpreter != "":
		j.interpreter(c, interpreter, args, flat, env, upstreamText)
	case name == "xargs" || name == "parallel":
		j.xargs(name, args, flat, env, upstream)
	case name == "find" || name == "fd":
		return j.find(name, args, flat, env)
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
		j.fileOperands(name, args, flat, env)
	case name == "substrate" || name == "substrate-engine":
		j.substrate(c, name, argv, flat)
	case (name == "make" || name == "just") && len(flat) > 0 && flat[0] == "gate":
		if _, help, baseline := substrateFlags(args[1:]); baseline && !help {
			j.baselineUpdate = true
			j.baselineStandalone = false
		}
	case shNameProducers()[name]:
		produced := j.firstGoverned(args, env, name == "echo" || name == "printf")
		if produced != nil {
			j.produced = produced
		}
		return produced
	case (name == "grep" || name == "rg") && (hasShortFlag(flat, 'l') || hasLongFlag(flat, "--files-with-matches")):
		produced := j.grepFiles(args, flat, env)
		if produced != nil {
			j.produced = produced
		}
		return produced
	case name == "yq":
		j.yq(args, flat, env)
	case name == "curl":
		j.shortOutputs(args, flat, env, "oAbcCdDeEFgHIKmPQrTtuUwXxYyz")
		j.operands(args, env, true)
	case name == "prettier":
		if options := optionArgs(flat); hasShortFlag(options, 'w') || hasLongFlag(options, "--write") {
			j.operands(args, env, false)
		}
	case readOnlyProgram(name, flat):
	case name == "man" || name == "bat" || name == "delta":
		for _, pager := range pagerCommands(name, flat) {
			j.nested(pager, env.clone())
		}
	case outputOperand(name, flat) >= 0:
		at := outputOperand(name, flat)
		j.operands(args[at:at+1], env, false)
	case shDestinations()[name]:
		j.transfer(name, args, flat, env)
	case shFileOperands()[name] || name == "shfmt" || name == "gofmt":
		j.guardRemoval(name, args, env)
		j.fileOperands(name, args, flat, env)
	default:
		j.substrateScript(argv[0].val.first(), args)
		j.operands(args, env, true)
	}
	return nil
}

func (j *judge) chdir(args []shArg, env *shEnv) {
	var arg *wordValue
	options := true
	for i := range args {
		first := args[i].val.first()
		if options && first == "--" {
			options = false
			continue
		}
		if !options || first == "-" || !strings.HasPrefix(first, "-") {
			arg = &args[i].val
			break
		}
	}
	if arg == nil {
		env.cwd, env.state = j.home, cwdKnown
		if j.bash != nil {
			j.bash.visit(env.cwd)
		}
		return
	}
	target := arg.first()
	if !arg.static || arg.glob || len(arg.values) != 1 || target == "-" {
		relative := target != "-"
		for _, value := range arg.values {
			relative = relative && !filepath.IsAbs(value)
		}
		switch {
		case arg.outside:
			env.state = cwdOutside
		case env.state != cwdOutside || !relative:
			env.state = cwdUnknown
		}
		return
	}
	absolute := filepath.IsAbs(target)
	target, ok := env.abs(target)
	if !ok {
		if env.state != cwdOutside {
			env.state = cwdUnknown
		}
		return
	}
	info, err := os.Stat(target)
	assumed := os.IsNotExist(err) && absolute && j.andNext
	if !assumed && (err != nil || !info.IsDir()) {
		env.state = cwdUnknown
		return
	}
	env.cwd, env.state = filepath.Clean(target), cwdKnown
	env.cwdAssumed = env.cwdAssumed || assumed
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
	j.operandsAs(args, env, outputOnly, writeFile)
}

func (j *judge) operandsAs(args []shArg, env *shEnv, outputOnly bool, effect pathEffect) {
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
			if flag, path, eq := strings.Cut(value, "="); eq && outputFlag(flag) {
				j.add(j.classifyValue(path, a.val.glob, env))
			} else {
				j.add(j.operandFinding(value, a.val.glob, env, effect))
			}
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

func (j *judge) operandFinding(value string, glob bool, env *shEnv, effect pathEffect) *finding {
	if !strings.HasPrefix(value, "-") {
		if f := j.classifyValueAs(value, glob, env, effect); f != nil {
			return f
		}
	}
	for _, candidate := range pathCandidates(value) {
		if !pathShaped(candidate) {
			continue
		}
		if f := j.classifyValueAs(candidate, glob && strings.ContainsAny(candidate, "*?["), env, effect); f != nil {
			return f
		}
	}
	return nil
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
