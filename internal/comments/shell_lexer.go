package comments

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type shellKind uint8

const (
	shellCommands shellKind = iota
	shellQuoted
	shellExpansion
	shellGroup
)

const maxShellNesting = 32

type shellFrame struct {
	kind               shellKind
	open, close        byte
	depth, cases       int
	word               int
	command, leading   bool
	list, test, regex  bool
	substitution, ends bool
	quoted             bool
	heredocs           []shellHeredoc
}

type shellHeredoc struct {
	tag            string
	quoted, indent bool
}

type shellLexer struct {
	source           string
	pos, nesting     int
	budget           *int
	substitutions    int
	zsh, crlf, ahead bool
	fresh, cut       bool
	frames           []shellFrame
	tokens           []sourceToken
}

var shellPrefixes = []string{"!", "if", "then", "elif", "else", "while", "until", "do", "time", "coproc"}

func lexesShell(name, source string, entry config.LangEntry) bool {
	if entry.Mode == "ast" {
		return entry.ASTLang == "bash" && strings.Contains(source, "<<")
	}
	return shellSourceFile(name, entry) || entry.Heredoc && zshSource(name, source)
}

func lexShellComments(name, source string, entry config.LangEntry) ([]sourceToken, bool) {
	if !lexesShell(name, source, entry) {
		return nil, false
	}
	budget := 8*len(source) + 1<<16
	x := shellLexer{source: source, budget: &budget, zsh: zshSource(name, source), fresh: true, frames: []shellFrame{{command: true}}}
	if end := strings.IndexByte(source, '\n'); end > 0 {
		x.crlf = source[end-1] == '\r'
	}
	x.run()
	return x.tokens, entry.Mode != "ast" || x.finished()
}

func parsesInBash(ctx context.Context, name string, content []byte, entry config.LangEntry) bool {
	if _, lexed := lexShellComments(name, string(content), entry); !lexed {
		return false
	}
	for _, extglob := range []string{"-O", "+O"} {
		if res, err := xshell.RunStdin(ctx, "", content, "bash", "-p", "-n", extglob, "extglob"); err == nil && res.Code == 0 {
			return true
		}
	}
	return false
}

func (x *shellLexer) finished() bool {
	return !x.cut && len(x.frames) == 1 && len(x.frames[0].heredocs) == 0
}

func (x *shellLexer) run() {
	for x.pos < len(x.source) && len(x.frames) > 0 {
		frame := &x.frames[len(x.frames)-1]
		if x.construct(frame) {
			continue
		}
		switch c := x.source[x.pos]; frame.kind {
		case shellCommands:
			x.command(frame)
		case shellQuoted:
			if n := strings.IndexAny(x.source[x.pos+1:], "\\\"$`"); n != -1 {
				x.pos += n + 1
			} else {
				x.pos = len(x.source)
			}
		case shellExpansion, shellGroup:
			switch {
			case c == frame.close && frame.depth == 0:
				x.leave()
				continue
			case c == frame.close:
				frame.depth--
			case c == frame.open:
				frame.depth++
			}
			x.pos++
		}
	}
}

func (x *shellLexer) enter(frame shellFrame, width int) {
	if frame.substitution {
		x.substitutions++
	}
	frame.command = !frame.list
	x.frames, x.fresh = append(x.frames, frame), true
	x.pos += width
}

func (x *shellLexer) leave() {
	last := len(x.frames) - 1
	frame := x.frames[last]
	x.frames, x.fresh = x.frames[:last], frame.ends
	x.pos++
	if last == 0 {
		return
	}
	if frame.substitution {
		x.substitutions--
	}
	parent := &x.frames[last-1]
	if frame.ends {
		parent.command = !parent.list
	}
	if !x.zsh || !frame.substitution {
		parent.heredocs = append(parent.heredocs, frame.heredocs...)
	}
}

func (x *shellLexer) construct(frame *shellFrame) bool {
	tail := x.source[x.pos:]
	switch c := tail[0]; c {
	case '\\':
		if !strings.HasPrefix(tail, "\\\n") {
			x.begin(frame)
		}
		x.pos = min(x.pos+2, len(x.source))
	case '"':
		if c == frame.close {
			x.leave()
			return true
		}
		if frame.kind == shellQuoted {
			return false
		}
		x.begin(frame)
		x.enter(shellFrame{kind: shellQuoted, close: c}, 1)
	case '`':
		x.begin(frame)
		x.backquoted(frame.close == '"' || frame.quoted)
	case '\'':
		if x.literalQuote(frame, tail) {
			return false
		}
		x.begin(frame)
		x.quoted(tail)
	case '$':
		x.begin(frame)
		x.dollar(frame, tail)
	default:
		return false
	}
	return true
}

func (x *shellLexer) dollar(frame *shellFrame, tail string) {
	switch {
	case strings.HasPrefix(tail, "$((") && x.arithmetic(x.pos+1):
		x.enter(shellFrame{kind: shellGroup, open: '(', close: ')'}, 2)
	case strings.HasPrefix(tail, "$("):
		x.enter(shellFrame{close: ')', substitution: true}, 2)
	case strings.HasPrefix(tail, "${"):
		x.enter(shellFrame{kind: shellExpansion, close: '}', quoted: frame.kind == shellQuoted || frame.quoted}, 2)
	case strings.HasPrefix(tail, "$["):
		x.enter(shellFrame{kind: shellGroup, open: '[', close: ']'}, 2)
	case strings.HasPrefix(tail, "$'") && frame.kind != shellQuoted:
		x.quoted(tail)
	default:
		x.pos++
	}
}

func (x *shellLexer) quoted(tail string) string {
	text, width := shellQuotedText(tail)
	x.cut = x.cut || width == 0
	if width == 0 {
		width = len(tail)
	}
	x.pos += width
	return text
}

func (x *shellLexer) literalQuote(frame *shellFrame, tail string) bool {
	if !frame.quoted || x.zsh {
		return frame.quoted || frame.kind == shellQuoted
	}
	end := strings.IndexAny(tail[1:], "'\n")
	return end == -1 || tail[end+1] == '\n'
}

func (x *shellLexer) begin(frame *shellFrame) {
	if x.fresh {
		frame.word, frame.leading = x.pos, frame.command
		frame.command, x.fresh = false, false
	}
}

func (x *shellLexer) endWord(frame *shellFrame) {
	if x.fresh {
		return
	}
	x.fresh = true
	word := x.source[frame.word:x.pos]
	frame.regex = frame.test && word == "=~"
	switch {
	case word == "{", word == "in" && frame.cases > 0:
		frame.command = !frame.list
	case word == "]]":
		frame.test = false
	case !frame.leading:
	case word == "[[":
		frame.test = true
	case word == "case" && isSpaceByte(x.source[x.pos]):
		frame.cases++
	case word == "esac" && frame.cases > 0:
		frame.cases--
	case slices.Contains(shellPrefixes, word):
		frame.command = true
	}
}

func (x *shellLexer) command(frame *shellFrame) {
	tail := x.source[x.pos:]
	switch c := tail[0]; {
	case c == '\n':
		x.endWord(frame)
		frame.command = !frame.list
		x.pos++
		x.skipHeredocs(frame)
		return
	case c == '#' && x.fresh && !frame.regex:
		end := len(x.source)
		if n := strings.IndexByte(tail, '\n'); n != -1 {
			end = x.pos + n
		}
		x.tokens = append(x.tokens, sourceToken{first: x.pos, last: end})
		x.pos = end
		return
	case c == '|' && frame.regex:
		x.begin(frame)
	case c == ';', c == '&', c == '|':
		x.endWord(frame)
		frame.command = !frame.list
	case strings.HasPrefix(tail, "<<"):
		x.endWord(frame)
		x.pos += 2
		x.openHeredoc(frame)
		return
	case c == ' ', c == '\t', c == '<', c == '>', strings.HasPrefix(tail, "\r\n"):
		x.endWord(frame)
	case c == '(':
		x.parenthesis(frame, tail)
		return
	case c == ')':
		x.endWord(frame)
		if c == frame.close && frame.cases == 0 {
			x.leave()
			return
		}
		frame.command = !frame.list
	case c == '[' && x.fresh && frame.list && !x.zsh:
		x.begin(frame)
		x.enter(shellFrame{kind: shellGroup, open: '[', close: ']'}, 1)
		return
	case c == '[' && !x.fresh && frame.leading && shellName(x.source[frame.word:x.pos]):
		frame.leading = false
		x.enter(shellFrame{kind: shellGroup, open: '[', close: ']'}, 1)
		return
	default:
		x.begin(frame)
	}
	x.pos++
}

func (x *shellLexer) parenthesis(frame *shellFrame, tail string) {
	if !x.fresh && frame.leading && x.source[frame.word:x.pos] == "!" {
		x.endWord(frame)
	}
	var before byte
	if x.pos > 0 {
		before = x.source[x.pos-1]
	}
	joined := !x.fresh
	substitution := !joined && (before == '<' || before == '>')
	pattern := joined && strings.IndexByte("?*+@!", before) != -1
	if x.zsh && !pattern {
		pattern = frame.test || zshGlobFlags(tail) || joined && before != '=' && !strings.HasPrefix(tail, "()")
	}
	switch {
	case frame.regex || pattern:
		x.begin(frame)
		x.enter(shellFrame{kind: shellGroup, open: '(', close: ')'}, 1)
	case !joined && !substitution && strings.HasPrefix(tail, "((") && x.arithmetic(x.pos):
		x.enter(shellFrame{kind: shellGroup, open: '(', close: ')', ends: true}, 1)
	default:
		child := shellFrame{close: ')', test: frame.test, list: joined && before == '=', substitution: substitution}
		child.ends = !child.list && !substitution
		if substitution {
			x.begin(frame)
		}
		x.enter(child, 1)
	}
}

func (x *shellLexer) arithmetic(open int) bool {
	if x.ahead || len(x.frames) > maxShellNesting {
		return x.ahead
	}
	end := x.after(open+2, shellFrame{kind: shellGroup, open: '(', close: ')'})
	return end < len(x.source) && x.source[end] == ')'
}

func (x *shellLexer) after(pos int, frame shellFrame) int {
	if *x.budget < 0 || x.nesting == maxShellNesting {
		x.cut = true
		return len(x.source)
	}
	frame.command = true
	sub := x.sub(x.source, pos, frame)
	sub.ahead = true
	sub.run()
	*x.budget -= sub.pos - pos
	return sub.pos
}

func (x *shellLexer) within(source string, pos int, frame shellFrame) []sourceToken {
	if x.nesting == maxShellNesting {
		x.cut = true
		return nil
	}
	sub := x.sub(source, pos, frame)
	sub.run()
	x.cut = x.cut || !sub.finished()
	return sub.tokens
}

func (x *shellLexer) sub(source string, pos int, frame shellFrame) shellLexer {
	return shellLexer{
		source: source, pos: pos, nesting: x.nesting + 1, budget: x.budget, zsh: x.zsh, crlf: x.crlf,
		fresh: true, frames: []shellFrame{frame},
	}
}

func (x *shellLexer) backquoted(quoted bool) {
	start := x.pos + 1
	end := start
	for end < len(x.source) && x.source[end] != '`' {
		if x.source[end] == '\\' {
			end++
		}
		end++
	}
	x.pos = end + 1
	if end >= len(x.source) {
		x.cut, x.pos = true, len(x.source)
		return
	}
	if x.ahead || !strings.Contains(x.source[start:end], "#") {
		return
	}
	var text []byte
	var at []int
	for i := start; i < end; i++ {
		if x.source[i] == '\\' && (strings.IndexByte("$`\\", x.source[i+1]) != -1 || quoted && x.source[i+1] == '"') {
			i++
		}
		text, at = append(text, x.source[i]), append(at, i)
	}
	for _, token := range x.within(string(text), 0, shellFrame{command: true}) {
		x.tokens = append(x.tokens, sourceToken{first: at[token.first], last: at[token.last-1] + 1})
	}
}

func (x *shellLexer) openHeredoc(frame *shellFrame) {
	var doc shellHeredoc
	var tag strings.Builder
	if strings.HasPrefix(x.source[x.pos:], "-") {
		doc.indent = true
		x.pos++
	}
	for found := false; x.pos < len(x.source); {
		tail := x.source[x.pos:]
		c, text := tail[0], ""
		switch {
		case strings.HasPrefix(tail, "\\\n"):
			x.pos += 2
			continue
		case !found && (c == ' ' || c == '\t'):
			x.pos++
			continue
		case strings.IndexByte(" \t\n|&;()<>", c) != -1, x.crlf && strings.HasPrefix(tail, "\r\n"):
			if found {
				doc.tag = tag.String()
				frame.heredocs = append(frame.heredocs, doc)
			}
			return
		case strings.HasPrefix(tail, "$("):
			text = tail[:x.after(x.pos+2, shellFrame{close: ')'})-x.pos]
			x.pos += len(text)
		case strings.HasPrefix(tail, "$\""):
			x.pos++
		case c == '\\', c == '\'', c == '"', strings.HasPrefix(tail, "$'"):
			doc.quoted = true
			text = x.quoted(tail)
		default:
			text = tail[:1]
			x.pos++
		}
		found = true
		tag.WriteString(text)
	}
	x.cut = true
}

func (x *shellLexer) skipHeredocs(frame *shellFrame) {
	docs := frame.heredocs
	frame.heredocs = nil
	for _, doc := range docs {
		end, next := x.closeHeredoc(doc)
		if !doc.quoted && !x.ahead && strings.Contains(x.source[x.pos:end], "#") {
			x.tokens = append(x.tokens, x.within(x.source[:end], x.pos, shellFrame{kind: shellQuoted})...)
		}
		x.pos = next
	}
}

func (x *shellLexer) closeHeredoc(doc shellHeredoc) (int, int) {
	for start := x.pos; start < len(x.source); {
		line, end := x.heredocLine(start, doc.quoted)
		text := line
		if doc.indent {
			text = strings.TrimLeft(line, "\t")
		}
		next := min(end+1, len(x.source))
		if rest, ok := strings.CutPrefix(text, doc.tag); ok {
			if rest == "" || x.crlf && rest == "\r" {
				return start, next
			}
			if x.substitutions > 0 && !x.zsh && strings.Contains(rest, ")") {
				resume := start
				for n := len(line) - len(rest); n > 0; n-- {
					for strings.HasPrefix(x.source[resume:], "\\\n") {
						resume += 2
					}
					resume++
				}
				return start, resume
			}
		}
		start = next
	}
	x.cut = true
	return len(x.source), len(x.source)
}

func (x *shellLexer) heredocLine(start int, quoted bool) (string, int) {
	var joined strings.Builder
	for {
		end := len(x.source)
		if n := strings.IndexByte(x.source[start:], '\n'); n != -1 {
			end = start + n
		}
		line := x.source[start:end]
		slashes := len(line) - len(strings.TrimRight(line, `\`))
		if quoted || slashes%2 == 0 || end == len(x.source) {
			if joined.Len() == 0 {
				return line, end
			}
			joined.WriteString(line)
			return joined.String(), end
		}
		joined.WriteString(line[:len(line)-1])
		start = end + 1
	}
}

func shellQuotedText(tail string) (string, int) {
	switch {
	case tail[0] == '\\' && len(tail) > 1:
		return tail[1:2], 2
	case tail[0] == '\'':
		if text, _, closed := strings.Cut(tail[1:], "'"); closed {
			return text, len(text) + 2
		}
		return "", 0
	}
	quote, start := tail[0], 1
	if quote == '$' {
		quote, start = '\'', 2
	}
	var text strings.Builder
	for rest := tail[start:]; rest != ""; {
		if rest[0] == quote {
			return text.String(), len(tail) - len(rest) + 1
		}
		if quote == '"' {
			if rest[0] == '\\' && len(rest) > 1 && strings.IndexByte("\\\"$`\n", rest[1]) != -1 {
				rest = rest[1:]
				if rest[0] == '\n' {
					rest = rest[1:]
					continue
				}
			}
			text.WriteByte(rest[0])
			rest = rest[1:]
			continue
		}
		char, multibyte, next, err := strconv.UnquoteChar(rest, quote)
		switch {
		case err != nil:
			text.WriteByte(rest[0])
			next = rest[1:]
		case multibyte:
			text.WriteRune(char)
		default:
			text.WriteByte(byte(char))
		}
		rest = next
	}
	return text.String(), 0
}

func shellName(text string) bool {
	for i, r := range text {
		if r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return text != ""
}

func zshSource(name, source string) bool {
	line, _, _ := strings.Cut(source, "\n")
	shebang, ok := strings.CutPrefix(line, "#!")
	fields := strings.Fields(shebang)
	ext := filepath.Ext(name)
	switch {
	case strings.HasPrefix(ext, ".zsh"), ext == ".zprofile", ext == ".zlogin", ext == ".zlogout":
		return true
	case !ok || len(fields) == 0:
		return false
	case filepath.Base(fields[0]) != "env":
		return filepath.Base(fields[0]) == "zsh"
	}
	for _, field := range fields[1:] {
		if strings.HasPrefix(field, "-") || strings.ContainsRune(field, '=') {
			continue
		}
		return field == "zsh"
	}
	return false
}

func zshGlobFlags(tail string) bool {
	flags, ok := strings.CutPrefix(tail, "(#")
	const letters = "aiIlbBmMsec"
	if !ok || flags == "" || strings.IndexByte(letters, flags[0]) == -1 {
		return false
	}
	return strings.HasPrefix(strings.TrimLeft(flags, letters+"0123456789,"), ")")
}
