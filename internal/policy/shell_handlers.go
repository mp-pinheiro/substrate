package policy

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

var reKitMention = lazyre.MustCompile(`(^|[^A-Za-z0-9_])\.substrate([^A-Za-z0-9_.-]|$)`)

func (j *judge) shell(c *shCommand, args []shArg, flat []string, env *shEnv, upstreamText string) {
	for i, a := range flat {
		if len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.ContainsRune(a[1:], 'c') {
			if i+1 < len(flat) {
				j.nested(flat[i+1], env.clone())
			}
			return
		}
	}
	if hasShortFlag(flat, 'n') {
		return
	}
	for i, a := range flat {
		if a != "" && a[0] != '-' {
			j.substrateScript(a, args[i+1:])
			j.operands(args[i+1:], env, true)
			return
		}
	}
	if body, ok := j.stdinText(c, env); ok {
		j.nested(body, env.clone())
		return
	}
	if upstreamText != "" {
		j.nested(upstreamText, env.clone())
	}
}

func (j *judge) interpreter(c *shCommand, name string, args []shArg, flat []string, env *shEnv, upstreamText string) {
	hadCode, inPlace := false, false
	i := 0
	for i < len(flat) {
		a := flat[i]
		if a == "--" {
			i++
			break
		}
		flag, value, attached := strings.Cut(a, "=")
		switch name {
		case "python":
			if short, v := shortValue(a, "cmWX"); short != 0 {
				switch short {
				case 'm':
					return
				case 'W', 'X':
					i++
					if v == "" {
						i++
					}
					continue
				case 'c':
					flag, value, attached = "-c", v, v != ""
				}
			}
		case "ruby", "perl":
			if short, v := shortValue(a, "eEi"); short != 0 {
				flag, value, attached = "-"+string(short), v, v != ""
				if short == 'i' {
					inPlace = true
				}
			}
		}
		if !hadCode && containsString(shInlineCode[name], flag) {
			if !attached && i+1 < len(flat) {
				i++
				value = flat[i]
			}
			j.codeWrites(value, name, env)
			hadCode = true
			i++
			if name != "perl" && name != "ruby" {
				break
			}
			continue
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			break
		}
		i++
	}
	switch {
	case inPlace && i <= len(args):
		j.operands(args[i:], env, false)
	case hadCode && i <= len(args):
		j.operands(args[i:], env, true)
	case i < len(flat) && flat[i] != "-":
		j.operands(args[i+1:], env, true)
	default:
		if body, ok := j.stdinText(c, env); ok {
			j.codeWrites(body, name, env)
		} else {
			j.codeWrites(upstreamText, name, env)
		}
	}
}

func (j *judge) awk(args []shArg, flat []string, env *shEnv) {
	inPlace := flagValue(flat, "-i") == "inplace"
	programGiven := flagValue(flat, "-f") != ""
	skip := false
	for i, a := range flat {
		switch {
		case skip:
			skip = false
		case a == "-f" || a == "-v" || a == "-F" || a == "-i":
			skip = true
		case strings.HasPrefix(a, "-") && a != "-":
		case !programGiven:
			programGiven = true
			j.codeWrites(a, "awk", env)
		case inPlace:
			j.operands(args[i:i+1], env, false)
		}
	}
}

func (j *judge) reachesGoverned(v wordValue, env *shEnv) bool {
	if !v.static {
		return !v.outside
	}
	for _, value := range v.values {
		abs, ok := env.abs(value)
		if !ok {
			if env.state != cwdOutside {
				return true
			}
			continue
		}
		if j.dirReaches(abs) {
			return true
		}
	}
	return false
}

func (j *judge) dirReaches(dir string) bool {
	if root, _ := j.governedRoot(filepath.Join(dir, "x")); root != "" {
		return true
	}
	return j.repoRoot != "" && strings.HasPrefix(j.repoRoot, strings.TrimSuffix(dir, "/")+"/")
}

func (j *judge) namePattern(pattern string) *finding {
	if strings.ContainsAny(pattern, "*?[") {
		return j.classifyGlobText(pattern)
	}
	return j.classifyText(pattern)
}

func (j *judge) vcs(name string, args []shArg, flat []string, env *shEnv) *finding {
	cwd := ""
	if env.state == cwdKnown {
		cwd = env.cwd
	}
	v := readVCSArgv(name, args, flat, cwd)
	if v.verb == "" || outsideRepository(args, flat) {
		return nil
	}
	var target *bashCheckout
	if j.bash != nil {
		target = j.bash.vcsCheckout(v, env.state)
		j.bash.record(target)
	}
	if j.depth < maxNestDepth {
		if words, script := v.alias(); script != "" {
			scope := env.clone()
			dir := v.workTree
			if dir == "" && v.gitDir == "" {
				dir = vcsRoot(v.cwd, ".git")
			}
			if dir == "" {
				dir = v.cwd
			}
			scope.cwd, scope.state = dir, cwdUnknown
			if dir != "" {
				scope.state = cwdKnown
			}
			return j.nested(aliasShellCommand(script, v.args), scope)
		} else if len(words) != 0 {
			j.depth++
			defer func() { j.depth-- }()
			expanded := make([]shArg, 0, len(args)-1+len(words))
			expanded = append(expanded, args[:v.verbIndex]...)
			expanded = literalVCSArgs(expanded, words)
			expanded = append(expanded, args[v.verbIndex+1:]...)
			values := make([]string, 0, len(expanded))
			values = append(values, flat[:v.verbIndex]...)
			values = append(values, words...)
			values = append(values, v.args...)
			return j.vcs(name, expanded, values, env)
		}
	}
	exempt := vcsReadOnlyForm(v)
	if j.bash != nil {
		j.bash.vcs(j, v, args, target, exempt)
	} else if !exempt && v.commitForm() && governedVCSCommit(v, env) {
		j.add(&finding{level: LevelBlock, label: "direct commit"})
	}
	readOnly, treeSafe := gitReadOnly(), gitTreeSafe()
	sub, at := v.verb, v.verbIndex+1
	scopedCwd := v.workTree
	if name == "jj" {
		scopedCwd = v.cwd
		readOnly, treeSafe = jjReadOnly(), jjTreeSafe()
		if v.subIndex >= 0 {
			sub += "/" + v.subcommand
			at = v.subIndex + 1
		}
		if sub == "util/exec" && j.depth < maxNestDepth {
			if len(flat) > at && flat[at] == "--" {
				at++
			}
			if command, scope := j.unwrapCommand(args[at:], env); len(command) != 0 {
				if scope == env {
					scope = env.clone()
				}
				if root := vcsRoot(v.cwd, ".jj"); root != "" {
					scope.vars["JJ_WORKSPACE_ROOT"] = []string{root}
				}
				j.depth++
				defer func() { j.depth-- }()
				return j.program(&shCommand{}, command, scope, nil, "")
			}
			return nil
		}
	} else if scopedCwd == "" {
		scopedCwd = v.cwd
	}
	scope := env
	if scopedCwd != "" && scopedCwd != cwd {
		scoped := *env
		scoped.cwd, scoped.state = scopedCwd, cwdKnown
		scope = &scoped
	}
	operands, rest := args[at:], flat[at:]
	options := optionArgs(rest)
	if name == "git" && gitOutputVerbs()[sub] {
		j.operands(operands[:len(options)], scope, true)
		if sub == "archive" {
			j.shortOutputs(operands, rest, scope, "o")
		}
	}
	switch {
	case exempt:
	case sub == "ls-files" || sub == "file/list" || sub == "files":
		if f := j.firstGoverned(operands, scope, false); f != nil {
			j.produced = f
			return f
		}
	case readOnly[sub] || treeSafe[sub]:
	case name == "jj" && (sub == "new" || sub == "edit" || sub == "rebase"):
	case name == "git" && gitRevisionVerbs()[sub]:
	case sub == "checkout" && (hasShortFlag(options, 'b') || hasShortFlag(options, 'B') || hasLongFlag(options, "--orphan")):
	case sub == "checkout" && len(options) < len(rest):
		j.operandsAs(operands[len(options)+1:], scope, false, writePathspec)
	case sub == "worktree" && len(rest) > 0 && rest[0] == "add":
		for i := 1; i < len(rest); i++ {
			if flag, value := shortValue(rest[i], "bB"); flag != 0 && value == "" {
				i++
			} else if !strings.HasPrefix(rest[i], "-") {
				j.add(j.classifyWord(operands[i].val, scope))
				break
			}
		}
	case sub == "worktree" && len(rest) > 0 && rest[0] == "list":
	case sub == "bisect" && len(rest) > 1 && rest[0] == "run":
		j.runWrapped(operands[1:], scope, nil, "", false)
	case sub == "rm" && hasLongFlag(options, "--cached"):
	default:
		if sub == "checkout" {
			operands = pathspecs(operands, scope)
		}
		j.operandsAs(operands, scope, false, writePathspec)
	}
	return nil
}

func outsideRepository(args []shArg, flat []string) bool {
	outside := false
	for i := 0; i < len(args) && strings.HasPrefix(flat[i], "-"); i++ {
		flag, path, attached := strings.Cut(flat[i], "=")
		value := args[i].val
		switch flag {
		case "-c", "--config", "--config-file", "--namespace":
			if !attached {
				i++
			}
			continue
		case "-C", "-R", "--repository", "--git-dir", "--work-tree":
		default:
			continue
		}
		if !attached {
			if i++; i == len(args) {
				return false
			}
			value = args[i].val
			path = value.first()
		}
		switch {
		case value.outside:
			outside = true
		case !outside || !value.static || filepath.IsAbs(path):
			return false
		}
	}
	return outside
}

func pathspecs(args []shArg, env *shEnv) []shArg {
	for i, arg := range args {
		value := arg.val.first()
		if strings.HasPrefix(value, "-") {
			continue
		}
		if abs, ok := env.abs(value); ok && arg.val.static && !arg.val.glob {
			if _, err := os.Lstat(abs); os.IsNotExist(err) {
				return args[i+1:]
			}
		}
		break
	}
	return args
}

var (
	gitRevisionVerbs = wordSet("switch merge rebase cherry-pick reset")
	gitOutputVerbs   = wordSet("diff diff-tree diff-index diff-files show log archive")
)

func governedVCSCommit(v vcsInvocation, env *shEnv) bool {
	if v.target == "" {
		return v.explicitTarget || env.state != cwdOutside
	}
	if vcsRoot(v.target, ".substrate/VERSION") != "" {
		return true
	}
	if v.workTree == "" {
		return false
	}
	gitDir := v.gitDir
	if gitDir == "" {
		gitDir = vcsRoot(v.cwd, ".git")
	}
	return vcsRoot(gitDir, ".substrate/VERSION") != ""
}
