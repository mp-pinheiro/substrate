package comments

import (
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

const maxLicenseHolderWords = 16
const maxLicenseHolderBytes = 200

var licenseRole = lazyre.MustCompile(`(?i)^(?:the )?(?:copyright )?(?:holders?|owners?|authors?|contributors?|regents|organi[sz]ation|library|suppliers?)(?: (?:and(?:/or)?|or) (?:the |its |their )?(?:copyright )?(?:holders?|owners?|authors?|contributors?|regents|suppliers?))*$`)

type licenseWord struct {
	value string
	raw   string
	row   int
}

func lastLicenseWord(words []licenseWord) int {
	last := 0
	for _, pattern := range licenseStarts()[words[0].value] {
		pos, size := 0, 0
		for i, part := range pattern {
			n := matchLicensePart(part, pattern[i+1:], words[pos:])
			if n < 0 {
				break
			}
			for _, word := range words[pos : pos+n] {
				size += len(word.value) + 1
			}
			pos += n
			if size >= 16 && (pos == len(words) || words[pos-1].row != words[pos].row) {
				last = max(last, pos)
			}
			if pos == len(words) {
				break
			}
		}
	}
	return last
}

func matchLicensePart(part string, rest []string, words []licenseWord) int {
	options, variable := strings.CutPrefix(part, "{{")
	if !variable {
		if len(words) > 0 && part == words[0].value {
			return 1
		}
		return -1
	}
	switch options = strings.TrimSuffix(options, "}}"); options {
	case "holder":
		return matchLicenseHolder(words, rest)
	case "provider":
		if hasLicenseAnchor(words, rest) {
			return 0
		}
		if len(words) > 0 && words[0].value == "by" {
			if n := matchLicenseHolder(words[1:], rest); n >= 0 {
				return n + 1
			}
		}
		return -1
	}
	best := -1
	for more := true; more; {
		var choice string
		choice, options, more = strings.Cut(options, "|")
		if n := matchLicenseChoice(choice, words); n > best {
			best = n
		}
	}
	return best
}

func matchLicenseChoice(choice string, words []licenseWord) int {
	n := 0
	for choice != "" {
		var part string
		part, choice, _ = strings.Cut(choice, "_")
		if n == len(words) || part != words[n].value {
			return -1
		}
		n++
	}
	return n
}

func matchLicenseHolder(words []licenseWord, rest []string) int {
	var spelling [maxLicenseHolderWords]string
	width := 0
	for i, word := range words[:min(len(words), len(spelling))] {
		width += len(word.raw) + 1
		if word.raw == "" || width > maxLicenseHolderBytes {
			break
		}
		spelling[i] = word.raw
		if hasLicenseAnchor(words[i+1:], rest) && licenseParty(strings.Join(spelling[:i+1], " ")) {
			return i + 1
		}
	}
	return -1
}

func hasLicenseAnchor(words []licenseWord, literals []string) bool {
	const anchor = 3
	if len(words) < anchor || len(literals) < anchor {
		return false
	}
	for i, word := range words[:anchor] {
		if word.value != literals[i] {
			return false
		}
	}
	return true
}

func licenseParty(text string) bool {
	name, extra, parens := strings.Cut(text, " (")
	if parens && licenseRole.MatchString(name) {
		return legalHolder(strings.TrimSuffix(extra, ")"))
	}
	if article, name, ok := cutFirstWord(text); ok && strings.EqualFold(article, "the") {
		text = name
	}
	text = strings.Trim(text, "<>{} ")
	return licenseRole.MatchString(text) || legalHolder(text)
}