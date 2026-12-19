package prose

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

const (
	cadencePack     = "cadence"
	vocabularyPack  = "vocabulary"
	parallelismPack = "parallelism"
	typographyPack  = "typography"
	headingsPack    = "headings"
)

type boundary func(text string, start, end int) bool

type pattern struct {
	pack, rule string
	re         *lazyre.Regexp
	accept     boundary
	colon      bool
	prose      bool
}

func rule(pack, id, expr string, checks ...boundary) pattern {
	p := pattern{pack: pack, rule: id, re: lazyre.MustCompile(expr)}
	if len(checks) != 0 {
		p.accept = func(text string, start, end int) bool {
			for _, check := range checks {
				if !check(text, start, end) {
					return false
				}
			}
			return true
		}
	}
	return p
}

const chatAttribution = `\([ \t]*\{[ \t]*["“]attribution["”][ \t]*:[ \t]*\{[ \t]*["“]attributableIndex["”][ \t]*:[ \t]*["“][0-9]+-[0-9]+["”][ \t]*\}[ \t]*\}?[ \t]*\)`
const chatCitationTurn = `turn[0-9]+(?:search|view|news|image|video|finance|sports|weather|time|calculator|product|file|open|fetch|ref)[0-9]+`

var chatAttributionTarget = lazyre.MustCompile("^" + chatAttribution + "$")

var patterns = []pattern{
	rule(config.PackArtifacts, "chat-citation", `(?i):?contentReference\[oaicite:[0-9]+\](?:\{index=[0-9]+\})?|`+
		`\x{E200}(?:cite|filecite)\x{E202}[^\x{E201}\n]+\x{E201}|\x{EA01}[0-9]+\x{EA02}|`+
		`\[[0-9]+(?::[0-9]+)?†source\]|【[0-9]+(?::[0-9]+)?†source】|\[sources?:[ \t]*[0-9]+\]|`+
		`【[0-9]+†L[0-9]+-L?[0-9]+】|\[(?:attached_file|web):[0-9]+\]|`+
		chatAttribution+`|\boai_citation:[0-9]+‡[a-z0-9]+(?:[.-][a-z0-9]+)*\b|`+
		`\b(?:oaicite|`+chatCitationTurn+`|(?:file)?cite(?:`+chatCitationTurn+`)+)\b`),
	rule(config.PackChatbotVoice, "assistant-identity", `(?i)\b(?:as an AI language model|as a large language model)\b`),
	rule(config.PackChatbotVoice, "assistant-identity", `(?i)\b(?:but )?as an AI(?: agent| assistant| model| developed by [[:alnum:]][[:alnum:] .-]*)?[ \t]*,`, clauseStart),
	rule(config.PackChatbotVoice, "knowledge-cutoff", `(?i)\b(?:as of my (?:last|latest) (?:knowledge|training)|(?:up to|as of) my (?:knowledge cutoff|last (?:training|knowledge) update)|as of my last update)\b`),

	rule(config.PackChatbotVoice, "praise", `(?i)\b(?:great (?:question|point|catch|idea)|excellent (?:question|point)|(?:you're|you are) (?:absolutely|totally|completely|exactly) (?:right|correct))\b`),
	rule(config.PackChatbotVoice, "praise", `(?i)\b(?:good catch|nice catch|you(?:['\x{2019}]re| are) right)\b`, listSentenceStart, replyTail),
	rule(config.PackChatbotVoice, "praise", `(?i)(?:(?:ótima|excelente|boa) pergunta|(?:você|vc) (?:está|tá|tem) (?:absolutamente|totalmente|completamente|toda a) (?:cert[oa]|razão))`, latinBounds),
	rule(config.PackChatbotVoice, "opener", `(?:Certainly|Of course|Absolutely|Sure thing|Great|Perfect|Excellent|Awesome)!`, sentenceStart),
	rule(config.PackChatbotVoice, "opener", `(?i)\b(?:sure!\s+here(?:['\x{2019}]s| (?:is|are))|here(?:['\x{2019}]s| is) a (?:concise |suggested )?commit message)\b`, listSentenceStart),
	rule(config.PackChatbotVoice, "opener", `(?i)(?:com certeza|claro)!`, latinBounds),
	rule(config.PackChatbotVoice, "service-closer", `(?i)\b(?:I hope (?:this|that|it) helps|hope (?:this|that) helps|happy (?:coding|hacking))\b`),
	rule(config.PackChatbotVoice, "service-closer", `(?i)(?:espero que (?:isso |isto )?(?:ajude|tenha ajudado)|qualquer dúvida,? (?:é só|estou))`, latinBounds),
	rule(config.PackChatbotVoice, "offer", `(?i)\b(?:let me know if|(?:I'm|I am|I'd be) (?:happy|glad) to help|is there anything else|would you like me to|if you(?:'d| would) like,? I can)\b`),
	rule(config.PackChatbotVoice, "offer", `(?i)\bhappy to help\b`, listClauseStart),
	rule(config.PackChatbotVoice, "offer", `(?i)\b(?:please )?feel free to\b`, listClauseStart),
	rule(config.PackChatbotVoice, "offer", `(?i)(?:fique à vontade para|me avise se|se quiser,? posso)`, latinBounds),
	rule(config.PackChatbotVoice, "availability", `(?i)\b(?:while|although) specific details (?:are|remain) (?:limited|scarce)\b`),
	rule(config.PackChatbotVoice, "availability", `(?i)\bbased on (?:the )?available information\b`, clauseStart, availabilityTail),

	rule(vocabularyPack, "ai-word", `(?i)(?:delv(?:ing|ed|es|e)|tapestr(?:ies|y)|testaments?|pivotal|vibrant|meticulous(?:ly)?|intricac(?:ies|y)|intricate(?:ly)?|interplay|bolster(?:s|ed|ing)?|garner(?:s|ed|ing)?|showcas(?:ing|ed|es|e)|foster(?:s|ed|ing)?|enduring|groundbreaking|renowned|nestled|unwavering|indelible|multifaceted|seamless(?:ly)?|leverag(?:ing|ed|es|e)|crucial(?:ly)?|enhanc(?:ing|ed|es|e)|empower(?:s|ed|ing)?|paramount|transformative|holistic(?:ally)?|synerg(?:ies|istic|y)|game[- ]?chang(?:ers|er|ing)|cutting[- ]edge|ever[- ](?:evolving|changing))`, vocabularyBounds),
	rule(vocabularyPack, "inflation", `(?i)\b(?:(?:stands?|serves?|functions?) as (?:a|an|the)|is a (?:testament|reminder)|plays? (?:a|an) (?:crucial|pivotal|vital|significant|key|central|important|essential|major) role|(?:crucial|pivotal|vital|key|significant|defining) (?:moment|turning point)|underscor(?:e|es|ed|ing) (?:the |its |their |how |why |that )|highlight(?:s|ed|ing)? (?:the |its |their )?(?:importance|significance|need|value|role)|reflect(?:s|ed|ing)? (?:a |the )?broader|(?:sets?|setting) the stage|mark(?:s|ed|ing)? a (?:shift|turning point|milestone|new era)|(?:evolving|ever-changing|shifting|dynamic|digital|modern|competitive) landscape|indelible mark|deeply rooted|focal point|rich (?:history|heritage|tradition|culture|cultural)|diverse (?:array|range)|in the heart of|natural beauty|commitment to|boasts? (?:a|an|over|more)|(?:valuable|key|deeper|actionable) insights?|resonat(?:e|es|ed|ing) with|a wide (?:array|range|variety) of)\b`),
	rule(vocabularyPack, "analysis-tail", `(?i),[ \t]+(?:highlighting|underscoring|emphasi[sz]ing|showcasing|reflecting|symboli[sz]ing|signal(?:l)?ing|cementing|solidifying|fostering|cultivating|ensuring|contributing to|paving the way)\b`),
	rule(vocabularyPack, "signposting", `(?i)\b(?:(?:it'?s|it is) (?:important|crucial|critical|essential|worth) (?:to )?(?:note|noting|remember|mention|mentioning|consider|highlight|emphasi[sz]e|stress)|worth (?:noting|mentioning|highlighting|emphasi[sz]ing)|it should be noted|at its core|the real (?:question|issue|problem|story) (?:is|here)|what (?:really|truly) matters|the heart of the matter|let'?s (?:dive|delve|explore|unpack|break (?:it|this|that) down|take a (?:closer )?look)|here'?s (?:what you need to know|the (?:thing|kicker|catch|deal|breakdown))|without further ado|the future (?:looks|is) bright|exciting times|(?:experts|observers|critics|analysts) (?:say|argue|believe|note|agree|suggest)|industry (?:reports|experts|observers)|despite (?:these|its|their|the) challenges|continues? to thrive)\b`),
	rule(vocabularyPack, "signposting", `(?i)(?:in (?:summary|conclusion|essence)|to (?:summari[sz]e|sum up|recap)|all in all|overall|additionally|furthermore|moreover|notably|além disso|ademais|outrossim),`, listSentenceStart),
	rule(vocabularyPack, "filler", `(?i)\b(?:in order to|due to the fact that|at this point in time|has the ability to|in the event that|for all intents and purposes|it goes without saying)\b`),
	rule(vocabularyPack, "change-summary", `(?i)\b(?:while (?:preserving|retaining|maintaining|keeping)|(?:for|to improve|improv(?:e|es|ed|ing)) (?:better |overall )?(?:clarity|readability|maintainability|consistency|flow)|streamlin(?:e|es|ed|ing)|ensur(?:e|es|ed|ing) (?:consistency|clarity|compliance|robustness|reliability|correctness|maintainability)|best practices)\b`),
	rule(vocabularyPack, "signposting", `(?i)(?:vale (?:a pena )?(?:ressaltar|destacar|notar|lembrar|mencionar|observar)|[ée] (?:importante|crucial|fundamental|essencial) (?:ressaltar|destacar|notar|lembrar|mencionar|observar|considerar)|em (?:suma|resumo|síntese|conclusão)|sem mais delongas|o futuro (?:é|parece) promissor)`, latinBounds),
	rule(vocabularyPack, "ai-word", `(?i)tapeçaria`, latinBounds),
	rule(vocabularyPack, "inflation", `(?i)(?:testemunho (?:de|do|da|dos|das)|desempenh(?:a|am|ou|aram|ando) um papel (?:crucial|fundamental|vital|essencial|importante|central|chave|decisivo)|um marco (?:importante|significativo|crucial|histórico)|rica (?:história|herança|tradição|cultura|tapeçaria)|no coração d[eoa]s?|mergulh(?:ar|e|emos|amos|ando) (?:fundo|de cabeça))`, latinBounds),

	rule(parallelismPack, "not-just", `(?i)\bnot (?:just|only|merely|simply)\b[^.!?\n]{1,120}?\bbut\b`),
	rule(parallelismPack, "not-x", `(?i)\b(?:it|this|that|these|those|they|he|she)(?:'s|'re| is| are| was| were) not (?:just |only |merely |simply |about )?[^.!?\n;:]{1,80}?[;,:\x{2014}]\s*(?:it|this|that|these|those|they|he|she)(?:'s|'re| is| are| was| were)\b`),
	rule(parallelismPack, "not-x", `(?i)\b(?:isn't|aren't|wasn't|weren't)\b[^.!?\n;:]{1,80}?[;,\x{2014}]\s*(?:it|this|that|these|those|they)(?:'s|'re| is| are| was| were)\b`),
	rule(parallelismPack, "no-x-no-y", `(?i)\bno [^.,;:!?\n]{1,30}, no [^.,;:!?\n]{1,30}[,.;:]\s*(?:just|only)\b`),
	rule(parallelismPack, "trailing-negation", `(?i),[ \t]+no[ \t]+[a-z]+ing[.!]`, spaceOrEnd),
	rule(parallelismPack, "not-x", `(?i)não (?:é|era|são|eram|foi|foram) (?:só |apenas |somente |sobre )?[^.!?\n;:]{1,80}?[;,:\x{2014}]\s*(?:é|era|são|eram|foi|foram)`, latinBounds),
	rule(parallelismPack, "not-x", `(?i)não se trata (?:apenas |só |somente )?de [^.!?\n]{1,80}?(?:mas|e sim)`, latinBounds),

	rule(typographyPack, "em-dash", `[\x{2014}\x{2015}]`),
	rule(typographyPack, "spaced-en-dash", `[ \t]\x{2013}[ \t]`),
	rule(typographyPack, "curly-quote", `[\x{201C}\x{201D}\x{2018}\x{2019}]`),
	rule(typographyPack, "emoji", `[\x{2600}-\x{27BF}\x{2B50}\x{2B55}\x{1F004}-\x{1F6FF}\x{1F900}-\x{1FAFF}]`),
}

var titleCase = lazyre.MustCompile(`^[A-Z][a-z][\w'-]*(?:[ \t]+(?:(?:a|an|the|and|or|of|in|on|at|by|for|to|with|from|vs\.?|&)[ \t]+)*[A-Z][a-z][\w'-]*){2,}[ \t]*$`)

var ptNotJust = lazyre.MustCompile(`(?i)não (?:apenas|só|somente)`)

type match struct {
	start, end int
	pack, rule string
	excerpt    string
}

type checker struct {
	cfg          *config.Config
	ctx          Context
	placeholders []*regexp.Regexp
}

func newChecker(ctx Context, cfg *config.Config) checker {
	c := checker{cfg: cfg, ctx: ctx}
	for _, expr := range cfg.Prose.Placeholders {
		if re, err := regexp.Compile(expr); err == nil {
			c.placeholders = append(c.placeholders, re)
		}
	}
	return c
}

type syntax struct {
	linkStarts   []int
	listLabel    bool
	table        bool
	subjectStart int
	bodyStart    int
}

func (s syntax) exemptsColon(p pattern, text string, start, end int) bool {
	if s.listLabel && p.rule != "escalation" && strings.Trim(text[:start], " \t") == "" {
		return true
	}
	if len(s.linkStarts) == 0 {
		return false
	}
	_, tail := colonParts(text[start:end])
	_, linked := slices.BinarySearch(s.linkStarts, end-len(tail))
	return linked
}

func (c checker) matches(text string, out []match, src syntax) []match {
	groups := [][]pattern{patterns, cadencePatterns}
	if c.ctx == Document {
		groups = append(groups, documentPatterns)
	}
	for _, group := range groups {
		for _, p := range group {
			if p.prose && src.table {
				continue
			}
			for _, loc := range p.re.FindAllStringIndex(text, -1) {
				if p.colon && src.exemptsColon(p, text, loc[0], loc[1]) {
					continue
				}
				if p.accept != nil {
					origin := 0
					if src.bodyStart != 0 && loc[0] >= src.bodyStart {
						origin = src.bodyStart
					} else if loc[0] >= src.subjectStart {
						origin = src.subjectStart
					}
					if !p.accept(text[origin:], loc[0]-origin, loc[1]-origin) {
						continue
					}
				}
				out = append(out, match{start: loc[0], end: loc[1], pack: p.pack, rule: p.rule})
			}
		}
	}
	for _, loc := range ptNotJust.FindAllStringIndex(text, -1) {
		if latinBounds(text, loc[0], loc[1]) {
			if end := ptContrastEnd(text, loc[1]); end >= 0 {
				out = append(out, match{start: loc[0], end: end, pack: parallelismPack, rule: "not-just"})
			}
		}
	}
	placeholderText := text
	if len(c.placeholders) != 0 {
		placeholderText = strings.ReplaceAll(text, string(hidden), " ")
	}
	for _, re := range c.placeholders {
		for _, loc := range re.FindAllStringIndex(placeholderText, -1) {
			span := text[loc[0]:loc[1]]
			if span != "" && (!strings.ContainsRune(span, hidden) || strings.TrimFunc(span, gap) != "") {
				out = append(out, match{start: loc[0], end: loc[1], pack: config.PackArtifacts, rule: "placeholder"})
			}
		}
	}
	return out
}

func orderMatches(found []match) []match {
	slices.SortFunc(found, func(a, b match) int {
		if a.start != b.start {
			return a.start - b.start
		}
		if a.end != b.end {
			return a.end - b.end
		}
		if a.pack != b.pack {
			return strings.Compare(a.pack, b.pack)
		}
		return strings.Compare(a.rule, b.rule)
	})
	return slices.Compact(found)
}

func runeBefore(text string, start int) rune {
	r, _ := utf8.DecodeLastRuneInString(text[:start])
	return r
}

func runeAfter(text string, end int) rune {
	r, _ := utf8.DecodeRuneInString(text[end:])
	return r
}

func replyTail(text string, _, end int) bool {
	tail := strings.TrimLeft(text[end:], " \t")
	return tail == "" || strings.ContainsRune(",.!?:;\r\n\u2013\u2014", runeAfter(tail, 0))
}

func latin(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '\u00c0' && r <= '\u017f'
}

func latinBounds(text string, start, end int) bool {
	return !latin(runeBefore(text, start)) && !latin(runeAfter(text, end))
}

func vocabularyBounds(text string, start, end int) bool {
	before, after := runeBefore(text, start), runeAfter(text, end)
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }
	return !word(before) && !word(after) && !strings.ContainsRune("`/.-", before) && !strings.ContainsRune("`/-", after)
}

func availabilityTail(text string, _, end int) bool {
	return end < len(text) && strings.IndexByte(",.;", text[end]) >= 0
}

func spaceOrEnd(text string, _, end int) bool {
	return end == len(text) || unicode.IsSpace(runeAfter(text, end))
}

func ptContrastEnd(text string, start int) int {
	n := 0
	for i, r := range text[start:] {
		if n > 120 || strings.ContainsRune(".!?\n", r) {
			break
		}
		at := start + i
		end := at + len("mas")
		if n > 0 && (r == 'm' || r == 'M') && end <= len(text) &&
			strings.EqualFold(text[at:end], "mas") && latinBounds(text, at, end) {
			return end
		}
		n++
	}
	return -1
}
