package policy

import (
	"path/filepath"
	"strings"
)

var helpSafeReaders = wordSet("cd ls cat head tail wc grep echo printf pwd true false test [ which type")

func helpSafeProgram(argv []shArg) bool {
	program, plain := argv[0].word.plain()
	if !plain {
		return false
	}
	flat := make([]string, len(argv)-1)
	for i, a := range argv[1:] {
		value, plain := a.word.plain()
		if !plain {
			return false
		}
		flat[i] = value
	}
	name := filepath.Base(program)
	switch {
	case name == "substrate":
		return len(flat) > 0 && flat[0] == "checkpoint"
	case name != program:
		return false
	case name == "git":
		if len(flat) > 0 && flat[0] == "--no-pager" {
			flat = flat[1:]
		}
		return len(flat) > 0 && flat[0] == "status"
	case name == "command":
		return len(flat) > 0 && (flat[0] == "-v" || flat[0] == "-V")
	case name == "printf":
		return !containsString(flat, "-v") && (len(flat) == 0 || !strings.HasPrefix(flat[0], "-v"))
	}
	return helpSafeReaders[name]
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
