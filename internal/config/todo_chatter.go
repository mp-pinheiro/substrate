package config

import (
	"encoding/binary"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"unicode"
)

var todoTriggers = [...]struct{ text, patternSuffix, probeSuffix string }{
	{text: "todo"}, {text: "fixme"}, {text: "xxx"}, {text: "placeholder"}, {text: "for now"},
	{text: "temporar", probeSuffix: "y"}, {text: "stub", patternSuffix: `[[:space:]:]`},
}

const taskASCIIPunctuation = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

var taskSingleSeparators = func() []rune {
	separators := []rune("\t\n\v\f\r " + taskASCIIPunctuation + "\uFF1A\u2236")
	for _, rr := range unicode.Pd.R16 {
		for r := rune(rr.Lo); r <= rune(rr.Hi); r += rune(rr.Stride) {
			separators = append(separators, r)
		}
	}
	for _, rr := range unicode.Pd.R32 {
		for r := rune(rr.Lo); r <= rune(rr.Hi); r += rune(rr.Stride) {
			separators = append(separators, r)
		}
	}
	return separators
}()

func TodoChatterPattern() string {
	var b strings.Builder
	b.WriteByte('(')
	for i, trigger := range todoTriggers {
		if i != 0 {
			b.WriteByte('|')
		}
		b.WriteString(trigger.text)
		b.WriteString(trigger.patternSuffix)
	}
	b.WriteByte(')')
	return b.String()
}

func matchesReferenceFreeTask(format *regexp.Regexp) bool {
	if format.MatchString("") {
		return true
	}
	probe := newTaskProbe(format)
	for _, trigger := range todoTriggers {
		for _, word := range [...]string{trigger.text + trigger.probeSuffix, trigger.text} {
			for _, prefix := range [...]string{word, strings.ToUpper(word), strings.ToUpper(word[:1]) + word[1:]} {
				for _, suffix := range [...]string{
					"", " ", ":", ": fix later", " fix the upload later", "(owner): fix later",
					"()", " placeholder", ": hack around the flaky upload for now, fix later.",
				} {
					if format.MatchString(prefix + suffix) {
						return true
					}
				}
				if probe.matchesSeparated(prefix) {
					return true
				}
			}
			if trigger.probeSuffix == "" {
				break
			}
		}
	}
	return false
}

const (
	taskStageLead = iota
	taskStageSeparator
	taskStageSecond
	taskStageThird
	taskStageTrail
	taskStageSuffix
)

type taskProbeKey struct {
	stage   int
	prev    rune
	threads string
}

type taskProbe struct {
	prog    *syntax.Prog
	seen    []bool
	stack   []uint32
	visited map[taskProbeKey]bool
}

func newTaskProbe(format *regexp.Regexp) *taskProbe {
	re, _ := syntax.Parse(format.String(), syntax.Perl)
	prog, _ := syntax.Compile(re.Simplify())
	return &taskProbe{prog: prog, seen: make([]bool, len(prog.Inst)), visited: map[taskProbeKey]bool{}}
}

func (p *taskProbe) matchesSeparated(prefix string) bool {
	threads, prev, matched := p.consumeText(nil, -1, prefix)
	return matched || p.explore(taskStageLead, threads, prev)
}

func (p *taskProbe) explore(stage int, threads []uint32, prev rune) bool {
	key := taskProbeKey{stage: stage, prev: taskContextClass(prev), threads: taskThreadsKey(threads)}
	if p.visited[key] {
		return false
	}
	p.visited[key] = true
	switch stage {
	case taskStageLead:
		return p.explore(taskStageSeparator, threads, prev) || p.consume(taskStageSeparator, threads, prev, ' ')
	case taskStageSeparator:
		for _, r := range taskSingleSeparators {
			if p.consume(taskStageTrail, threads, prev, r) {
				return true
			}
		}
		return p.consumePunctuation(taskStageSecond, threads, prev)
	case taskStageSecond:
		return p.consumePunctuation(taskStageThird, threads, prev)
	case taskStageThird:
		return p.explore(taskStageTrail, threads, prev) || p.consumePunctuation(taskStageTrail, threads, prev)
	case taskStageTrail:
		return p.explore(taskStageSuffix, threads, prev) || p.consume(taskStageSuffix, threads, prev, ' ')
	}
	for _, suffix := range [...]string{"", "fix later", "fix the upload later", "(owner): fix later"} {
		rest, last, matched := p.consumeText(threads, prev, suffix)
		if matched {
			return true
		}
		if _, matched := p.advance(rest, last, -1); matched {
			return true
		}
	}
	return false
}

func (p *taskProbe) consumePunctuation(stage int, threads []uint32, prev rune) bool {
	for _, r := range taskASCIIPunctuation {
		if p.consume(stage, threads, prev, r) {
			return true
		}
	}
	return false
}

func (p *taskProbe) consume(stage int, threads []uint32, prev, r rune) bool {
	next, matched := p.advance(threads, prev, r)
	return matched || p.explore(stage, next, r)
}

func (p *taskProbe) consumeText(threads []uint32, prev rune, text string) ([]uint32, rune, bool) {
	for _, r := range text {
		var matched bool
		if threads, matched = p.advance(threads, prev, r); matched {
			return nil, r, true
		}
		prev = r
	}
	return threads, prev, false
}

func (p *taskProbe) advance(threads []uint32, prev, next rune) ([]uint32, bool) {
	context := syntax.EmptyOpContext(prev, next)
	clear(p.seen)
	p.stack = append(append(p.stack[:0], threads...), uint32(p.prog.Start))
	var stepped []uint32
	for len(p.stack) > 0 {
		pc := p.stack[len(p.stack)-1]
		p.stack = p.stack[:len(p.stack)-1]
		if p.seen[pc] {
			continue
		}
		p.seen[pc] = true
		inst := &p.prog.Inst[pc]
		switch inst.Op {
		case syntax.InstMatch:
			return nil, true
		case syntax.InstAlt, syntax.InstAltMatch:
			p.stack = append(p.stack, inst.Out, inst.Arg)
		case syntax.InstCapture, syntax.InstNop:
			p.stack = append(p.stack, inst.Out)
		case syntax.InstEmptyWidth:
			if syntax.EmptyOp(inst.Arg)&^context == 0 {
				p.stack = append(p.stack, inst.Out)
			}
		case syntax.InstRune, syntax.InstRune1, syntax.InstRuneAny, syntax.InstRuneAnyNotNL:
			if next >= 0 && taskInstMatches(inst, next) {
				stepped = append(stepped, inst.Out)
			}
		}
	}
	slices.Sort(stepped)
	return slices.Compact(stepped), false
}

func taskInstMatches(inst *syntax.Inst, r rune) bool {
	switch inst.Op {
	case syntax.InstRune1:
		return r == inst.Rune[0]
	case syntax.InstRuneAny:
		return true
	case syntax.InstRuneAnyNotNL:
		return r != '\n'
	}
	return inst.MatchRune(r)
}

func taskContextClass(r rune) rune {
	switch {
	case syntax.IsWordChar(r):
		return 'a'
	case r < 0 || r == '\n':
		return r
	}
	return ' '
}

func taskThreadsKey(threads []uint32) string {
	key := make([]byte, 0, 4*len(threads))
	for _, pc := range threads {
		key = binary.LittleEndian.AppendUint32(key, pc)
	}
	return string(key)
}
