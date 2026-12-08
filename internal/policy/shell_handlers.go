package policy

import (
	"path/filepath"
	"regexp"
	"strings"
)

var (
	reKitMention    = regexp.MustCompile(`(^|[^A-Za-z0-9_])\.substrate([^A-Za-z0-9_.-]|$)`)
	xargsValueFlags = wordSet("-n -I -P -L -d -s -E -j --max-args --max-procs --delimiter")
	fdExecFlags     = wordSet("-x --exec -X --exec-batch")
)

const codeWriteTemplate = `open\s*\([^)]*N[^)]*,\s*['"](?:[wax]|r\+)` +
	`|open\s*\(?[^;\n]*['"]>>?['"]\s*,[^;\n]*N` +
	`|(?:os|shutil|fs|fsp|promises|Deno|File|FileUtils|IO)\s*\.\s*(?:remove|unlink|rename|replace|truncate|chmod|chown|symlink|link|rmdir|mkdir|makedirs|rmtree|copy|move|rm|cp|write|delete|appendFile|touch|mv)\w*\s*\(?[^)\n]*N` +
	`|(?:writeFileSync|appendFileSync|unlinkSync|rmSync|renameSync|copyFileSync|truncateSync|createWriteStream|chmodSync|mkdirSync|cpSync|file_put_contents|unlink)\s*\(?[^)\n]*N` +
	`|Path\s*\([^)]*N[^)]*\)\s*\.\s*(?:write_text|write_bytes|unlink|touch|rename|replace|chmod|rmdir|mkdir|open\s*\(\s*['"](?:[wax]|r\+))` +
	`|(?:^|[^=>-])>>?\s*['"]?[^'"\s;|&)]*N`

type codeTarget struct {
	write   *regexp.Regexp
	finding *finding
}

func (j *judge) codeTargets() []codeTarget {
	if j.targets != nil {
		return j.targets
	}
	add := func(needle string, f *finding) {
		if re, err := regexp.Compile(strings.ReplaceAll(codeWriteTemplate, "N", needle)); err == nil {
			j.targets = append(j.targets, codeTarget{write: re, finding: f})
		}
	}
	add(regexp.QuoteMeta(baselineName), &finding{level: LevelBlock, path: baselineName, label: "baseline"})
	add(`\.substrate(?:/|\b)`, &finding{level: LevelBlock, path: kitDirName, label: "vendored kit"})
	for _, needle := range j.codeNeedles() {
		add(regexp.QuoteMeta(needle), &finding{level: LevelBlock, path: needle, label: "protected_paths"})
	}
	return j.targets
}

func (j *judge) codeWrites(code string) {
	for _, target := range j.codeTargets() {
		if target.write.MatchString(code) {
			j.add(target.finding)
		}
	}
}

func (j *judge) shell(c *shCommand, args []shArg, flat []string, env *shEnv, upstreamText string) {
	for i, a := range flat {
		if len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.HasSuffix(a, "c") {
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
			j.operands(args[i+1:], env, true)
			return
		}
	}
	if body, ok := j.stdinText(c, env); ok {
		j.nested(body, env.clone())
		return
	}
	if upstreamText != "" {
		j.add(j.opaque(upstreamText))
	}
}

func (j *judge) interpreter(c *shCommand, name string, args []shArg, flat []string, env *shEnv, upstreamText string) {
	codeFlags := shInlineCode[name]
	hadCode := false
	var files []shArg
	skip := false
	for i, a := range flat {
		switch {
		case skip:
			skip = false
		case containsString(codeFlags, a) && i+1 < len(flat):
			j.codeWrites(flat[i+1])
			hadCode, skip = true, true
		case a == "-m" && i+1 < len(flat) && flat[i+1] == "json.tool":
			return
		case strings.HasPrefix(a, "-") && a != "-":
		default:
			files = append(files, args[i])
		}
	}
	switch {
	case name == "perl" && hasShortFlag(flat, 'i'):
		j.operands(files, env, false)
	case hadCode:
		j.operands(files, env, true)
	case len(files) > 0 && files[0].val.first() != "-":
		j.operands(files[1:], env, true)
	default:
		if body, ok := j.stdinText(c, env); ok {
			j.codeWrites(body)
		} else {
			j.codeWrites(upstreamText)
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
			j.codeWrites(a)
		case inPlace:
			j.operands(args[i:i+1], env, false)
		}
	}
}

func (j *judge) execCommand(args []shArg, flat []string, start int, env *shEnv) (int, bool) {
	end := start
	for end < len(flat) && flat[end] != ";" && flat[end] != "+" {
		end++
	}
	if start >= end || readOnlyCommand(args[start:end]) {
		return end, true
	}
	j.program(&shCommand{}, args[start:end], env, nil, "")
	return end, false
}

func (j *judge) find(args []shArg, flat []string, env *shEnv) *finding {
	var named, root *finding
	acting, negated, inExpression, anyRoot, reach := false, false, false, false, false
	for i := 0; i < len(flat); i++ {
		a := flat[i]
		wasNegated := negated
		negated = false
		switch {
		case a == "!" || a == "-not":
			negated, inExpression = true, true
		case fdExecFlags[a] || a == "-exec" || a == "-execdir" || a == "-ok" || a == "-okdir":
			end, readOnly := j.execCommand(args, flat, i+1, env)
			acting = acting || !readOnly
			i = end
		case findActions[a]:
			acting = true
		case findNameTests[a] && i+1 < len(flat):
			pruned := i+2 < len(flat) && flat[i+2] == "-prune"
			if named == nil && !wasNegated && !pruned {
				named = j.namePattern(flat[i+1])
			}
			inExpression = true
			i++
		case strings.HasPrefix(a, "-") || a == "(" || a == ")":
			inExpression = true
		case !inExpression:
			anyRoot = true
			reach = reach || j.reachesGoverned(args[i].val, env)
			if root == nil {
				root = j.classifyWord(args[i].val, env)
			}
		}
	}
	switch {
	case root != nil:
		named = root
	case anyRoot && !reach, !anyRoot && !j.reachesGoverned(wordValue{values: []string{"."}, static: true}, env):
		named = nil
	}
	if acting {
		j.add(named)
		return nil
	}
	if named != nil {
		j.produced = named
	}
	return named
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

func (j *judge) vcs(args []shArg, flat []string, env *shEnv, valueFlags, groups, readOnly, treeSafe map[string]bool) *finding {
	sub, rest := subcommand(flat, valueFlags, groups)
	if sub == "" {
		return nil
	}
	scope := env
	for _, flag := range [...]string{"-C", "-R", "--repository"} {
		if dir := flagValue(flat, flag); dir != "" && valueFlags[flag] {
			scope = env.clone()
			j.chdir([]string{dir}, scope)
		}
	}
	operands := args[len(args)-len(rest):]
	first := ""
	if ops := operandsOf(rest); len(ops) > 0 {
		first = ops[0]
	}
	switch {
	case sub == "ls-files" || sub == "file/list" || sub == "files":
		if f := j.firstGoverned(operands, scope, false); f != nil {
			j.produced = f
			return f
		}
	case readOnly[sub] || treeSafe[sub]:
	case (sub == "stash" || sub == "worktree") && (first == "list" || first == "show"):
	case sub == "rm" && hasLongFlag(rest, "--cached"):
	default:
		j.operands(operands, scope, false)
	}
	return nil
}

func (j *judge) tar(args []shArg, flat []string, env *shEnv) {
	if len(flat) == 0 {
		return
	}
	mode := flat[0]
	if strings.HasPrefix(mode, "--") {
		mode = ""
	}
	create := strings.ContainsRune(mode, 'c') || hasLongFlag(flat, "--create")
	extract := strings.ContainsRune(mode, 'x') || hasLongFlag(flat, "--extract", "--get")
	archive := -1
	for i, a := range flat {
		if (a == "-f" || a == "--file" || (i == 0 && mode != "" && strings.HasSuffix(mode, "f"))) && i+1 < len(flat) {
			archive = i + 1
			break
		}
	}
	switch {
	case create && archive >= 0:
		j.operands(args[archive:archive+1], env, false)
	case extract && !hasShortFlag(flat, 'O') && !hasLongFlag(flat, "--to-stdout") && archive >= 0:
		j.operands(args[archive+1:], env, false)
	}
}

func hiddenFromGlob(pattern, match string) bool {
	want, got := strings.Split(pattern, "/"), strings.Split(match, "/")
	if len(want) != len(got) {
		return false
	}
	for i := range want {
		if strings.HasPrefix(got[i], ".") && !strings.HasPrefix(want[i], ".") && strings.ContainsAny(want[i], "*?[") {
			return true
		}
	}
	return false
}
