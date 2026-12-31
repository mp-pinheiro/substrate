package policy

import "strings"

var (
	xargsValues = wordSet("-n -I -P -L -d -s -E -j -a --arg-file --max-args --max-procs --delimiter --max-lines --max-chars --eof")
	fdExecFlags = wordSet("-x --exec -X --exec-batch")
	fdValues    = wordSet("-e -t -g -E -d -j --type --extension --exclude --max-depth --min-depth --search-path --base-directory --threads")
)

func (j *judge) runWrapped(args []shArg, env *shEnv, found *finding, placeholder string, appendName bool) {
	if j.depth >= maxNestDepth || len(args) == 0 {
		return
	}
	if found != nil {
		name := shArg{val: wordValue{taint: found, text: found.path}}
		var replaced []shArg
		if placeholder != "" {
			for i, arg := range args[1:] {
				if arg.val.first() != placeholder {
					continue
				}
				if replaced == nil {
					replaced = append([]shArg(nil), args...)
				}
				replaced[i+1] = name
			}
		}
		if replaced != nil {
			args = replaced
		} else if appendName {
			next := make([]shArg, len(args), len(args)+1)
			copy(next, args)
			args = append(next, name)
		}
	}
	if argv, scope := j.unwrapCommand(args, env.clone()); len(argv) > 0 {
		j.depth++
		j.appended++
		j.program(&shCommand{}, argv, scope, nil, "")
		j.appended--
		j.depth--
	}
}

func (j *judge) xargs(name string, args []shArg, flat []string, env *shEnv, found *finding) {
	placeholder := ""
	if name == "parallel" {
		placeholder = "{}"
	}
	i := 0
	for i < len(flat) {
		a := flat[i]
		if a == "--" {
			i++
			break
		}
		if !strings.HasPrefix(a, "-") {
			break
		}
		flag, value, attached := strings.Cut(a, "=")
		if short, v := shortValue(a, "nIPLdsEja"); short != 0 {
			flag, value, attached = "-"+string(short), v, v != ""
		}
		switch {
		case flag == "--replace":
			placeholder = "{}"
			if attached {
				placeholder = value
			}
		case xargsValues()[flag]:
			if !attached && i+1 < len(flat) {
				i++
				value = flat[i]
			}
			if flag == "-I" {
				placeholder = value
			}
		}
		i++
	}
	j.runWrapped(args[i:], env, found, placeholder, placeholder == "" || name == "parallel")
}

func (j *judge) find(name string, args []shArg, flat []string, env *shEnv) *finding {
	var named, root *finding
	var commands [][]shArg
	deleting, negated, inExpression, anyRoot, reach, fdPattern := false, false, false, false, false, false
	for i := 0; i < len(flat); i++ {
		a := flat[i]
		wasNegated := negated
		negated = false
		switch {
		case a == "!" || a == "-not":
			negated, inExpression = true, true
		case name == "fd" && fdExecFlags()[a]:
			commands = append(commands, args[i+1:])
			i = len(flat)
		case a == "-exec" || a == "-execdir" || a == "-ok" || a == "-okdir":
			end := i + 1
			for end < len(flat) && flat[end] != ";" && flat[end] != "+" {
				end++
			}
			commands = append(commands, args[i+1:end])
			i = end
		case a == "-delete":
			deleting = true
		case a == "-fprint" || a == "-fprint0" || a == "-fprintf" || a == "-fls":
			if i+1 < len(args) {
				i++
				j.add(j.classifyWord(args[i].val, env))
				if a == "-fprintf" {
					i++
				}
			}
			inExpression = true
		case findNameTests()[a] && i+1 < len(flat):
			if !wasNegated && (i+2 == len(flat) || flat[i+2] != "-prune") {
				named = preferFinding(named, j.namePattern(flat[i+1]))
			}
			inExpression = true
			i++
		case name == "fd" && fdValues()[a] && i+1 < len(flat):
			i++
		case name == "fd" && strings.HasPrefix(a, "-"):
		case strings.HasPrefix(a, "-") || a == "(" || a == ")":
			inExpression = true
		case name == "fd" && !fdPattern:
			fdPattern = true
			if pathShaped(a) {
				named = j.namePattern(a)
			}
		case !inExpression:
			anyRoot = true
			reach = reach || j.reachesGoverned(args[i].val, env)
			root = preferFinding(root, j.classifyWord(args[i].val, env))
		}
	}
	if anyRoot && !reach && root == nil || !anyRoot &&
		!j.reachesGoverned(wordValue{values: []string{"."}, static: true}, env) {
		named = nil
	}
	found := preferFinding(root, named)
	for _, command := range commands {
		j.runWrapped(command, env, found, "{}", name == "fd")
	}
	if deleting {
		j.add(found)
		return nil
	}
	if found != nil {
		j.produced = found
	}
	return found
}

func (j *judge) grepFiles(args []shArg, flat []string, env *shEnv) *finding {
	pattern, flags := false, true
	var found *finding
	for i := 0; i < len(flat); i++ {
		a := flat[i]
		if flags && a == "--" {
			flags = false
			continue
		}
		if flags && len(a) > 1 && strings.HasPrefix(a, "-") {
			short, value := shortValue(a, "efgABCmMtT")
			long, _, attached := strings.Cut(a, "=")
			if short == 'e' || short == 'f' || long == "--regexp" || long == "--file" {
				pattern = true
			}
			if !attached && (short != 0 && value == "" || grepValueFlags()[long]) {
				i++
			}
			continue
		}
		if !pattern {
			pattern = true
			continue
		}
		found = preferFinding(found, j.classifyWord(args[i].val, env))
		if found != nil && found.level == LevelBlock {
			return found
		}
	}
	return found
}

var grepValueFlags = wordSet(`--regexp --file --glob --include --exclude --exclude-dir --type --type-not
	--max-count --before-context --after-context --context --max-depth`)
