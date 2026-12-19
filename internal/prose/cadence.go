package prose

import (
	"strings"
	"unicode"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

const colonTail = `(?:\*\*|__)?:(?:\*\*|__)?[ \t]+[^\s:/]+[ \t]+\S`

func colonRule(id, expr string, checks ...boundary) pattern {
	p := rule(cadencePack, id, expr+colonTail, checks...)
	p.colon = true
	return p
}

var cadencePatterns = []pattern{
	colonRule("colon-lead-in", `(?i)(?:\*\*|__)?(?:the|one) (?:[a-z-]+ )?(?:fix|catch|kicker|upshot|takeaway|twist|trick|gotcha|irony|lesson|punchline|verdict|problem|result|answer|reason|difference|math|tradeoff|trade-off|culprit|cause|goal|idea|point|issue|question|risk|ask|outcome|rule|bottom line|good news|bad news|short version|long version|short answer|long answer|net effect|more thing)`, cadenceStart, proseColonTail),
	colonRule("colon-lead-in", `(?:\*\*|__)?(?:Bottom line|Short version|Long version|Short answer|Long answer|Long story short|In short|Put simply|Simply put|Net effect|Good news|Bad news|Upshot|Takeaway|Verdict|Kicker|Punchline|Gotcha|Plot twist|Spoiler|Translation|Catch|Twist|Turns out|Why (?:it|this|that) matters|Here(?:'s| is) (?:why|how|what [A-Za-z' ]{1,30}))`, cadenceStart, proseColonTail),
	colonRule("verification-lead-in", `(?:\*\*|__)?(?:(?:I|We) (?:checked|measured|verified|confirmed|traced|tested|compared|counted|inspected|grepped|profiled|benchmarked|reproduced|bisected|reran|re-ran|ran|looked|dug|tried|timed)\b[^.!?:\n]{0,60}?|(?:Checked|Measured|Verified|Confirmed|Traced|Tested|Compared|Counted|Inspected|Grepped|Profiled|Benchmarked|Reproduced|Bisected|Reran|Re-ran|Ran|Looked|Dug|Tried|Timed)(?:[ \t]+(?:\d\S*|on|over|against|across|after|before|with|without|in|at|for|from|by|via|through|under|the|a|an|it|this|that|these|those|all|both|every|each|again|locally|live|manually|twice|end-to-end)\b[^.!?:\n]{0,60}?)?)`, cadenceStart, proseColonTail),
	colonRule("escalation", `(?i)\b(?:is|are|was|were|gets?|got|looks?) (?:even |much |far |way |a lot |still )?worse(?: still)?`, proseColonTail),
	rule(cadencePack, "escalation", `(?m)(?:\*\*|__)?(?:And )?(?:Worse|Even worse|Worse still|Worse yet|Better yet|Better still|Even better|It gets (?:even )?worse)(?:\*\*|__)?[,:.!](?:\*\*|__)?(?:[ \t]+\S|[ \t]*$)`, cadenceStart),
	rule(cadencePack, "question-reveal", `(?:\*\*|__)?The (?:[a-z-]+ )?(?:result|answer|fix|catch|reason|cause|problem|culprit|outcome|cost|impact|difference|kicker|twist|upshot|takeaway|verdict|math|bottleneck|payoff)\?[ \t]+\S`, cadenceStart),
	rule(cadencePack, "question-reveal", `(?:\*\*|__)?(?:Why|How)\?[ \t]+(?:Because|By|Simple|Easy)`, cadenceStart, questionTail),
	rule(cadencePack, "fragment-run", `(?:[A-Z][a-z'-]+(?:[ \t]+[a-z0-9'-]+)?\.[ \t]+){2}[A-Z][a-z'-]+(?:[ \t]+[a-z0-9'-]+)?[.!]`, cadenceStart, spaceOrEnd),
	rule(cadencePack, "fragment-run", `(?:No|Sem|sem) [^.!?\n]{1,40}\.[ \t]+(?:No|Sem|sem) [^.!?\n]{1,40}[.!]`, cadenceStart),
	rule(cadencePack, "kicker", `(?:And )?(?:That|This)(?:'s| is) the (?:whole |entire |real |only )?(?:trick|point|catch|kicker|secret|whole story|difference)[.!]`, cadenceStart, spaceOrEnd),
	colonRule("colon-lead-in", `(?i)(?:\*\*|__)?(?:(?:o|a|um|uma) (?:[a-z\x{00e0}-\x{00fc}-]+ )?(?:problema|pegadinha|solu[cç][aã]o|resultado|detalhe|truque|diferen[cç]a|resposta|motivo|culpado|pulo do gato|x da quest[aã]o|boa not[ií]cia|m[aá] not[ií]cia|ironia|li[cç][aã]o|moral)|resumindo|traduzindo|moral da hist[oó]ria|ou seja|na pr[aá]tica|resumo da [oó]pera|spoiler)`, cadenceStart, proseColonTail),
	colonRule("verification-lead-in", `(?i)(?:\*\*|__)?(?:eu )?(?:medi|chequei|conferi|verifiquei|confirmei|testei|rodei|comparei|contei|olhei|reproduzi|rastreei|cronometrei|descobri|achei|vi)[^.!?:\n]{0,60}?`, cadenceStart, proseColonTail, ptVerificationBoundary),
	colonRule("escalation", `(?i)(?:é|eh|fica|ficou|t[aá]) (?:ainda |bem |muito |mt |bem mais )?pior`, func(text string, start, _ int) bool { return !latin(runeBefore(text, start)) }, proseColonTail),
	rule(cadencePack, "escalation", `(?i)(?:\*\*|__)?(?:pior ainda|e o pior|o pior de tudo|e fica pior)(?:\*\*|__)?[,:](?:\*\*|__)?[ \t]+\S`, cadenceStart),
	rule(cadencePack, "question-reveal", `(?i)(?:\*\*|__)?(?:o|a) (?:resultado|motivo|culpado|problema|custo|impacto|diferen[cç]a|solu[cç][aã]o)\?[ \t]+\S`, cadenceStart),
	rule(cadencePack, "question-reveal", `(?i)(?:\*\*|__)?por ?qu[eê]\?[ \t]+(?:porque|pq)`, cadenceStart, questionTail),
	colonRule("colon-lead-in", `(?:\*\*|__)?[a-z\x{00df}-\x{00f6}\x{00f8}-\x{00ff}][A-Za-z0-9\x{00c0}-\x{00d6}\x{00d8}-\x{00f6}\x{00f8}-\x{00ff}]*(?:,? [A-Za-z0-9\x{00c0}-\x{00d6}\x{00d8}-\x{00f6}\x{00f8}-\x{00ff}]+){1,14}`, cadenceStart, ptColonLead),
	rule(cadencePack, "reveal", `(?i)(?:(?:e|mas|entao|então|dai|daí|ai|aí) )?(?:o (?:q|que)|quem) [^.!?:\n]{1,60}? (?:é|eh|era|foi|sao|são|vai ser)[^.!?\n]*[.!:;\n]`, ptRevealStart, ptRevealVerb),
	rule(cadencePack, "reveal", `(?i)(?:é|eh|foi|era) (?:exatamente |justamente |bem )?(?:isso (?:que|q)|o (?:q|que) (?:mais )?(?:importa|interessa|conta|muda|falta|resolve|eu te devo|te devo))`, latinBounds),
	rule(cadencePack, "contrast", `(?i),[ \t]+(?:e |mas )?(?:nao|não) (?:a|o|as|os|pela|pelo|pelas|pelos|na|no|nas|nos|com) [^.!?,:;\n]{1,40}[.!?:;\n]`),
	rule(cadencePack, "contrast", `(?i)(?:it|this|that|what's [a-z]+|what is [a-z]+)(?:'s| is| was) [^.!?,:;\n]{1,40}, not (?:the|a|an|its|their|your|our) [^.!?,:;\n]{1,40}[.!?:;\n]`, sentenceStart),
	rule(cadencePack, "reveal", `(?i)\b(?:(?:that|this|which)(?:'s| is| was) (?:exactly|precisely) (?:what|why|how)|(?:that|this)(?:'s| is) what (?:matters|counts)|what (?:really |actually )?matters (?:here |most |for you |to you )?is)\b`),
	rule(cadencePack, "candor", `(?i)(?:(?:nao|não) vou (?:te |lhe )?(?:vender|prometer|fingir|enrolar)|sendo (?:bem )?(?:sincero|honesto|transparente)|pra ser (?:bem )?(?:sincero|honesto|transparente)|to be (?:honest|transparent|fair)|I won't (?:pretend|oversell|sugarcoat|sell (?:you|it))|in all honesty|full transparency)`, latinBounds),
}

func linePrefix(text string, start int) string {
	return text[strings.LastIndexByte(text[:start], '\n')+1 : start]
}

func startsAfter(text string, start int, punct string, guardDigit bool) bool {
	prefix := linePrefix(text, start)
	trimmed := strings.TrimRight(prefix, " \t")
	if trimmed == "" {
		lineBreak := start - len(prefix) - 1
		if lineBreak < 0 {
			return true
		}
		trimmed = strings.TrimRight(linePrefix(text, lineBreak), " \t\r")
		if trimmed == "" || strings.HasSuffix(trimmed, ":") {
			return true
		}
		if _, item := listWidth(strings.TrimLeft(trimmed, " \t")); item {
			return true
		}
	} else if len(trimmed) == len(prefix) {
		return false
	}
	last := len(trimmed) - 1
	return strings.IndexByte(punct, trimmed[last]) >= 0 &&
		(!guardDigit || last == 0 || trimmed[last-1] < '0' || trimmed[last-1] > '9')
}

func sentenceStart(text string, start, _ int) bool {
	return startsAfter(text, start, ".!?", false)
}

func clauseStart(text string, start, _ int) bool {
	return startsAfter(text, start, ".!?,", false)
}

func listSentenceStart(text string, start, _ int) bool {
	return listStartsAfter(text, start, ".!?")
}

func listClauseStart(text string, start, _ int) bool {
	return listStartsAfter(text, start, ".!?,")
}

func listStartsAfter(text string, start int, punctuation string) bool {
	if startsAfter(text, start, punctuation, false) {
		return true
	}
	prefix := strings.TrimLeft(linePrefix(text, start), " \t")
	return len(prefix) >= 2 && strings.IndexByte("-*+>", prefix[0]) >= 0 && strings.Trim(prefix[1:], " \t") == ""
}

func cadenceStart(text string, start, _ int) bool {
	line := text[start:]
	if end := strings.IndexByte(line, '\n'); end >= 0 {
		line = line[:end]
	}
	return !strings.ContainsRune(line, '|') && startsAfter(text, start, ".!?", true)
}

func colonParts(s string) (string, string) {
	head, tail, _ := strings.Cut(s, ":")
	if strings.HasPrefix(tail, "**") || strings.HasPrefix(tail, "__") {
		tail = tail[2:]
	}
	return head, strings.TrimLeft(tail, " \t")
}

func colonTailAllowed(tail string, disallowed string) bool {
	if tail == "" || strings.ContainsRune(disallowed, runeAfter(tail, 0)) {
		return false
	}
	lower := strings.ToLower(tail)
	return !strings.HasPrefix(lower, "https:") && !strings.HasPrefix(lower, "http:") && !strings.HasPrefix(lower, "www.")
}

func proseColonTail(text string, start, end int) bool {
	_, tail := colonParts(text[start:end])
	return !strings.HasPrefix(tail, "...") && colonTailAllowed(tail, "\u2026`[<\x00")
}

func questionTail(text string, _, end int) bool {
	r := runeAfter(text, end)
	return unicode.IsSpace(r) || strings.ContainsRune(",.!:", r)
}

var (
	ptVerification = lazyre.MustCompile(`(?i)^(?:\*\*|__)?(?:eu )?(?:medi|chequei|conferi|verifiquei|confirmei|testei|rodei|comparei|contei|olhei|reproduzi|rastreei|cronometrei|descobri|achei|vi)`)
	ptLeadWords    = lazyre.MustCompile(`(?i)^(?:q|que|é|eh|ta|tá|ja|já|pra|pro|pros|pras|nao|não|da|dá|dos|das|na|nas|nos|em|com|uma|um|os|e|o|ou|mas|se|pelo|pela|isso|esse|essa|eu|vc|vcs|ele|ela|tem|foi|ser|vai|só|mais|muito|agora|ainda|aqui|desde|cada|qdo|quando|onde|quem|coisa|gente|vale|fica|ficou|tudo|nada|sem|até|ate|entao|então|tbm|também|dps|depois|hoje|ontem|amanha|amanhã)$`)
	ptRevealCopula = lazyre.MustCompile(`(?i) (?:é|eh|era|foi|sao|são|vai ser)`)
)

func ptVerificationBoundary(text string, start, end int) bool {
	verb := ptVerification.FindStringIndex(text[start:end])
	return !latin(runeAfter(text, start+verb[1]))
}

func ptColonLead(text string, start, end int) bool {
	head, tail := colonParts(text[start:end])
	if !colonTailAllowed(tail, "`[<(\x00") {
		return false
	}
	for _, word := range strings.Fields(head) {
		if ptLeadWords.MatchString(strings.Trim(word, "*,_")) {
			return true
		}
	}
	return false
}

func ptRevealStart(text string, start, _ int) bool {
	return startsAfter(text, start, ".!?;", false)
}

func ptRevealVerb(text string, start, end int) bool {
	for _, loc := range ptRevealCopula.FindAllStringIndex(text[start:end], -1) {
		if !latin(runeAfter(text, start+loc[1])) {
			return true
		}
	}
	return false
}
