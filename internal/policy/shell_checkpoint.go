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

func hiddenCheckpoint(argv []shArg) bool {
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
	safe := literal && analysis.unsafe == 0 && analysis.checkpointCalls > 0
	if analysis.checkpointUnresolved || (!safe && (analysis.checkpointCalls > 0 || matchAnyLine(reCheckpointCmd, cmd))) {
		if d, blocked := checkSessionBinding(session, cmd, "checkpoint"); blocked {
			return d, true
		}
	}
	for _, bound := range analysis.checkpointSessions {
		if d, blocked := sessionBinding(session, "checkpoint", bound == session); blocked {
			return d, true
		}
	}
	return allow(), false
}
