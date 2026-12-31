package policy

import "strings"

type shAssign struct {
	name  string
	value shWord
	array []shWord
}

type shCommand struct {
	assigns   []shAssign
	words     []shWord
	redirects []shRedirect
	group     *shList
	subshell  bool
	function  bool
	negated   bool
	loopVar   string
	loopWords []shWord
}

type shPipeline struct {
	cmds       []*shCommand
	background bool
	andNext    bool
}

type shList struct {
	pipelines []*shPipeline
}

type shParser struct {
	toks   []shToken
	pos    int
	failed bool
}

func parseShell(src string) (*shList, bool) {
	toks, ok := lexShell(src)
	if !ok {
		return nil, false
	}
	p := &shParser{toks: toks}
	list := p.list("")
	if p.failed || p.pos < len(p.toks) {
		return nil, false
	}
	return list, true
}

func (p *shParser) tok() *shToken {
	if p.pos >= len(p.toks) {
		return nil
	}
	return &p.toks[p.pos]
}

func (p *shParser) isOp(ops ...string) bool {
	t := p.tok()
	if t == nil || t.kind != tokOp {
		return false
	}
	for _, op := range ops {
		if t.op == op {
			return true
		}
	}
	return false
}

func (p *shParser) keyword() string {
	t := p.tok()
	if t == nil || t.kind != tokWord {
		return ""
	}
	text, _ := t.word.plain()
	return text
}

func (p *shParser) atEnd(end string) bool {
	if p.tok() == nil {
		return true
	}
	if end == ")" {
		return p.isOp(")")
	}
	if end == "esac-arm" {
		return p.isOp(";;", ";&", ";;&") || p.keyword() == "esac"
	}
	return end != "" && p.keyword() == end
}

func (p *shParser) list(end string) *shList {
	list := &shList{}
	for !p.failed {
		for p.isOp(";", "\n", "&", "&&", "||") {
			p.pos++
		}
		if p.atEnd(end) {
			return list
		}
		if p.isOp(")", ";;", ";&", ";;&") {
			p.failed = true
			return list
		}
		pipeline := &shPipeline{}
		for !p.failed {
			pipeline.cmds = append(pipeline.cmds, p.command(end)...)
			if !p.isOp("|", "|&") {
				break
			}
			p.pos++
			for p.isOp("\n") {
				p.pos++
			}
		}
		pipeline.background = p.isOp("&")
		pipeline.andNext = p.isOp("&&")
		list.pipelines = append(list.pipelines, pipeline)
	}
	return list
}

var shTransparentKeywords = map[string]bool{
	"if": true, "then": true, "elif": true, "else": true, "fi": true, "while": true, "until": true,
	"do": true, "done": true, "!": true, "time": true, "}": true, "esac": true,
}

func (p *shParser) command(end string) []*shCommand {
	negated := false
	for {
		word := p.keyword()
		if word == "" || word == end || !shTransparentKeywords[word] {
			break
		}
		if word == "!" {
			negated = !negated
		}
		p.pos++
	}
	if group := p.group(); group != nil {
		return []*shCommand{group}
	}
	switch p.keyword() {
	case "for", "select":
		return []*shCommand{p.forClause()}
	case "case":
		return p.caseClause()
	case "function":
		p.pos += 2
		if p.isOp("(") {
			p.pos += 2
		}
		return []*shCommand{p.functionBody()}
	case "[[":
		return []*shCommand{p.testClause()}
	}
	command := p.simple()
	command.negated = negated
	return []*shCommand{command}
}

func (p *shParser) group() *shCommand {
	switch {
	case p.isOp("("):
		p.pos++
		return p.closeGroup(p.list(")"), true)
	case p.keyword() == "{":
		p.pos++
		return p.closeGroup(p.list("}"), false)
	default:
		return nil
	}
}

func (p *shParser) functionBody() *shCommand {
	for p.isOp("\n") {
		p.pos++
	}
	if body := p.group(); body != nil {
		body.subshell, body.function = true, true
		return body
	}
	return &shCommand{}
}

func (p *shParser) closeGroup(body *shList, paren bool) *shCommand {
	if paren {
		if !p.isOp(")") {
			p.failed = true
			return &shCommand{}
		}
		p.pos++
	} else if p.keyword() == "}" {
		p.pos++
	} else {
		p.failed = true
		return &shCommand{}
	}
	cmd := &shCommand{group: body, subshell: paren}
	for t := p.tok(); t != nil && t.kind == tokRedirect; t = p.tok() {
		cmd.redirects = append(cmd.redirects, t.redir)
		p.pos++
	}
	return cmd
}

func (p *shParser) forClause() *shCommand {
	p.pos++
	cmd := &shCommand{}
	if p.isOp("(") {
		depth := 0
		for t := p.tok(); t != nil; t = p.tok() {
			p.pos++
			if t.kind == tokOp && t.op == "(" {
				depth++
			}
			if t.kind == tokOp && t.op == ")" {
				depth--
				if depth == 0 {
					return cmd
				}
			}
		}
		p.failed = true
		return cmd
	}
	name := p.keyword()
	if !isShellName(name) {
		p.failed = true
		return cmd
	}
	cmd.loopVar = name
	p.pos++
	if p.keyword() != "in" {
		return cmd
	}
	p.pos++
	for t := p.tok(); t != nil && t.kind == tokWord; t = p.tok() {
		cmd.loopWords = append(cmd.loopWords, t.word)
		p.pos++
	}
	return cmd
}

func (p *shParser) caseClause() []*shCommand {
	p.pos++
	subject := &shCommand{}
	if t := p.tok(); t != nil && t.kind == tokWord {
		subject.words = []shWord{literalWord(":"), t.word}
		p.pos++
	}
	if p.keyword() != "in" {
		p.failed = true
		return nil
	}
	p.pos++
	cmds := []*shCommand{subject}
	for !p.failed {
		for p.isOp("\n", ";", ";;", ";&", ";;&") {
			p.pos++
		}
		if p.tok() == nil {
			p.failed = true
			break
		}
		if p.keyword() == "esac" {
			p.pos++
			break
		}
		if p.isOp("(") {
			p.pos++
		}
		depth := 0
		for t := p.tok(); t != nil && (depth > 0 || !p.isOp(")")); t = p.tok() {
			switch {
			case p.isOp("("):
				depth++
			case p.isOp(")"):
				depth--
			case t.kind != tokWord && !p.isOp("|"):
				p.failed = true
				return cmds
			}
			p.pos++
		}
		if !p.isOp(")") {
			p.failed = true
			break
		}
		p.pos++
		cmds = append(cmds, &shCommand{group: p.list("esac-arm")})
	}
	return cmds
}

func (p *shParser) testClause() *shCommand {
	cmd := &shCommand{}
	for t := p.tok(); t != nil; t = p.tok() {
		p.pos++
		switch t.kind {
		case tokWord:
			cmd.words = append(cmd.words, t.word)
			if text, _ := t.word.plain(); text == "]]" {
				return cmd
			}
		case tokOp:
			cmd.words = append(cmd.words, literalWord(t.op))
		case tokRedirect:
			cmd.words = append(cmd.words, literalWord(t.redir.op), t.redir.target)
		}
	}
	p.failed = true
	return cmd
}

func literalWord(text string) shWord {
	return shWord{parts: []wordPart{{kind: partLiteral, text: text}}}
}

func (p *shParser) simple() *shCommand {
	cmd := &shCommand{}
	for t := p.tok(); t != nil; t = p.tok() {
		switch t.kind {
		case tokRedirect:
			cmd.redirects = append(cmd.redirects, t.redir)
			p.pos++
			continue
		case tokOp:
			if t.op == "(" && p.functionHeader(cmd) {
				return p.functionBody()
			}
			if t.op == "(" && p.arrayAssign(cmd) {
				continue
			}
			return cmd
		}
		if name, value, ok := splitAssign(t.word); ok && len(cmd.words) == 0 {
			cmd.assigns = append(cmd.assigns, shAssign{name: name, value: value})
		} else {
			cmd.words = append(cmd.words, t.word)
		}
		p.pos++
	}
	return cmd
}

func (p *shParser) functionHeader(cmd *shCommand) bool {
	if len(cmd.words) != 1 || len(cmd.assigns) != 0 || p.pos+1 >= len(p.toks) {
		return false
	}
	next := p.toks[p.pos+1]
	if next.kind != tokOp || next.op != ")" {
		return false
	}
	p.pos += 2
	return true
}

func (p *shParser) arrayAssign(cmd *shCommand) bool {
	n := len(cmd.assigns)
	if n == 0 || len(cmd.words) != 0 || len(cmd.assigns[n-1].value.parts) != 0 {
		return false
	}
	p.pos++
	for t := p.tok(); t != nil; t = p.tok() {
		p.pos++
		switch {
		case t.kind == tokWord:
			cmd.assigns[n-1].array = append(cmd.assigns[n-1].array, t.word)
		case t.kind == tokOp && t.op == ")":
			return true
		case t.kind == tokOp && t.op == "\n":
		default:
			p.failed = true
			return true
		}
	}
	p.failed = true
	return true
}

func splitAssign(w shWord) (string, shWord, bool) {
	if len(w.parts) == 0 || w.parts[0].kind != partLiteral || w.parts[0].quoted {
		return "", shWord{}, false
	}
	head := w.parts[0].text
	eq := strings.IndexByte(head, '=')
	if eq <= 0 {
		return "", shWord{}, false
	}
	name := strings.TrimSuffix(head[:eq], "+")
	if !isShellName(name) {
		return "", shWord{}, false
	}
	value := shWord{}
	value.add(partLiteral, head[eq+1:], false)
	value.parts = append(value.parts, w.parts[1:]...)
	return name, value, true
}
