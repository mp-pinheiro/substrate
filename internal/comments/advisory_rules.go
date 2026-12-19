package comments

import (
	"strings"
	"sync"
	"unicode"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

const changeVerb = `(?:add(?:ed|s)|updat(?:ed|es)|chang(?:ed|es)|fix(?:ed|es)|remov(?:ed|es)|refactor(?:ed|s)|mov(?:ed|es)|renam(?:ed|es)|replac(?:ed|es)|switch(?:ed|es)|revert(?:ed|s))`

var (
	changeStart = lazyre.MustCompile(`(?i)^(?:` + changeVerb + `\b|(?:now[ \t]+uses|previously|no[ \t]+longer)\b|new:|\(new\))`)
	changeContext = lazyre.MustCompile(`(?i)\b(?:v\d+(?:\.\d+)*|\d+(?:\.\d+){2,}|\d{4}-\d{2}-\d{2}|deprecated|since[ \t]+\d+(?:\.\d+)*)\b|` +
		`#\d+\b|\b[a-z][a-z0-9+.-]*://\S+`)
	chatEnglish = lazyre.MustCompile(`(?i)\b(?:I hope (?:this|that|it) helps|hope (?:this|that) helps|great (?:question|point|catch|idea)|excellent (?:question|point)|` +
		`(?:you['\x{2019}]re|you are) (?:absolutely|totally|completely|exactly) (?:right|correct)|let me know if|feel free to|` +
		`(?:I['\x{2019}]m|I am|I['\x{2019}]d be) (?:happy|glad) to help|is there anything else|would you like me to|if you(?:['\x{2019}]d| would) like,? I can|` +
		`happy (?:coding|hacking)|as an AI(?: language model)?|as a large language model|as of my (?:last|latest) (?:knowledge|training)|` +
		`(?:up to|as of) my (?:knowledge cutoff|last (?:training|knowledge) update)|(?:while|although) specific details (?:are|remain) (?:limited|scarce)|` +
		`based on (?:the )?available information)\b`)
	chatPortuguese = lazyre.MustCompile(`(?i)(?:^|[^\pL])(?:espero que (?:isso |isto )?(?:ajude|tenha ajudado)|(?:ótima|excelente|boa) pergunta|` +
		`(?:você|vc) (?:está|tá|tem) (?:absolutamente|totalmente|completamente|toda a) (?:cert[oa]|razão)|fique à vontade para|` +
		`me avise se|qualquer dúvida,? (?:é só|estou)|se quiser,? posso|com certeza!|claro!)(?:$|[^\pL])`)
	chatSession = lazyre.MustCompile(`(?i)\b(?:as requested|thanks for (?:the|your) (?:request|feedback|review)|` +
		`(?:as|per|following) (?:the|your) (?:request|instructions|feedback|review)|(?:you|the user|the assistant|the reviewer) ` +
		`(?:asked|requested|wanted|wants|said|mentioned|noted|suggested|pointed out|specified|approved)|` +
		`(?:your|the user's|the assistant's|the reviewer's) (?:instructions|review|feedback|suggestion)|` +
		`(?:I|we)(?:['\x{2019}]ve| have)? (?:added|updated|changed|fixed|removed|refactored|moved|renamed|replaced|switched|reverted)|` +
		`(?:this|the) (?:edit|change|patch|commit|revision) ` + changeVerb + `)\b`)
	chatExclamation = lazyre.MustCompile(`(?:^|[.!?][ \t]+)(?:Certainly|Of course|Absolutely|Sure thing|Great|Perfect|Excellent|Awesome)!`)
	preambleStart = lazyre.MustCompile(`(?i)^(?:certainly|of course|absolutely|sure(?: thing)?|great|perfect|excellent|awesome|claro|com certeza)![ \t]*`)
	preambleOffer = lazyre.MustCompile(`(?i)^(?:here(?:['\x{2019}]s|[ \t]+(?:is|are))|below[ \t]+(?:is|are)|` +
		`(?:let me|I can|I will|I['\x{2019}]ll|I['\x{2019}]ve|I have|I am going to|we['\x{2019}]ll|we will)|` +
		`(?:aqui (?:está|estão|vai)|segue|a seguir|vou|posso))(?:$|[^\pL])`)
	codeKeyword = lazyre.MustCompile(`^(?:if|for|while|return|const|let|var|def|class|import|from|func|package|local|function|elif|else)\b.*[;{}(),:=\[\]<>+*/%&|!$]`)
	codeAssign  = lazyre.MustCompile(`^[\pL_$][\pL\pN_$.]*(?:\[[^\]]+\])?[ \t]*(?::=|\+=|=)(?:[^=>]|$)`)
)

func isChangeNote(text string) bool {
	return changeStart.MatchString(text) && !changeContext.MatchString(text)
}

func answerPreamble(text, next string) bool {
	start := preambleStart.FindStringIndex(text)
	if start == nil {
		return false
	}
	rest := text[start[1]:]
	if rest == "" {
		rest = next
	}
	return preambleOffer.MatchString(rest)
}

func isChatResidue(text string) bool {
	return chatExclamation.MatchString(text) || chatSession.MatchString(text) || chatEnglish.MatchString(text) || chatPortuguese.MatchString(text)
}

func looksLikeCode(text string) bool {
	return text != "" && (strings.ContainsRune(";{}),", rune(text[len(text)-1])) || codeKeyword.MatchString(text) || codeAssign.MatchString(text))
}

func hasEmoji(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool {
		return r >= 0x1f000 && r <= 0x1faff || r >= 0x2600 && r <= 0x27bf ||
			r >= 0x2300 && r <= 0x23ff || r == 0x2b50 || r == 0x2b55
	})
}

func templateObject(text string) (string, string) {
	text = strings.TrimRightFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsPunct(r) })
	verb, tail := nextWord(text)
	if verb == "" || tail == "" {
		return "", ""
	}
	op := templateVerbs()[strings.ToLower(verb)]
	if op == "" {
		switch strings.ToLower(verb) {
		case "will", "would", "has", "have", "had", "is", "are", "was", "were":
			verb, tail = nextWord(tail)
			if strings.EqualFold(verb, "been") || strings.EqualFold(verb, "be") {
				verb, tail = nextWord(tail)
			}
			op = templateVerbs()[strings.ToLower(verb)]
		}
	}
	if op == "" {
		return "", ""
	}
	first, rest := nextWord(tail)
	switch strings.ToLower(first) {
	case "the", "a", "an":
		tail = rest
	}
	if tail == "" || strings.ContainsFunc(tail, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsSpace(r) && r != '_' && r != '-' && r != '$'
	}) {
		return "", ""
	}
	return op, tail
}

func nextWord(text string) (string, string) {
	if i := strings.IndexFunc(text, unicode.IsSpace); i >= 0 {
		return text[:i], strings.TrimLeftFunc(text[i:], unicode.IsSpace)
	}
	return text, ""
}

var templateVerbs = sync.OnceValue(makeTemplateVerbs)

func makeTemplateVerbs() map[string]string {
	verbs := make(map[string]string)
	for op, forms := range map[string]string{
		"increment": "increment increments incremented incrementing increase increases increased increasing",
		"decrement": "decrement decrements decremented decrementing decrease decreases decreased decreasing",
		"assign":    "set sets setting assign assigns assigned assigning initialize initializes initialized initializing initialise initialises initialised initialising init inits inited initing initted initting create creates created creating define defines defined defining declare declares declared declaring",
		"return":    "return returns returned returning",
		"call":      "call calls called calling invoke invokes invoked invoking",
		"import":    "import imports imported importing",
		"append":    "append appends appended appending add adds added adding",
	} {
		for _, form := range strings.Fields(forms) {
			verbs[form] = op
		}
	}
	return verbs
}
