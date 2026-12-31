package policy

import "strings"

const (
	codeName     = 'n'
	codeString   = 's'
	codeTemplate = 't'
	maxCodePath  = 4096
)

var (
	codeFiles  = wordSet(`os shutil fs fsp promises Deno File FileUtils IO Bun`)
	codeWrites = wordSet(`remove unlink unlinkSync rename renameSync replace truncate truncateSync chmod chmodSync
		chown rmdir mkdir mkdirSync makedirs rmtree rm rmSync writeFile writeFileSync appendFile appendFileSync
		writeTextFile writeTextFileSync delete touch createWriteStream file_put_contents write copy copy2
		copytree copyfile copyFile copyFileSync move mv cp cpSync symlink symlinkSync link linkSync`)
	codeBareWrites = wordSet(`unlink unlinkSync renameSync truncateSync chmodSync mkdirSync makedirs rmtree rmSync
		writeFile writeFileSync appendFile appendFileSync createWriteStream file_put_contents copytree copyfile
		copyFile copyFileSync cpSync symlinkSync linkSync`)
	codeStatements  = wordSet(`unlink rename copy mkdir rmdir touch chmod`)
	codeModules     = wordSet(`fs node:fs fs/promises node:fs/promises fs-extra`)
	codeShells      = wordSet(`system popen exec execSync execFile execFileSync run call check_call check_output Popen getoutput spawn spawnSync execute`)
	codeRunners     = wordSet(`os subprocess sp child_process childProcess cp Bun Kernel`)
	codeDest        = wordSet(`copy copy2 copytree copyfile copyFile copyFileSync cp cpSync symlink symlinkSync link linkSync`)
	codeTwoTargets  = wordSet(`rename renameSync replace move mv`)
	codePathMethods = wordSet(`write_text write_bytes unlink touch rename replace chmod rmdir mkdir open`)
)

type codeToken struct {
	text string
	kind byte
	span int
}

func scanInlineCode(code, lang string) []codeToken {
	var tokens []codeToken
	var stack []int
	prefix := ""
	for i := 0; i < len(code); {
		start := i
		ch := code[i]
		i++
		switch {
		case ch == ' ' || ch == '\t' || ch == '\r':
			continue
		case ch == '#' && (lang == "python" || lang == "ruby" || lang == "perl" || lang == "awk") ||
			ch == '/' && i < len(code) && code[i] == '/' && lang != "python":
			if end := strings.IndexByte(code[i:], '\n'); end >= 0 {
				i += end
			} else {
				return tokens
			}
			continue
		case ch == '/' && i < len(code) && code[i] == '*' && lang != "python":
			if end := strings.Index(code[i+1:], "*/"); end >= 0 {
				i += end + 3
				continue
			}
			return tokens
		case ch == '\'' || ch == '"' || ch == '`':
			delimiter := code[start:i]
			if lang == "python" && strings.HasPrefix(code[i:], delimiter+delimiter) {
				i += 2
				delimiter = code[start:i]
			}
			from := i
			for i < len(code) && !strings.HasPrefix(code[i:], delimiter) {
				if code[i] == '\\' && i+1 < len(code) {
					i++
				}
				i++
			}
			if i == len(code) {
				return tokens
			}
			value := code[from:i]
			if strings.Contains(value, `\`) && !strings.ContainsAny(prefix, "rR") {
				value = ansiCString(value)
			}
			i += len(delimiter)
			kind := byte(codeString)
			switch {
			case ch == '`' && (lang == "ruby" || lang == "perl"):
				kind = ch
			case ch == '`' && strings.Contains(value, "${"), strings.ContainsAny(prefix, "fF") && strings.Contains(value, "{"):
				kind = codeTemplate
			}
			prefix = ""
			tokens = append(tokens, codeToken{kind: kind, text: value})
			continue
		case isNameStart(ch):
			for i < len(code) && isNameChar(code[i]) {
				i++
			}
			if lang == "python" && i < len(code) && (code[i] == '\'' || code[i] == '"') && i-start < 3 && strings.Trim(code[start:i], "bBfFrRuU") == "" {
				prefix = code[start:i]
				continue
			}
			tokens = append(tokens, codeToken{kind: codeName, text: code[start:i]})
			continue
		case ch == '(' || ch == '[' || ch == '{':
			stack = append(stack, len(tokens))
		case ch == ')' || ch == ']' || ch == '}':
			if n := len(stack); n > 0 {
				open := stack[n-1]
				stack = stack[:n-1]
				if strings.IndexByte("([{", tokens[open].kind) == strings.IndexByte(")]}", ch) {
					tokens[open].span = len(tokens) - open
					tokens = append(tokens, codeToken{kind: ch, span: open - len(tokens)})
					continue
				}
			}
		}
		tokens = append(tokens, codeToken{kind: ch})
	}
	return tokens
}

func trimCodeLines(tokens []codeToken) []codeToken {
	for len(tokens) > 0 && tokens[0].kind == '\n' {
		tokens = tokens[1:]
	}
	for len(tokens) > 0 && tokens[len(tokens)-1].kind == '\n' {
		tokens = tokens[:len(tokens)-1]
	}
	return tokens
}

func nextCodeArg(tokens []codeToken) (arg, rest []codeToken) {
	for i := 0; i < len(tokens); i++ {
		if tokens[i].kind == ',' {
			return trimCodeLines(tokens[:i]), trimCodeLines(tokens[i+1:])
		}
		i += max(tokens[i].span, 0)
	}
	return trimCodeLines(tokens), nil
}

type codeText struct {
	text string
	path bool
}

type codeScope struct {
	home string
	vars map[string]codeText
}

func codeNames(tokens []codeToken, names ...string) bool {
	if len(tokens) < 2*len(names)-1 {
		return false
	}
	for i, name := range names {
		if tokens[2*i].text != name || tokens[2*i].kind != codeName || i > 0 && tokens[2*i-1].kind != '.' {
			return false
		}
	}
	return true
}

func (s *codeScope) expand(value string) string {
	if value == "~" || strings.HasPrefix(value, "~/") {
		return s.home + value[1:]
	}
	return value
}

func (s *codeScope) join(tokens []codeToken) (codeText, bool) {
	joined := ""
	for len(tokens) > 0 {
		var arg []codeToken
		arg, tokens = nextCodeArg(tokens)
		part, ok := s.value(arg)
		if !ok {
			return codeText{}, false
		}
		if joined == "" || strings.HasPrefix(part.text, "/") {
			joined = part.text
		} else {
			joined = strings.TrimSuffix(joined, "/") + "/" + part.text
		}
	}
	return codeText{text: joined, path: true}, joined != ""
}

func (s *codeScope) primary(tokens []codeToken) (codeText, int, bool) {
	if len(tokens) == 0 {
		return codeText{}, 0, false
	}
	first := tokens[0]
	switch first.kind {
	case codeString:
		return codeText{text: first.text}, 1, true
	case codeTemplate:
		text, ok := s.template(first.text)
		return codeText{text: text}, 1, ok
	case '(':
		if first.span <= 0 {
			return codeText{}, 0, false
		}
		inner, ok := s.value(tokens[1:first.span])
		return inner, first.span + 1, ok
	case codeName:
	default:
		return codeText{}, 0, false
	}
	at := 0
	if codeNames(tokens, "pathlib", "Path") {
		at = 2
	}
	call := func(i int) []codeToken {
		if i < len(tokens) && tokens[i].kind == '(' && tokens[i].span > 0 {
			return tokens[i+1 : i+tokens[i].span]
		}
		return nil
	}
	closed := func(i int) (int, bool) {
		ok := i < len(tokens) && tokens[i].kind == '(' && tokens[i].span > 0
		if !ok {
			return 0, false
		}
		return i + tokens[i].span + 1, true
	}
	switch {
	case codeNames(tokens[at:], "Path", "home"):
		end, ok := closed(at + 3)
		return codeText{text: s.home, path: true}, end, ok && s.home != ""
	case tokens[at].text == "Path":
		end, ok := closed(at + 1)
		if !ok {
			return codeText{}, 0, false
		}
		joined, ok := s.join(call(at + 1))
		return joined, end, ok
	case codeNames(tokens, "os", "path", "join"), codeNames(tokens, "os", "path", "expanduser"):
		end, ok := closed(5)
		if !ok {
			return codeText{}, 0, false
		}
		joined, ok := s.join(call(5))
		return codeText{text: s.expand(joined.text)}, end, ok
	case codeNames(tokens, "path", "join"), codeNames(tokens, "path", "resolve"):
		end, ok := closed(3)
		if !ok {
			return codeText{}, 0, false
		}
		joined, ok := s.join(call(3))
		return codeText{text: joined.text}, end, ok
	case codeNames(tokens, "os", "homedir"):
		end, ok := closed(3)
		return codeText{text: s.home}, end, ok && s.home != ""
	case first.text == "homedir":
		end, ok := closed(1)
		return codeText{text: s.home}, end, ok && s.home != ""
	case codeNames(tokens, "process", "env", "HOME"):
		return codeText{text: s.home}, 5, s.home != ""
	case codeNames(tokens, "os", "environ") && len(tokens) > 5 && tokens[3].kind == '[' && tokens[3].span == 2 && tokens[4].text == "HOME":
		return codeText{text: s.home}, 6, s.home != ""
	}
	known, ok := s.vars[first.text]
	return known, 1, ok
}

func (s *codeScope) template(text string) (string, bool) {
	var out strings.Builder
	for {
		open := strings.IndexByte(text, '{')
		if open < 0 {
			out.WriteString(text)
			return out.String(), true
		}
		end := strings.IndexByte(text[open:], '}')
		if end < 0 {
			return "", false
		}
		name := text[open+1 : open+end]
		known, ok := s.vars[name]
		if !ok {
			return "", false
		}
		out.WriteString(strings.TrimSuffix(text[:open], "$"))
		out.WriteString(known.text)
		text = text[open+end+1:]
	}
}

func (s *codeScope) value(tokens []codeToken) (codeText, bool) {
	tokens = trimCodeLines(tokens)
	if len(tokens) >= 3 && tokens[0].kind == codeName && tokens[1].kind == '=' {
		tokens = trimCodeLines(tokens[2:])
	}
	left, at, ok := s.primary(tokens)
	for ok && at < len(tokens) {
		op := tokens[at].kind
		if op == '.' && left.path && at+2 < len(tokens) && tokens[at+2].kind == '(' && tokens[at+2].span == 1 {
			switch tokens[at+1].text {
			case "expanduser":
				left.text = s.expand(left.text)
			case "resolve", "absolute":
			default:
				return codeText{}, false
			}
			at += 4
			continue
		}
		if op != '+' && (op != '/' || !left.path) {
			return codeText{}, false
		}
		right, used, known := s.primary(tokens[at+1:])
		switch {
		case !known:
			return codeText{}, false
		case op == '+':
			left.text += right.text
		case strings.HasPrefix(right.text, "/"):
			left.text = right.text
		default:
			left.text = strings.TrimSuffix(left.text, "/") + "/" + right.text
		}
		at += used + 1
	}
	return left, ok
}

func (s *codeScope) writeMode(arg []codeToken) bool {
	mode, _ := s.value(arg)
	return mode.text != "" && (strings.IndexByte("wax>", mode.text[0]) >= 0 || mode.text[0] == 'r' && strings.Contains(mode.text, "+"))
}

func codeAssignment(tokens []codeToken, at int) ([]codeToken, bool) {
	if at+2 >= len(tokens) || tokens[at+1].kind != '=' || tokens[at+2].kind == '=' {
		return nil, false
	}
	if at > 0 {
		prev := tokens[at-1]
		if prev.kind != ';' && prev.kind != '\n' && prev.text != "const" && prev.text != "let" && prev.text != "var" {
			return nil, false
		}
	}
	return codeStatement(tokens, at+2), true
}

func codeStatement(tokens []codeToken, from int) []codeToken {
	end := from
	for end < len(tokens) && tokens[end].kind != ';' && tokens[end].kind != '\n' {
		end += 1 + max(0, tokens[end].span)
	}
	return tokens[from:min(end, len(tokens))]
}

func (j *judge) codeWrites(code, lang string, env *shEnv) {
	if code == "" {
		return
	}
	scope := &codeScope{home: j.homeDir(env), vars: map[string]codeText{}}
	tokens := scanInlineCode(code, lang)
	for i, token := range tokens {
		if token.kind == '`' {
			j.nested(token.text, env.clone())
		}
		if token.kind != codeName {
			continue
		}
		if expr, ok := codeAssignment(tokens, i); ok {
			if known, ok := scope.value(expr); ok {
				scope.vars[token.text] = known
			} else {
				delete(scope.vars, token.text)
			}
		}
		if lang == "awk" && (token.text == "print" || token.text == "printf") {
			j.awkCodeOutput(tokens[i+1:], scope, env)
		}
		if i+1 >= len(tokens) {
			continue
		}
		next := tokens[i+1]
		statement := lang == "perl" && token.text == "open" ||
			(lang == "perl" || lang == "ruby" || lang == "lua") && next.kind == codeString
		if next.kind == '(' && next.span > 0 {
			j.codeCall(tokens, i, tokens[i+2:i+1+next.span], lang, scope, env)
		} else if statement {
			j.codeCall(tokens, i, codeStatement(tokens, i+1), lang, scope, env)
		}
	}
}

func (s *codeScope) receiver(tokens []codeToken, at int) (name string, known codeText) {
	if at < 2 || tokens[at-1].kind != '.' {
		return "", codeText{}
	}
	last := tokens[at-2]
	switch last.kind {
	case codeName:
		return last.text, s.vars[last.text]
	case ')':
	default:
		return ".", codeText{}
	}
	open := at - 2 + last.span
	if open < 0 || last.span >= 0 {
		return ")", codeText{}
	}
	if open > 0 && tokens[open-1].kind == codeName {
		open--
		if tokens[open].text == "require" {
			if module, ok := s.value(tokens[open+2 : at-2]); ok {
				if codeModules()[module.text] {
					return "fs", codeText{}
				}
				return strings.TrimPrefix(module.text, "node:"), codeText{}
			}
		}
		if open > 1 && tokens[open-1].kind == '.' {
			open -= 2
		}
	}
	if value, ok := s.value(tokens[open : at-1]); ok {
		known = value
	}
	return ")", known
}

func (j *judge) codeCall(tokens []codeToken, at int, args []codeToken, lang string, scope *codeScope, env *shEnv) {
	name := tokens[at].text
	receiver, known := scope.receiver(tokens, at)
	first, rest := nextCodeArg(args)
	second, rest := nextCodeArg(rest)
	writes := codeFiles()[receiver] && codeWrites()[name] ||
		receiver == "" && (codeBareWrites()[name] || (lang == "perl" || lang == "php") && codeStatements()[name])
	add := func(arg []codeToken) {
		if path, ok := scope.value(arg); ok {
			j.codePath(path.text, env)
		}
	}
	switch {
	case codeShells()[name] && (codeRunners()[receiver] || receiver == "" && name != "run" && name != "call" && name != "execute"):
		j.codeShell(name, receiver, args, scope, env)
	case name == "open" && known.path:
		if scope.writeMode(first) {
			j.codePath(known.text, env)
		}
	case name == "open" && lang == "perl":
		third, _ := nextCodeArg(rest)
		if !scope.writeMode(second) {
			return
		}
		if mode, _ := scope.value(second); len(third) == 0 {
			j.codePath(strings.TrimLeft(mode.text, "+> "), env)
		} else {
			add(third)
		}
	case name == "open":
		if scope.writeMode(second) {
			add(first)
		}
	case known.path && codePathMethods()[name]:
		j.codePath(known.text, env)
		if codeTwoTargets()[name] {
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

func (j *judge) codePath(path string, env *shEnv) {
	if len(path) < maxCodePath && !strings.Contains(path, "\n") {
		j.add(j.classifyValue(path, false, env))
	}
}

func (j *judge) awkCodeOutput(tokens []codeToken, scope *codeScope, env *shEnv) {
	for i := 0; i+1 < len(tokens); i++ {
		switch tokens[i].kind {
		case ';', '\n', '}':
			return
		case '>':
			if tokens[i+1].kind == '>' {
				i++
			}
			if i+1 < len(tokens) {
				if path, ok := scope.value(tokens[i+1 : i+2]); ok {
					j.codePath(path.text, env)
				}
			}
			return
		}
		i += max(tokens[i].span, 0)
	}
}

func (j *judge) codeShell(name, receiver string, args []codeToken, scope *codeScope, env *shEnv) {
	first, rest := nextCodeArg(args)
	second, _ := nextCodeArg(rest)
	command, ok := scope.value(first)
	switch {
	case !ok:
		j.codeArgv(nil, first, scope, env)
	case len(second) > 0 && second[0].kind == '[':
		j.codeArgv([]string{command.text}, second, scope, env)
	case receiver != "subprocess" || name == "getoutput" || codeShellFlag(rest):
		j.nested(command.text, env.clone())
	}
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
	if j.depth >= maxNestDepth || len(list) < 2 || list[0].kind != '[' || list[0].span != len(list)-1 {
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
