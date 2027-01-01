package policy

import (
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

var (
	reShellVariable = lazyre.MustCompile(`\$[A-Za-z_{]`)
	codeFiles       = wordSet(`os shutil fs fsp promises Deno File FileUtils IO Bun`)
	codeWrites      = wordSet(`remove unlink unlinkSync rename renameSync replace truncate truncateSync chmod chmodSync
		chown rmdir mkdir mkdirSync makedirs rmtree rm rm_f rm_r rm_rf rmSync writeFile writeFileSync appendFile
		appendFileSync writeTextFile writeTextFileSync delete touch createWriteStream file_put_contents write copy
		copy2 copytree copyfile copyFile copyFileSync move mv cp cp_r cpSync symlink symlinkSync link linkSync`)
	codeBareWrites = wordSet(`unlink unlinkSync renameSync truncateSync chmodSync mkdirSync makedirs rmtree rmSync
		writeFile writeFileSync appendFile appendFileSync createWriteStream file_put_contents copytree copyfile
		copyFile copyFileSync cpSync symlinkSync linkSync`)
	codeStatements  = wordSet(`unlink rename copy mkdir rmdir touch chmod`)
	codeModules     = wordSet(`fs node:fs fs/promises node:fs/promises fs-extra`)
	codeOpens       = wordSet(`open openSync fopen`)
	codeOpeners     = wordSet(`os io codecs gzip bz2 lzma tarfile builtins aiofiles fs fsp promises File IO`)
	codeShells      = wordSet(`system popen exec execSync execFile execFileSync run call check_call check_output Popen getoutput spawn spawnSync execute`)
	codeRunners     = wordSet(`os io IO subprocess sp child_process childProcess cp Bun Kernel`)
	codeDest        = wordSet(`copy copy2 copytree copyfile copyFile copyFileSync cp cp_r cpSync symlink symlinkSync link linkSync`)
	codeTwoTargets  = wordSet(`rename renameSync replace move mv`)
	codePathMethods = wordSet(`write_text write_bytes unlink touch rename replace chmod rmdir mkdir`)
	codeModifiers   = wordSet(`or and if unless while until for foreach do`)
)

func (j *judge) codeWrites(code, lang string, env *shEnv) {
	if code == "" {
		return
	}
	env = env.clone()
	scope := &codeScope{judge: j, env: env, lang: lang, spawns: strings.Contains(code, "child_process"), vars: map[string]codeText{}}
	tokens := scanInlineCode(code, lang)
	for i, token := range tokens {
		scope.bind(tokens, i)
		switch {
		case token.kind == '`':
			j.nested(token.text, env.clone())
		case codeScripts()[lang] && (token.kind == codeString || token.kind == codeTemplate) && codeKind(tokens, i-1) == '$' && codeKind(tokens, i+1) != '.':
			if command, ok := scope.value(tokens[i : i+1]); ok {
				j.nested(command.text, env.clone())
			}
		}
		if token.kind != codeName || i+1 == len(tokens) {
			continue
		}
		if lang == "awk" && (token.text == "print" || token.text == "printf") {
			j.awkCodeOutput(tokens[i+1:], scope, env)
		}
		next := tokens[i+1]
		statement := lang == "perl" && token.text == "open" || (lang == "perl" || lang == "ruby") && token.text == "chdir" ||
			(lang == "perl" || lang == "ruby" || lang == "lua") && next.kind == codeString
		if next.kind == '(' && next.span > 0 {
			j.codeCall(tokens, i, tokens[i+2:i+1+next.span], scope, env)
		} else if statement {
			j.codeCall(tokens, i, codeOperands(codeStatement(tokens, i+1)), scope, env)
		}
	}
}

func codeOperands(tokens []codeToken) []codeToken {
	for i := 0; i < len(tokens); i++ {
		double := codeKind(tokens, i+1) == tokens[i].kind && (tokens[i].kind == '|' || tokens[i].kind == '&')
		if double || tokens[i].kind == codeName && codeModifiers()[tokens[i].text] {
			return tokens[:i]
		}
		i += max(0, tokens[i].span)
	}
	return tokens
}

func codeChainStart(tokens []codeToken, at int) int {
	for {
		if tokens[at].span < 0 {
			at += tokens[at].span
			if codeKind(tokens, at-1) == codeName {
				at--
			}
		}
		if at < 2 || tokens[at-1].kind != '.' {
			return at
		}
		at -= 2
	}
}

func (s *codeScope) receiver(tokens []codeToken, at int) (name string, known codeText) {
	if at < 2 || tokens[at-1].kind != '.' {
		return "", codeText{}
	}
	last := tokens[at-2]
	switch {
	case last.kind == codeName && codeKind(tokens, at-3) != '.':
		return last.text, s.vars[last.text]
	case last.kind == codeName:
		return last.text, codeText{}
	case last.kind != ')' || last.span >= 0:
		return ".", codeText{}
	}
	open := codeChainStart(tokens, at-2)
	if tokens[open].text == "require" && open+1 == at-2+last.span {
		module, _ := s.value(tokens[open+2 : at-2])
		if codeModules()[module.text] {
			return "fs", codeText{}
		}
		return strings.TrimPrefix(module.text, "node:"), codeText{}
	}
	known, _ = s.value(tokens[open : at-1])
	return ")", known
}

func (s *codeScope) openMode(args []codeToken, positional bool) string {
	for first := true; len(args) > 0; first = false {
		var arg []codeToken
		arg, args = nextCodeArg(args)
		name, value := codeKeyword(arg)
		if name != "mode" && (name != "" || !first || !positional) {
			continue
		}
		if mode, ok := s.value(value); ok {
			return mode.text
		}
		if codeKind(value, 0) == codeString {
			return value[0].text
		}
	}
	return ""
}

func codeModeWrites(mode string) bool {
	return mode != "" && (strings.IndexByte("wax>", mode[0]) >= 0 || strings.Contains(mode, "+"))
}

func (s *codeScope) runsCommand(name, receiver string) bool {
	switch {
	case !codeShells()[name]:
		return false
	case codeRunners()[receiver]:
		return true
	case receiver != "" || name == "run" || name == "call" || name == "execute":
		return false
	case codeScripts()[s.lang]:
		return s.spawns
	}
	return name != "exec" || s.lang != "python"
}

func (j *judge) codeCall(tokens []codeToken, at int, args []codeToken, scope *codeScope, env *shEnv) {
	name := tokens[at].text
	receiver, known := scope.receiver(tokens, at)
	first, rest := nextCodeArg(args)
	writes := codeBareWrites()[name] || codeFiles()[receiver] && codeWrites()[name] ||
		receiver == "" && scope.sigils() && codeStatements()[name]
	add := func(arg []codeToken) {
		_, arg = codeKeyword(arg)
		if path, ok := scope.value(arg); ok {
			j.codePath(path.text, env)
		}
	}
	second, _ := nextCodeArg(rest)
	switch {
	case name == "chdir":
		dir, ok := scope.value(first)
		codeDirectory(env, dir.text, ok)
	case scope.runsCommand(name, receiver):
		j.codeShell(name, receiver, args, scope, env)
	case known.path && codeOpens()[name]:
		if codeModeWrites(scope.openMode(args, true)) {
			j.codePath(known.text, env)
		}
	case known.path && codePathMethods()[name]:
		j.codePath(known.text, env)
		if codeTwoTargets()[name] {
			add(first)
		}
	case codeOpens()[name] && scope.lang == "perl":
		j.perlOpen(rest, scope, env)
	case codeOpens()[name] && (receiver == "" || codeOpeners()[receiver]):
		if codeModeWrites(scope.openMode(rest, true)) {
			add(first)
		}
	case !writes:
	case codeDest()[name]:
		add(second)
	default:
		add(first)
		if codeTwoTargets()[name] {
			add(second)
		}
	}
}

func (j *judge) perlOpen(args []codeToken, scope *codeScope, env *shEnv) {
	first, rest := nextCodeArg(args)
	mode, _ := scope.value(first)
	target, _ := nextCodeArg(rest)
	writes := strings.HasPrefix(mode.text, ">") || strings.HasPrefix(mode.text, "+")
	if len(target) == 0 && writes {
		j.codePath(strings.TrimLeft(mode.text, "+<> "), env)
	} else if path, ok := scope.value(target); ok && writes {
		j.codePath(path.text, env)
	}
}

func (j *judge) codePath(path string, env *shEnv) {
	if len(path) < maxCodePath && !strings.Contains(path, "\n") && !reShellVariable.MatchString(path) {
		j.add(j.classifyValue(path, false, env))
	}
}

func codeDirectory(env *shEnv, dir string, known bool) {
	switch {
	case !known:
		env.cwd, env.state = "", cwdOutside
	case filepath.IsAbs(dir):
		env.cwd, env.state = filepath.Clean(dir), cwdKnown
	case env.state == cwdKnown:
		env.cwd = filepath.Join(env.cwd, dir)
	}
}

func (j *judge) awkCodeOutput(tokens []codeToken, scope *codeScope, env *shEnv) {
	for i := 0; i+1 < len(tokens); i++ {
		switch tokens[i].kind {
		case ';', '\n', '}':
			return
		case '>', '|':
			piped := tokens[i].kind == '|'
			if tokens[i+1].kind == tokens[i].kind {
				i++
			}
			if end := codeKind(tokens, i+2); end != 0 && strings.IndexByte(";\n}", end) < 0 {
				return
			}
			value, ok := scope.value(tokens[min(i+1, len(tokens)):min(i+2, len(tokens))])
			switch {
			case ok && piped:
				j.nested(value.text, env.clone())
			case ok:
				j.codePath(value.text, env)
			}
			return
		}
		i += max(tokens[i].span, 0)
	}
}

func (j *judge) codeShell(name, receiver string, args []codeToken, scope *codeScope, env *shEnv) {
	first, rest := nextCodeArg(args)
	env = env.clone()
	scope.commandOptions(rest, env, false)
	_, first = codeKeyword(first)
	second, _ := nextCodeArg(rest)
	command, ok := scope.value(first)
	switch {
	case !ok:
		j.codeArgv(nil, first, scope, env)
	case codeKind(second, 0) == '[':
		j.codeArgv([]string{command.text}, second, scope, env)
	case receiver != "subprocess" && receiver != "sp" || name == "getoutput" || codeShellFlag(rest):
		j.nested(command.text, env)
	}
}

func (s *codeScope) commandOptions(options []codeToken, env *shEnv, object bool) {
	scripts := codeScripts()[s.lang]
	for len(options) > 0 {
		var arg []codeToken
		arg, options = nextCodeArg(options)
		first, second := codeKind(arg, 0), codeKind(arg, 1)
		switch {
		case len(arg) > 2 && (first == codeName || first == codeString) && (second == '=' || second == ':'):
			s.commandOption(arg[0].text, arg[2:], env)
		case scripts && first == '{' && arg[0].span == len(arg)-1 && !object:
			s.commandOptions(arg[1:len(arg)-1], env, true)
		case scripts && first == codeName && len(arg) == 1 && (!object || arg[0].text == "cwd"):
			s.commandOption("cwd", arg, env)
		case scripts && first == '.' && second == '.', s.lang == "python" && first == '*' && second == '*':
			codeDirectory(env, "", false)
		}
	}
}

func (s *codeScope) commandOption(name string, value []codeToken, env *shEnv) {
	known, ok := s.value(value)
	switch name {
	case "cwd", "chdir":
		codeDirectory(env, known.text, ok)
	case "env":
		if len(value) == 1 {
			codeHome(env, "", false)
		}
		for i, token := range value {
			if kind := codeKind(value, i+1); token.text == "HOME" && (kind == ':' || kind == '=') {
				home, _ := nextCodeArg(value[i+2:])
				if end := codeGroupEnd(home); end >= 0 {
					home = home[:end]
				}
				known, ok = s.value(home)
				codeHome(env, known.text, ok)
			}
		}
	}
}

func codeGroupEnd(tokens []codeToken) int {
	for i, token := range tokens {
		if token.span < 0 && i+token.span < 0 {
			return i
		}
	}
	return -1
}

func codeShellFlag(args []codeToken) bool {
	for i := 0; i+2 < len(args); i++ {
		if args[i].text == "shell" && args[i+1].kind == '=' && args[i+2].text == "True" {
			return true
		}
	}
	return false
}

func (j *judge) codeArgv(words []string, list []codeToken, scope *codeScope, env *shEnv) {
	if j.depth >= maxNestDepth || codeKind(list, 0) != '[' || list[0].span != len(list)-1 {
		return
	}
	for args := list[1 : len(list)-1]; len(args) > 0; {
		var arg []codeToken
		arg, args = nextCodeArg(args)
		word, ok := scope.value(arg)
		if !ok {
			return
		}
		words = append(words, word.text)
	}
	if argv, inner := j.unwrapCommand(literalVCSArgs(nil, words), env.clone()); len(argv) != 0 {
		j.depth++
		j.program(&shCommand{}, argv, inner, nil, "")
		j.depth--
	}
}
