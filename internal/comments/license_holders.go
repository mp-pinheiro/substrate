package comments

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

const copyrightYear = `(?:©[ \t]*)?[0-9]{4}(?:\+|[ \t]*[-–—][ \t]*(?:[0-9]{2,4}|(?i:present)))?`

var (
	copyrightPrefix      = lazyre.MustCompile(`(?i)^(?:SPDX-FileCopyrightText:[ \t]*(?:copyright\b[ \t:]*)?|(?:(?:portions|extensions)[ \t]+)?copyright\b[ \t:]*|©[ \t]*|\(c\)[ \t]*)`)
	copyrightSymbol      = lazyre.MustCompile(`(?i)^(?:\(c\)|©)[ \t]*`)
	copyrightYears       = lazyre.MustCompile(`^` + copyrightYear + `(?:[ \t]*,[ \t]*` + copyrightYear + `)*(?:[ \t]*,[ \t]*|[ \t]+|\.?$)`)
	copyrightRights      = lazyre.MustCompile(`(?i)[ \t]+(?:all[ \t]+)?rights?[ \t]+reserved(?:\.|$)`)
	copyrightRelease     = lazyre.MustCompile(`(?i)[.,][ \t]+(?:released|licensed) under `)
	copyrightChain       = lazyre.MustCompile(`(?i)\.[ \t]+(?:(?:portions|extensions)[ \t]+)?copyright\b`)
	copyrightObfuscated  = lazyre.MustCompile(`(?i)\(<[\pL\pN._%+\-]+ at [\pL\pN.-]+(?: dot [\pL\pN.-]+)+>\),?`)
	copyrightCollective  = lazyre.MustCompile(`(?i)^(?:project[ \t]+)?(?:authors?|contributors?|developers?|maintainers?|owners?|team|suppliers?|affiliates?)$`)
	copyrightHandle      = lazyre.MustCompile(`^@?[\pL\pN_][\pL\pN._-]*(?:/[\pL\pN_][\pL\pN._-]*)*$`)
	copyrightName        = lazyre.MustCompile(`^[\pL\pN_][\pL\pN'’._:/-]*$`)
	copyrightEmail       = lazyre.MustCompile(`^[\pL\pN._%+\-]+@[\pL\pN][\pL\pN.-]*$`)
	copyrightURL         = lazyre.MustCompile(`(?i)^(?:[a-z][a-z0-9+.-]*://|www\.)[\pL\pN\[][^\s<>]*$`)
	copyrightInitials    = lazyre.MustCompile(`^(?:\p{Lu}\.)+$`)
)

func copyrightNotice(text string) bool {
	for label := copyrightPrefix.FindString(text); label != ""; label = copyrightPrefix.FindString(text) {
		holder := text[len(label):]
		if split := copyrightChain.FindStringIndex(holder); split != nil {
			if !copyrightAttribution(holder[:split[0]]) {
				return false
			}
			text = strings.TrimSpace(holder[split[0]+1:])
		} else {
			return copyrightAttribution(holder)
		}
	}
	return false
}

func copyrightAttribution(holder string) bool {
	holder = holder[len(copyrightSymbol.FindString(holder)):]
	if date := copyrightYears.FindString(holder); date != "" {
		holder = strings.TrimPrefix(strings.TrimPrefix(holder[len(date):], "by "), "- ")
	}
	if i := copyrightRights.FindStringIndex(holder); i != nil {
		tail := holder[i[1]:]
		return legalHolder(holder[:i[0]]) && (tail == "" || licenseTextPrefix(tail) || noticePath(tail))
	}
	if i := copyrightRelease.FindStringIndex(holder); i != nil {
		title := strings.TrimSuffix(holder[i[1]:], ". See LICENSE file.")
		return licensedUnder.MatchString("Licensed under "+title) && legalHolder(holder[:i[0]])
	}
	if name, suffix, ok := strings.Cut(holder, " Permission is hereby granted,"); ok {
		return legalHolder(name) && licenseTextPrefix("Permission is hereby granted,"+suffix)
	}
	if name, link, ok := strings.Cut(holder, " :: "); ok {
		return copyrightURL.MatchString(link) && legalHolder(name)
	}
	if name, link, ok := strings.Cut(holder, " (license at "); ok {
		url, closed := strings.CutSuffix(strings.TrimSuffix(link, " where indicated"), ")")
		return closed && copyrightURL.MatchString(url) && legalHolder(name)
	}
	return legalHolder(holder)
}

func noticePath(tail string) bool {
	return strings.Contains(tail, "/") && copyrightHandle.MatchString(tail)
}

func legalHolder(text string) bool {
	text = strings.TrimSuffix(strings.TrimSpace(text), ".")
	if copyrightContact(text) {
		return true
	}
	if i := strings.LastIndexAny(text, " \t"); i >= 0 && copyrightContact(text[i+1:]) {
		text = strings.TrimRight(text[:i], " \t,")
	}
	if i := copyrightObfuscated.FindStringIndex(text); i != nil {
		text = strings.TrimSpace(text[:i[0]] + text[i[1]:])
	}
	if copyrightHandle.MatchString(text) || licenseRole.MatchString(text) {
		return true
	}
	project := text
	if len(project) > 4 && strings.EqualFold(project[:4], "the ") {
		project = project[4:]
	}
	if name, role, ok := cutFirstWord(project); ok && copyrightCollective.MatchString(role) && (copyrightHandle.MatchString(name) || copyrightContact(name)) {
		return true
	}
	words := strings.Fields(text)
	named := false
	for i, raw := range words {
		word := strings.Trim(raw, "(),")
		if copyrightContact(word) {
			named = true
			continue
		}
		if strings.HasSuffix(word, ".") && i+1 < len(words) && !nameAbbreviation(word, words[i+1]) {
			return false
		}
		switch strings.ToLower(strings.TrimSuffix(word, ".")) {
		case "its", "their":
			if i > 0 && i+1 < len(words) && holderConjunction(words[i-1]) {
				role := strings.TrimSuffix(words[i+1], ".")
				if copyrightCollective.MatchString(role) {
					continue
				}
			}
			return false
		case "of", "to", "the", "and", "or", "and/or", "for", "da", "de", "den", "der", "van", "von", "&", "/", "other",
			"authors", "contributors", "maintainers", "developers", "owners", "team", "project", "affiliates", "suppliers":
			continue
		}
		if !copyrightName.MatchString(word) || !nameWord(word) {
			return false
		}
		named = true
	}
	return named
}

func nameAbbreviation(word, next string) bool {
	if copyrightInitials.MatchString(word) || copyrightContact(next) {
		return true
	}
	switch strings.ToLower(word) {
	case "jr.", "sr.", "st.":
		return true
	case "inc.", "corp.", "co.", "ltd.", "llc.", "s.a.", "l.l.c.":
		return holderConjunction(next)
	}
	return false
}

func holderConjunction(word string) bool {
	return strings.EqualFold(word, "and") || strings.EqualFold(word, "or") || strings.EqualFold(word, "and/or")
}

func nameWord(word string) bool {
	first, _ := utf8.DecodeRuneInString(word)
	return unicode.IsLetter(first) && !unicode.IsLower(first) || strings.ContainsAny(word, "-_:/") || strings.ContainsFunc(word, func(r rune) bool {
		return unicode.IsUpper(r) || unicode.IsDigit(r)
	})
}

func copyrightContact(text string) bool {
	if len(text) > 1 && (text[0] == '<' && text[len(text)-1] == '>' || text[0] == '(' && text[len(text)-1] == ')') {
		text = text[1 : len(text)-1]
	}
	return copyrightEmail.MatchString(strings.TrimPrefix(text, "mailto:")) || copyrightURL.MatchString(text)
}
