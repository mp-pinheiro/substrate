package policy

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/bashglob"
)

var helpSafeReaders = wordSet("cd ls cat head tail wc grep echo printf pwd true false test [ which type")

func (j *judge) gitStatusHere(env *shEnv) bool {
	if j.start == "" || env.state != cwdKnown || env.cwd != j.start {
		return false
	}
	repo := enclosingRepo(j.start)
	return repo != "" && repo == enclosingRepo(j.repoRoot)
}

func enclosingRepo(dir string) string {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return ""
	}
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func hiddenCheckpoint(name string, argv []shArg) bool {
	if shNameProducers()[name] || shReadOnly()[name] || name == "gh" || name == "git" || name == "jj" {
		return false
	}
	for i := range len(argv) - 1 {
		cur, next := argv[i], argv[i+1]
		if !mayBe(next, "checkpoint", false) {
			continue
		}
		if !cur.val.static || i > 0 && (mayBe(cur, "substrate", true) || mayBe(cur, "substrate-engine", true)) {
			return true
		}
		if i == 0 && (cur.val.glob || next.val.glob) && (mayBe(cur, "substrate", true) || mayBe(cur, "substrate-engine", true)) {
			return true
		}
	}
	return false
}

func mayBe(a shArg, name string, base bool) bool {
	if !a.val.static {
		return false
	}
	return slices.ContainsFunc(a.val.values, func(v string) bool {
		if base {
			v = filepath.Base(v)
		}
		return v == name || a.val.glob && bashglob.Match(v, name)
	})
}

func helpSafeProgram(argv []shArg, gitHere func() bool) bool {
	program, static := argv[0].word.literal()
	if !static {
		return false
	}
	flat := make([]string, len(argv)-1)
	for i, a := range argv[1:] {
		value, static := a.word.literal()
		if !static {
			return false
		}
		flat[i] = value
	}
	name := filepath.Base(program)
	switch {
	case name == "substrate" || name == "substrate-engine":
		return len(flat) > 0 && flat[0] == "checkpoint" || len(flat) == 1 && flat[0] == "--help"
	case name != program:
		return false
	case name == "git":
		if len(flat) > 0 && flat[0] == "--no-pager" {
			flat = flat[1:]
		}
		return len(flat) > 0 && flat[0] == "status" && gitHere()
	case name == "command":
		return len(flat) > 0 && (flat[0] == "-v" || flat[0] == "-V")
	case name == "printf":
		return !containsString(flat, "-v") && (len(flat) == 0 || !strings.HasPrefix(flat[0], "-v"))
	}
	return helpSafeReaders()[name]
}

func shellExact(a shArg) bool {
	for _, p := range a.word.parts {
		if p.kind != partLiteral && !p.quoted {
			return false
		}
	}
	return a.val.static && !a.val.glob && len(a.val.values) == 1
}

func mayNameCheckpoint(a shArg) bool {
	if !a.val.static {
		return true
	}
	for _, v := range a.val.values {
		if strings.Contains(v, "checkpoint") {
			return true
		}
	}
	return false
}

func (j *judge) checkpoint(argv []shArg) {
	j.checkpointCalls++
	if j.appended > 0 {
		j.checkpointUnresolved = true
		return
	}
	session, help, ok := checkpointArgs(argv[2:])
	switch {
	case !ok:
		j.checkpointUnresolved = true
	case !help:
		j.checkpointSessions = append(j.checkpointSessions, session)
	}
}

func checkpointArgs(args []shArg) (session string, help, ok bool) {
	for i := 0; i < len(args); i++ {
		if !shellExact(args[i]) {
			return "", false, false
		}
		switch arg := args[i].val.values[0]; {
		case arg == "--help":
			return session, true, true
		case arg == "--message" || arg == "--path" || arg == "--reason" || arg == "--session":
			if i+1 >= len(args) {
				return session, false, true
			}
			i++
			if !shellExact(args[i]) {
				return "", false, false
			}
			if arg == "--session" {
				session = args[i].val.values[0]
			}
		case arg == "--json":
		case strings.HasPrefix(arg, "--accept-regression=") && arg != "--accept-regression=":
		default:
			return session, false, true
		}
	}
	return session, false, true
}

func checkpointBinding(in Input, analysis *judge) (Decision, bool) {
	session, cmd := in.SessionID, in.Command
	if analysis == nil {
		if matchAnyLine(reCheckpointCmd, cmd) {
			return checkSessionBinding(session, cmd, "checkpoint")
		}
		return allow(), false
	}
	literal := !strings.ContainsAny(cmd, "$`") && !strings.Contains(cmd, "<(") && !strings.Contains(cmd, ">(") && !strings.Contains(cmd, "<<")
	if analysis.checkpointUnresolved || analysis.checkpointCalls > 0 && len(analysis.checkpointSessions) == 0 && (!literal || analysis.unsafe != 0) {
		return sessionBinding(session, "checkpoint", false)
	}
	for _, bound := range analysis.checkpointSessions {
		if d, blocked := sessionBinding(session, "checkpoint", bound == session); blocked {
			return d, true
		}
	}
	return allow(), false
}

var substrateValueOptions = wordSet("--message --path --reason --session --onto --scope --review --config --repo-root")

func substrateFlags(args []shArg) (session string, help, baseline bool) {
	for i := 0; i < len(args); i++ {
		flag, value, attached := strings.Cut(args[i].val.first(), "=")
		switch {
		case flag == "--":
			return session, help, baseline
		case substrateValueOptions()[flag]:
			if !attached && i+1 < len(args) {
				i++
				value = args[i].val.first()
			}
			if flag == "--session" {
				session = value
			}
		case flag == "--help" && !attached:
			help = true
		case flag == "--tighten", flag == "--accept-regression", flag == "--update-baseline":
			baseline = true
		}
	}
	return session, help, baseline
}

func (j *judge) substrate(c *shCommand, name string, argv []shArg, flat []string) {
	if len(flat) == 0 {
		return
	}
	if !shellExact(argv[1]) {
		j.checkpointUnresolved = j.checkpointUnresolved || mayNameCheckpoint(argv[1])
		return
	}
	session, help, baseline := substrateFlags(argv[2:])
	if flat[0] == "checkpoint" {
		j.checkpoint(argv)
	}
	if help {
		return
	}
	standalone := c == j.single && j.depth == 0 && j.appended == 0 && len(c.redirects) == 0
	switch flat[0] {
	case "verify":
		j.verifyDenied = j.verifyDenied || !standalone || len(c.assigns) != 0 || len(flat) != 1
	case "restructure":
		j.restructureSessions = append(j.restructureSessions, session)
	case "baseline":
		if name == "substrate" && (len(flat) == 1 || containsString(flat[1:], "--update")) {
			baseline = true
		}
		if name == "substrate-engine" && len(flat) > 1 && flat[1] == "merge" {
			j.add(&finding{level: LevelBlock, label: "baseline merge driver"})
		}
	}
	if baseline {
		for _, a := range c.assigns {
			if _, literal := a.value.literal(); !literal {
				standalone = false
				break
			}
		}
		for _, a := range argv {
			if _, literal := a.word.literal(); !literal {
				standalone = false
				break
			}
		}
		j.baselineUpdate = true
		j.baselineStandalone = standalone && (name == "substrate" && ratchetVerbs()[flat[0]] || name == "substrate-engine" && flat[0] == "gate")
	}
}

var ratchetVerbs = wordSet("baseline bootstrap checkpoint gate update")

func (j *judge) substrateScript(path string, args []shArg) {
	if !hasKitComponent(filepath.Clean(path)) {
		return
	}
	switch filepath.Base(path) {
	case "checkpoint.sh":
		j.checkpointScript = true
	case "restructure.sh":
		j.restructureScript = true
	case "gate.sh":
		if _, help, baseline := substrateFlags(args); baseline && !help {
			j.baselineUpdate = true
			j.baselineStandalone = false
		}
	}
}

func (j *judge) opaqueSubstrate(src string) {
	j.verifyDenied = j.verifyDenied || matchAnyLine(reVerifyMention, src) && !matchAnyLine(reVerifyExact, src)
	j.checkpointScript = j.checkpointScript || matchAnyLine(reCheckpointSh, src)
	j.checkpointUnresolved = j.checkpointUnresolved || matchAnyLine(reCheckpointCmd, src)
	j.restructureScript = j.restructureScript || matchAnyLine(reRestructureSh, src)
	if matchAnyLine(reRestructureCmd, src) {
		j.restructureSessions = append(j.restructureSessions, "")
	}
	if matchAnyLine(reBaselineFlags, src) {
		j.baselineUpdate = true
		j.baselineStandalone = false
	}
}
