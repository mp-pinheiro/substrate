package policy

import "strings"

const maxCodePath = 4096

var (
	codePathTypes    = wordSet(`Path PosixPath`)
	codeJoins        = wordSet(`os.path.join os.path.abspath os.path.realpath os.path.normpath path.join path.resolve path.normalize str String File.join File.expand_path`)
	codeHere         = wordSet(`os.getcwd process.cwd Dir.pwd`)
	codeIndents      = wordSet(`python ruby lua`)
	codeDeclares     = wordSet(`const let var my our local`)
	codeConditions   = wordSet(`if while for switch with`)
	codeEnvironments = wordSet(`os.environ process.env ENV os.getenv os.environ.get`)
)

type codeText struct {
	text  string
	path  bool
	level int
}

type codeBinding struct {
	name  string
	level int
}

type codeScope struct {
	judge    *judge
	env      *shEnv
	lang     string
	spawns   bool
	declares int
	level    int
	vars     map[string]codeText
	bound    []codeBinding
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

func codeStatement(tokens []codeToken, from int) []codeToken {
	end := from
	for end < len(tokens) && tokens[end].kind != ';' && tokens[end].kind != '\n' {
		end += 1 + max(0, tokens[end].span)
	}
	return tokens[from:min(end, len(tokens))]
}

func codeKind(tokens []codeToken, at int) byte {
	if at < 0 || at >= len(tokens) {
		return 0
	}
	return tokens[at].kind
}

func codeKeyword(arg []codeToken) (string, []codeToken) {
	if kind := codeKind(arg, 1); codeKind(arg, 0) == codeName && (kind == '=' || kind == ':') && codeKind(arg, 2) != '=' {
		return arg[0].text, trimCodeLines(arg[2:])
	}
	return "", arg
}

func (s *codeScope) sigils() bool {
	return s.lang == "perl" || s.lang == "php"
}

func (s *codeScope) home() string {
	return s.judge.homeDir(s.env)
}

func (s *codeScope) here() (string, bool) {
	return s.env.cwd, s.env.state == cwdKnown
}

func (s *codeScope) expand(value string) string {
	if value == "~" || strings.HasPrefix(value, "~/") {
		return s.home() + value[1:]
	}
	return value
}

func joinCodePath(left, right string) string {
	if left == "" || strings.HasPrefix(right, "/") {
		return right
	}
	return strings.TrimSuffix(left, "/") + "/" + right
}

func (s *codeScope) join(tokens []codeToken) (string, bool) {
	joined := ""
	for len(tokens) > 0 {
		var arg []codeToken
		arg, tokens = nextCodeArg(tokens)
		part, ok := s.value(arg)
		if !ok {
			return "", false
		}
		joined = joinCodePath(joined, part.text)
		if len(joined) > maxCodePath {
			return "", false
		}
	}
	return joined, true
}

func (s *codeScope) template(text string) (string, bool) {
	var out strings.Builder
	for out.Len() <= maxCodePath {
		open := strings.IndexByte(text, '{')
		if open < 0 {
			out.WriteString(text)
			return out.String(), true
		}
		end := strings.IndexByte(text[open:], '}')
		if end < 0 {
			return "", false
		}
		known, ok := s.vars[text[open+1:open+end]]
		if !ok {
			return "", false
		}
		out.WriteString(strings.TrimRight(text[:open], "$#"))
		out.WriteString(known.text)
		text = text[open+end+1:]
	}
	return "", false
}

func (s *codeScope) value(tokens []codeToken) (codeText, bool) {
	tokens = trimCodeLines(tokens)
	left, at, ok := s.primary(tokens)
	for ok && at < len(tokens) {
		if call := codeKind(tokens, at+2) == '(' && tokens[at+2].span > 0; tokens[at].kind == '.' && left.path && call {
			end := at + 2 + tokens[at+2].span
			switch tokens[at+1].text {
			case "expanduser":
				left.text = s.expand(left.text)
			case "resolve", "absolute":
			case "joinpath":
				more, known := s.join(tokens[at+3 : end])
				if !known {
					return codeText{}, false
				}
				left.text = joinCodePath(left.text, more)
			default:
				return codeText{}, false
			}
			at = end + 1
			continue
		}
		op := tokens[at].kind
		if op != '+' && (op != '.' || !s.sigils()) && (op != '/' || !left.path) {
			return codeText{}, false
		}
		right, used, known := s.primary(tokens[at+1:])
		if !known || len(left.text)+len(right.text) > maxCodePath {
			return codeText{}, false
		}
		if op == '/' {
			left.text = joinCodePath(left.text, right.text)
		} else {
			left.text += right.text
		}
		at += used + 1
	}
	return left, ok
}

func (s *codeScope) primary(tokens []codeToken) (codeText, int, bool) {
	skip := 0
	if s.sigils() && codeKind(tokens, 0) == '$' && codeKind(tokens, 1) == codeName {
		skip = 1
	}
	tokens = tokens[skip:]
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
		if known, ok := s.vars[first.text]; ok {
			return known, skip + 1, true
		}
		return s.builtin(tokens)
	}
	return codeText{}, 0, false
}

func (s *codeScope) builtin(tokens []codeToken) (codeText, int, bool) {
	name, end := tokens[0].text, 1
	for codeKind(tokens, end) == '.' && codeKind(tokens, end+1) == codeName {
		name += "." + tokens[end+1].text
		end += 2
	}
	span := 0
	if kind := codeKind(tokens, end); kind == '(' || kind == '[' {
		span = tokens[end].span
	}
	if span <= 0 {
		switch name {
		case "__dirname", "import.meta.dir":
			here, ok := s.here()
			return codeText{text: here}, end, ok
		case "process.env.HOME":
			home := s.home()
			return codeText{text: home}, end, home != ""
		}
		return codeText{}, 0, false
	}
	args := tokens[end+1 : end+span]
	end += span + 1
	last := name[strings.LastIndexByte(name, '.')+1:]
	owner := strings.TrimSuffix(name, "."+last)
	owner = owner[strings.LastIndexByte(owner, '.')+1:]
	switch {
	case codePathTypes()[last]:
		text, ok := s.join(args)
		if text == "" {
			text = "."
		}
		return codeText{text: text, path: true}, end, ok
	case codePathTypes()[owner] && last == "cwd" || codeHere()[name]:
		here, ok := s.here()
		return codeText{text: here, path: last == "cwd" && owner != "process"}, end, ok
	case codePathTypes()[owner] && last == "home" || name == "os.homedir" || name == "homedir" || name == "Dir.home",
		codeEnvironments()[name] && len(args) == 1 && args[0].text == "HOME":
		home := s.home()
		return codeText{text: home, path: last == "home" && owner != "Dir"}, end, home != ""
	case codeJoins()[name], name == "os.path.expanduser":
		text, ok := s.join(args)
		if name == "os.path.expanduser" || name == "File.expand_path" {
			text = s.expand(text)
		}
		return codeText{text: text}, end, ok && text != ""
	}
	return codeText{}, 0, false
}

func (s *codeScope) forget(tokens []codeToken) {
	for _, token := range tokens {
		if token.kind == codeName {
			delete(s.vars, token.text)
		}
	}
}

func (s *codeScope) forgetTargets(tokens []codeToken, stop byte) {
	for i := 0; i < len(tokens); i++ {
		switch token := tokens[i]; {
		case token.kind == '\n' || token.kind == ';' || token.kind == '=' || token.kind == stop ||
			token.kind == codeName && (token.text == "in" || token.text == "of" || token.text == "from"):
			return
		case token.span > 0:
			s.forget(tokens[i+1 : i+token.span])
			i += token.span
		case token.kind == codeName:
			delete(s.vars, token.text)
		}
	}
}

func (s *codeScope) set(name string, value codeText) {
	value.level = s.level
	s.vars[name] = value
	s.bound = append(s.bound, codeBinding{name, s.level})
}

func (s *codeScope) enter(level int) {
	s.level = level
	for n := len(s.bound); n > 0 && s.bound[n-1].level > level; n-- {
		last := s.bound[n-1]
		if s.vars[last.name].level == last.level {
			delete(s.vars, last.name)
		}
		s.bound = s.bound[:n-1]
	}
}

func (s *codeScope) block(tokens []codeToken, at int) {
	token := tokens[at]
	switch {
	case codeIndents()[s.lang]:
		if next := codeKind(tokens, at+1); token.kind == '\n' && next != '\n' && next != 0 {
			s.enter(len(token.text))
		}
	case s.lang == "awk":
	case token.kind == '{' && token.span > 0:
		s.enter(s.level + 1)
	case token.kind == '}' && token.span < 0:
		s.enter(s.level - 1)
	}
}

func (s *codeScope) statementStart(tokens []codeToken, at int) bool {
	if s.sigils() && codeKind(tokens, at-1) == '$' {
		at--
	}
	switch kind := codeKind(tokens, at-1); kind {
	case 0, ';', '\n':
		return true
	case ':':
		return s.lang == "python"
	case '{', '}':
		return s.lang != "python"
	case codeName:
		return codeDeclares()[tokens[at-1].text]
	case ',':
		return at < s.declares
	}
	return false
}

func (s *codeScope) assigned(tokens []codeToken, at int) ([]codeToken, bool) {
	end := at + 1
	if codeKind(tokens, end) == ':' && (s.lang == "python" || codeScripts()[s.lang]) {
		for end < len(tokens) && strings.IndexByte("=\n;,)", tokens[end].kind) < 0 {
			end += 1 + max(0, tokens[end].span)
		}
	}
	if codeKind(tokens, end) != '=' || strings.IndexByte("=>~", codeKind(tokens, end+1)) >= 0 {
		return nil, false
	}
	value := codeStatement(tokens, end+1)
	if s.lang != "python" {
		value, _ = nextCodeArg(value)
	}
	return value, true
}

func codeReassigned(tokens []codeToken, at int) bool {
	end := at
	for end < len(tokens) && strings.IndexByte("+-*/%|&.?^:", tokens[end].kind) >= 0 {
		end++
	}
	return end > at && codeKind(tokens, end) == '=' && codeKind(tokens, end+1) != '='
}

func (s *codeScope) bind(tokens []codeToken, at int) {
	s.block(tokens, at)
	token := tokens[at]
	if end := at + token.span + 1; (token.kind == '(' || token.kind == '[') && token.span > 0 &&
		codeKind(tokens, end) == '=' && codeKind(tokens, end+1) != '=' && codeKind(tokens, end+1) != '>' && s.statementStart(tokens, at) {
		s.forget(tokens[at+1 : end-1])
	}
	arrow := codeKind(tokens, at+1) == '=' && codeKind(tokens, at+2) == '>'
	switch {
	case token.kind == ')' && token.span < 0:
		owner := at + token.span - 1
		method := s.lang != "python" && codeKind(tokens, at+1) == '{' && (owner < 0 || !codeConditions()[tokens[owner].text])
		if arrow || method {
			s.forget(tokens[at+token.span : at])
		}
	case s.lang == "python" && token.span > 0:
		for i := at + 1; i < at+token.span; i++ {
			if tokens[i].kind == codeName && tokens[i].text == "for" {
				s.forgetTargets(tokens[i+1:at+token.span], 0)
			}
			i += max(0, tokens[i].span)
		}
	case token.kind == '|' && s.lang == "ruby":
		for end := at + 1; end < len(tokens) && (tokens[end].kind == codeName || tokens[end].kind == ','); end++ {
			if codeKind(tokens, end+1) == '|' {
				s.forget(tokens[at+1 : end+1])
			}
		}
	case token.kind == codeName:
		s.bindName(tokens, at, arrow)
	}
}

func (s *codeScope) bindName(tokens []codeToken, at int, arrow bool) {
	name := tokens[at].text
	rest := tokens[at+1:]
	if name == "environ" || name == "env" || name == "ENV" {
		s.bindHome(rest)
	}
	switch {
	case codeKind(tokens, at-1) == '.':
		return
	case codeDeclares()[name]:
		if name == "const" || name == "let" || name == "var" {
			s.declares = at + 1 + len(codeStatement(tokens, at+1))
		}
		s.forgetTargets(rest, 0)
		return
	case name == "for" || name == "import":
		s.forgetTargets(rest, 0)
		return
	case s.lang == "python" && (name == "lambda" || name == "case"):
		s.forgetTargets(rest, ':')
		return
	case s.lang == "python" && name == "class":
		s.level++
		return
	case name == "as":
		end := min(2, len(rest))
		if end != 0 && rest[0].span > 0 {
			end = rest[0].span
		}
		s.forget(rest[:end])
		return
	case name == "def" || name == "function" || name == "sub":
		for i := 0; i < min(2, len(rest)); i++ {
			if rest[i].kind == '(' && rest[i].span > 0 {
				s.forget(rest[i+1 : i+rest[i].span])
			}
		}
		if s.lang == "python" {
			s.level++
		}
		return
	}
	start := s.statementStart(tokens, at)
	value, assigned := s.assigned(tokens, at)
	switch {
	case arrow || codeReassigned(tokens, at+1):
		delete(s.vars, name)
	case start && assigned:
		if known, ok := s.value(value); ok {
			s.set(name, known)
		} else {
			delete(s.vars, name)
		}
	case start && codeKind(rest, 0) == ',':
		if targets := codeStatement(tokens, at); s.hasTargets(targets) {
			s.forgetTargets(targets, 0)
		}
	}
}

func (s *codeScope) hasTargets(statement []codeToken) bool {
	for i := 0; i < len(statement); i++ {
		if statement[i].kind == '=' {
			return codeKind(statement, i+1) != '='
		}
		i += max(0, statement[i].span)
	}
	return false
}

func (s *codeScope) bindHome(rest []codeToken) {
	value := 0
	switch {
	case codeKind(rest, 0) == '[' && rest[0].span == 2 && rest[1].text == "HOME":
		value = 4
	case codeKind(rest, 0) == '.' && codeKind(rest, 1) == codeName && rest[1].text == "HOME":
		value = 3
	}
	if value != 0 && codeKind(rest, value-1) == '=' && codeKind(rest, value) != '=' {
		home, ok := s.value(codeStatement(rest, value))
		codeHome(s.env, home.text, ok)
	}
}

func codeHome(env *shEnv, home string, known bool) {
	env.forget("HOME")
	if known {
		env.vars["HOME"] = []string{home}
	} else {
		env.outside["HOME"] = true
	}
}
