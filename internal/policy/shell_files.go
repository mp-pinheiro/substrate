package policy

import (
	"os"
	"path/filepath"
	"strings"
)

func shortValue(arg, takesValue string) (flag byte, value string) {
	if len(arg) > 1 && arg[0] == '-' && arg[1] != '-' {
		if i := strings.IndexAny(arg[1:], takesValue); i >= 0 {
			return arg[1+i], arg[2+i:]
		}
	}
	return 0, ""
}

func optionArgs(flat []string) []string {
	for i, arg := range flat {
		if arg == "--" {
			return flat[:i]
		}
	}
	return flat
}

func (j *judge) fileOperands(name string, args []shArg, flat []string, env *shEnv) {
	options := optionArgs(flat)
	switch {
	case name == "dd":
		for _, a := range args {
			if strings.HasPrefix(a.val.first(), "of=") {
				j.operands([]shArg{a}, env, false)
			}
		}
	case name == "touch":
		j.filesWithReference(args, flat, env, "rdt", writeFile)
	case name == "truncate":
		j.filesWithReference(args, flat, env, "rs", writeFile)
	case name == "chmod" || name == "chown" || name == "chgrp":
		effect := writeFile
		if hasShortFlag(options, 'R') || hasLongFlag(options, "--recursive") {
			effect = writePathspec
		}
		j.filesWithReference(args, flat, env, "", effect)
	case name == "rm" && (hasShortFlag(options, 'r') || hasShortFlag(options, 'R') || hasLongFlag(options, "--recursive")):
		j.filesWithReference(args, flat, env, "", writeTree)
	default:
		j.operands(args, env, false)
	}
}

func (j *judge) filesWithReference(args []shArg, flat []string, env *shEnv, shortValues string, effect pathEffect) {
	options := optionArgs(flat)
	for i := 0; i < len(args); i++ {
		if i < len(options) && strings.HasPrefix(flat[i], "-") {
			if flag, value := shortValue(flat[i], shortValues); flag != 0 && value == "" {
				i++
			} else if flat[i] == "--reference" || flat[i] == "--date" || flat[i] == "--time" || flat[i] == "--size" {
				i++
			}
			continue
		}
		if i != len(options) {
			j.add(j.classifyWordAs(args[i].val, env, effect))
		}
	}
}

var transferValues = wordSet(`--suffix --mode --owner --group --exclude --include --filter --exclude-from --include-from
	--files-from --rsh --chmod --chown --max-size --min-size --info --timeout --port --partial-dir --temp-dir --backup-dir
	--link-dest --compare-dest --copy-dest --log-file --out-format`)

func (j *judge) transfer(name string, args []shArg, flat []string, env *shEnv) {
	var directory wordValue
	var operands []shArg
	var excluded []string
	explicitDirectory := false
	options := optionArgs(flat)
	noDirectory := hasShortFlag(options, 'T') || hasLongFlag(options, "--no-target-directory")
	values := "tS"
	switch name {
	case "install":
		values = "tSmog"
	case "rsync":
		values = "efM"
	case "scp":
		values = "PSioFJcD"
	}
	for i := 0; i < len(args); i++ {
		arg := flat[i]
		if i == len(options) {
			continue
		}
		if i > len(options) || arg == "-" || !strings.HasPrefix(arg, "-") {
			operands = append(operands, args[i])
			continue
		}
		flag, value := shortValue(arg, values)
		long, attached, hasValue := strings.Cut(arg, "=")
		target := flag == 't' || long == "--target-directory"
		explicitDirectory = explicitDirectory || target
		if name == "rsync" && long == "--exclude" {
			if !hasValue && i+1 < len(args) {
				attached = flat[i+1]
			}
			excluded = append(excluded, strings.Trim(attached, "/"))
		}
		if flag != 0 || target || transferValues()[long] {
			if flag != 0 && value != "" || hasValue {
				if target {
					if hasValue && flag == 0 {
						value = attached
					}
					directory = wordValue{values: []string{value}, static: args[i].val.static}
				}
			} else if i++; i < len(args) && target {
				directory = args[i].val
			}
		}
	}
	if !explicitDirectory && len(operands) == 0 {
		return
	}
	if name == "install" && (hasShortFlag(options, 'd') || hasLongFlag(options, "--directory")) {
		j.operands(operands, env, false)
		return
	}
	sources := operands
	if !explicitDirectory {
		dest := operands[len(operands)-1].val
		sources = operands[:len(operands)-1]
		if !noDirectory && dest.static && len(dest.values) == 1 && directoryOperand(dest.values[0], env) {
			directory = dest
		} else {
			j.add(j.classifyWord(dest, env))
		}
	}
	if name == "mv" {
		j.guardRemoval(name, args, env)
		for _, src := range sources {
			j.add(j.classifyWordAs(src.val, env, writeTree))
		}
	}
	if directory.taint != nil {
		j.add(directory.taint)
		return
	}
	if !directory.static {
		return
	}
	for _, dir := range directory.values {
		for _, src := range sources {
			if !src.val.static || src.val.glob {
				j.add(j.classifyValue(dir, directory.glob, env))
				continue
			}
			for _, value := range src.val.values {
				if name == "rsync" && strings.HasSuffix(value, "/") {
					j.rsyncContents(value, dir, excluded, env)
				} else {
					j.add(j.classifyValue(filepath.Join(dir, filepath.Base(value)), directory.glob, env))
				}
			}
		}
	}
}

func directoryOperand(path string, env *shEnv) bool {
	if strings.HasSuffix(path, "/") {
		return true
	}
	if abs, ok := env.abs(path); ok {
		info, err := os.Stat(abs)
		return err == nil && info.IsDir()
	}
	return false
}

func (j *judge) rsyncContents(source, dest string, excluded []string, env *shEnv) {
	j.add(j.classifyValue(dest, false, env))
	src, known := env.abs(source)
	into, resolved := env.abs(dest)
	if own := j.ownRoot(); !known || !resolved || own == "" || !strings.HasPrefix(into+"/", own+"/") {
		return
	}
	j.walkChildren(src, func(entry os.DirEntry) (bool, bool) {
		if !containsString(excluded, entry.Name()) {
			j.add(j.classifyAbs(filepath.Join(into, entry.Name()), false, false))
		}
		return false, false
	})
}

func (j *judge) shortOutputs(args []shArg, flat []string, env *shEnv, flags string) {
	options := optionArgs(flat)
	for i := 0; i < len(options); i++ {
		flag, value := shortValue(options[i], flags)
		if flag == 0 {
			continue
		}
		if value != "" {
			if flag == 'o' && args[i].val.static {
				j.add(j.classifyValue(value, args[i].val.glob, env))
			}
		} else if i++; flag == 'o' && i < len(args) {
			j.add(j.classifyWord(args[i].val, env))
		}
	}
}

func (j *judge) yq(args []shArg, flat []string, env *shEnv) {
	if readOnlyProgram("yq", optionArgs(flat)) {
		return
	}
	hasExpression := false
	for i := 0; i < len(args); i++ {
		a := flat[i]
		switch {
		case a == "--from-file":
			i++
			hasExpression = true
		case a == "-o" || a == "-p" || a == "-I" || a == "--input-format" || a == "--output-format" || a == "--indent":
			i++
		case strings.HasPrefix(a, "-"):
		case !hasExpression && (a == "eval" || a == "e" || a == "eval-all" || a == "ea"):
		case !hasExpression:
			hasExpression = true
		default:
			j.add(j.classifyWord(args[i].val, env))
		}
	}
}

func (j *judge) tar(args []shArg, flat []string, env *shEnv) {
	var archive wordValue
	var members []struct {
		arg   wordValue
		scope *shEnv
	}
	var dirs []wordValue
	create, extract, stdout, endOptions := false, false, false, false
	scope := env
	for i := 0; i < len(flat); i++ {
		a := flat[i]
		if a == "--" && !endOptions {
			endOptions = true
			continue
		}
		if endOptions || i > 0 && (!strings.HasPrefix(a, "-") || a == "-") {
			members = append(members, struct {
				arg   wordValue
				scope *shEnv
			}{args[i].val, scope})
			continue
		}
		flag, value, attached := strings.Cut(a, "=")
		kind := byte(0)
		switch {
		case strings.HasPrefix(a, "--"):
			switch flag {
			case "--create":
				create = true
			case "--extract", "--get":
				extract = true
			case "--to-stdout":
				stdout = true
			case "--file":
				kind = 'f'
			case "--directory":
				kind = 'C'
			case "--exclude", "--exclude-from", "--files-from", "--strip-components":
				kind = 'T'
			}
		default:
			short := strings.TrimPrefix(a, "-")
			for k := range short {
				letter := short[k]
				switch letter {
				case 'c':
					create = true
				case 'x':
					extract = true
				case 'O':
					stdout = true
				case 'f', 'C', 'T', 'X':
					kind = letter
					if strings.HasPrefix(a, "-") && k+1 < len(short) {
						value, attached = short[k+1:], true
					}
				}
				if kind != 0 {
					break
				}
			}
		}
		if kind == 0 {
			continue
		}
		var operand wordValue
		if attached {
			operand = wordValue{values: []string{value}, static: args[i].val.static}
		} else if i++; i < len(args) {
			operand = args[i].val
		}
		switch kind {
		case 'f':
			archive = operand
		case 'C':
			dir, known := scope.abs(operand.first())
			if known && operand.static {
				dirs = append(dirs, wordValue{values: []string{dir}, static: true})
				next := *scope
				next.cwd, next.state = dir, cwdKnown
				scope = &next
			}
		}
	}
	if create {
		j.add(j.classifyWord(archive, env))
	} else if extract && !stdout {
		for _, dir := range dirs {
			j.add(j.classifyWord(dir, env))
		}
		for _, member := range members {
			j.add(j.classifyWord(member.arg, member.scope))
		}
	}
}
