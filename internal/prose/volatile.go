package prose

import "unicode"

const (
	volatilePack    = "volatile"
	identifiersPack = "identifiers"
	timelessPack    = "timeless"
	densityPack     = "density"
)

const sourceExtensions = `(?:go|ts|tsx|js|jsx|mjs|cjs|sh|bash|py|rs|lua|rb|java|kt|swift|c|h|cc|cpp|hpp|cs|md|json|ya?ml|toml)`

var lineReference = rule(volatilePack, "line-reference", `[\w./-]+\.`+sourceExtensions+`:[0-9]+(?:[-:][0-9]+)?`, referenceBounds)

var commitID = rule(identifiersPack, "commit-id", `\b[0-9a-f]{7,40}\b`, hexBounds)

var documentPatterns = []pattern{
	outsideTables(rule(volatilePack, "measurement", `~?[0-9]+(?:,[0-9]{3})*(?:\.[0-9]+)?(?:[ \x{00A0}]?(?:characters?|chars?|tokens?|seconds?|secs?|minutes?|mins?|hours?|hrs?|days?|bytes?|[KMGT]iB|[kKMGT]B|ms|µs|ns|h|s|B)|%)`, figureStart, figureEnd)),
	outsideTables(rule(volatilePack, "count", `[0-9]+(?:,[0-9]{3})*[ \x{00A0}](?i:files?|lines?|words?|checks?|tests?|suites?|commits?|runs?|jobs?|issues?|PRs?|passing|failing|failures?|findings?|rules?|profiles?|steps?|packages?|dependencies|modules?|functions?|calls?|requests?|projects?|repositories|repos?|agents?|sessions?)`, figureStart, figureEnd)),
	lineReference,
	commitID,
	rule(identifiersPack, "run-id", `(?i)\b(?:run|job|build|pipeline)s? #?[0-9]{4,}\b`),
	rule(timelessPack, "time-relative", `(?i)\b(?:currently|at the moment|as of (?:now|today|this writing)|recently|for now|so far|nowadays|these days|soon|(?:this|last|next) (?:week|month|quarter|release))\b`),
}

var codePatterns = []pattern{lineReference, commitID}

func codeMatches(codes []codeSpan, out []match) []match {
	for _, code := range codes {
		for _, p := range codePatterns {
			for _, loc := range p.re.FindAllStringIndex(code.body, -1) {
				if p.accept == nil || p.accept(code.body, loc[0], loc[1]) {
					out = append(out, match{start: code.at, end: code.at + 1, pack: p.pack, rule: p.rule, excerpt: code.body[loc[0]:loc[1]]})
				}
			}
		}
	}
	return out
}

func outsideTables(p pattern) pattern {
	p.prose = true
	return p
}

func figureStart(text string, start, _ int) bool {
	r := runeBefore(text, start)
	return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.' && r != '$' && r != '-' && r != '_' && r != '/' && r != ':'
}

func figureEnd(text string, _, end int) bool {
	r := runeAfter(text, end)
	return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
}

func referenceBounds(text string, start, _ int) bool {
	return runeBefore(text, start) != ':'
}

func hexBounds(text string, start, end int) bool {
	letter, digit := false, false
	for _, r := range text[start:end] {
		letter = letter || r >= 'a'
		digit = digit || r <= '9'
	}
	before, after := runeBefore(text, start), runeAfter(text, end)
	return letter && digit && before != '-' && before != '/' && before != '.' && before != '#' && after != '-' && after != '/'
}
