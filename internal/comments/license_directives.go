package comments

import (
	_ "embed"
	"slices"
	"strings"
	"sync"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

//go:embed license-notices.txt
var licenseNotices string

var (
	licenseTitle  = lazyre.MustCompile(`(?i)^(?:(?:the )?MIT License(?: \((?:MIT|Expat)\))?|MIT No Attribution|Apache License(?:,? Version 2\.0)?|BSD(?:[- ](?:[0-4]|[234]-Clause))? License|Open Source License \(BSD [234]-Clause\)|The three[- ]clause BSD license \(https?://en\.wikipedia\.org/wiki/BSD_licenses\)|GNU (?:Lesser |Affero |Library )?General Public License(?:,? (?:Version |v)[123](?:\.[01])?)?|Mozilla Public License(?:,? (?:Version |v\.? ?)[12]\.0)?|(?:the )?ISC License(?: \(ISC\))?):?$`)
	licensedUnder = lazyre.MustCompile(`(?i)^licensed under (?:the )?(?:MIT License|Apache License(?:,? Version 2\.0)?|BSD(?:[- ](?:[234]-Clause|style))? License|GNU (?:Lesser |Affero |Library )?General Public License(?:,? (?:Version |v)[123](?:\.[01])?)?|Mozilla Public License(?:,? (?:Version |v\.? ?)[12]\.0)?|ISC License)\.?$`)
	licenseURL    = lazyre.MustCompile(`(?i)^https?://(?:(?:www\.)?apache\.org/licenses/LICENSE-2\.0(?:\.txt)?|(?:www\.)?mozilla\.org/MPL/2\.0/?|(?:www\.)?gnu\.org/licenses/(?:gpl|lgpl|agpl)(?:-[123]\.0)?(?:\.html)?/?|(?:www\.)?opensource\.org/licenses/(?:MIT|mit-license\.php)/?)[.]?$`)
	spdxToken     = lazyre.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*(?::LicenseRef-[A-Za-z0-9.-]+)?\+?`)

	licenseTypography = strings.NewReplacer("``", `"`, "''", `"`, "“", `"`, "”", `"`, "https://", "http://")
	licenseStarts     = sync.OnceValue(indexLicenseNotices)
)

func indexLicenseNotices() map[string][][]string {
	starts := make(map[string][][]string)
	for _, text := range strings.Split(licenseNotices, "\n\n===\n\n") {
		var words []string
		for _, line := range strings.Split(text, "\n") {
			for _, raw := range licenseWords(line) {
				words = append(words, licenseWordValue(raw))
			}
		}
		for i, word := range words {
			if options, variable := strings.CutPrefix(word, "{{"); variable {
				options = strings.TrimSuffix(options, "}}")
				if options == "holder" || options == "provider" {
					continue
				}
				for _, choice := range strings.Split(options, "|") {
					if first, _, _ := strings.Cut(choice, "_"); first != "" {
						starts[first] = append(starts[first], words[i:])
					}
				}
			} else {
				starts[word] = append(starts[word], words[i:])
			}
		}
	}
	return starts
}

func licenseHeaderLines(span sourceComment, firstCode int) []bool {
	limit := min(len(span.lines), firstCode-span.start)
	if limit <= 0 || span.pythonDoc || span.bareString {
		return nil
	}
	var exempt []bool
	var words []licenseWord
	blankOpener := false
	for i, line := range span.lines[:limit] {
		if !line.full {
			words = append(words, licenseWord{row: i})
			continue
		}
		body := line.body
		if i == 0 && strings.HasPrefix(line.raw, "/*!") {
			body = strings.TrimSpace(strings.TrimPrefix(body, "!"))
			blankOpener = body == ""
		}
		if body == "" {
			continue
		}
		if licenseNoticeLine(body) {
			exempt = markDirectiveLines(exempt, len(span.lines), i, i)
			if i+1 < limit && span.lines[i+1].full && copyrightRoleContinuation(body, span.lines[i+1].body) {
				exempt[i+1] = true
			}
		}
		for _, raw := range licenseWords(gnuWorkName(body)) {
			words = append(words, licenseWord{raw: raw, value: licenseWordValue(raw), row: i})
		}
	}
	for i := 0; i < len(words); {
		row := words[i].row
		if end := lastLicenseWord(words[i:]); end > 0 {
			i += end
			exempt = markDirectiveLines(exempt, len(span.lines), row, words[i-1].row)
		} else {
			for i < len(words) && words[i].row == row {
				i++
			}
		}
	}
	if exempt != nil && blankOpener {
		exempt[0] = true
	}
	markLicenseDividers(exempt, span.lines[:limit])
	return exempt
}

func copyrightRoleContinuation(body, next string) bool {
	rights := copyrightRights.FindStringIndex(next)
	return rights != nil && copyrightCollective.MatchString(strings.TrimSuffix(next[:rights[0]], ".")) &&
		copyrightPrefix.MatchString(body) && copyrightNotice(body+" "+next)
}

func markLicenseDividers(exempt []bool, lines []commentLine) {
	if exempt == nil {
		return
	}
	for i, line := range lines {
		text := strings.TrimPrefix(line.body, "*")
		if exempt[i] || !line.full || len(text) < 3 || !strings.ContainsRune("-=_", rune(text[0])) || strings.Trim(text, text[:1]) != "" {
			continue
		}
		for _, step := range [...]int{-1, 1} {
			for j := i + step; j >= 0 && j < len(lines); j += step {
				if lines[j].body != "" {
					exempt[i] = exempt[j]
					break
				}
			}
			if exempt[i] {
				break
			}
		}
	}
}

func licenseWords(text string) []string {
	text = strings.TrimSpace(text)
	if len(text) >= 2 && strings.ContainsRune("*-+", rune(text[0])) && isSpaceByte(text[1]) {
		text = text[2:]
	} else if len(text) >= 3 && text[0] >= '1' && text[0] <= '4' && (text[1] == '.' || text[1] == ')') && isSpaceByte(text[2]) {
		text = text[3:]
	}
	return strings.Fields(licenseTypography.Replace(text))
}

func licenseWordValue(text string) string {
	return strings.ToLower(strings.Trim(text, `"'().,:;`))
}

func licenseTextPrefix(text string) bool {
	words := licenseWords(text)
	if len(words) < 2 {
		return false
	}
	for i, word := range words {
		words[i] = licenseWordValue(word)
	}
	for _, candidate := range licenseStarts()[words[0]] {
		if len(words) <= len(candidate) && slices.Equal(words, candidate[:len(words)]) {
			return true
		}
	}
	return false
}

func gnuWorkName(text string) string {
	for _, phrase := range []string{" is free software:", " is free software;", " is distributed in the hope"} {
		if i := strings.Index(text, phrase); i > 0 {
			name := text[:i]
			if name != "This program" && name != "This library" && legalHolder(name) {
				return "This program" + text[i:]
			}
			break
		}
	}
	return text
}

func licenseNoticeLine(text string) bool {
	if licenseTitle.MatchString(text) || licensedUnder.MatchString(text) || licenseURL.MatchString(strings.Trim(text, "<>")) || strings.EqualFold(text, "All rights reserved.") {
		return true
	}
	if expr, ok := strings.CutPrefix(text, "SPDX-License-Identifier:"); ok {
		return validSPDXExpression(expr)
	}
	if notice, ok := strings.CutPrefix(text, "@license"); ok && (notice == "" || isSpaceByte(notice[0])) {
		notice = strings.TrimSpace(notice)
		return notice == "" || licenseTitle.MatchString(notice) || validSPDXExpression(notice)
	}
	if project, ok := strings.CutPrefix(text, "This file is part of "); ok {
		return legalHolder(project)
	}
	return copyrightNotice(text)
}

func validSPDXExpression(text string) bool {
	depth := 0
	want, exception, identifier := true, false, false
	for {
		text = strings.TrimLeft(text, " \t")
		if text == "" {
			return !want && depth == 0
		}
		switch text[0] {
		case '(':
			if !want || exception {
				return false
			}
			depth++
			text = text[1:]
		case ')':
			if want || depth == 0 {
				return false
			}
			depth--
			identifier = false
			text = text[1:]
		default:
			token := spdxToken.FindString(text)
			if token == "" {
				return false
			}
			text = text[len(token):]
			switch token {
			case "AND", "OR", "WITH":
				if want || token == "WITH" && !identifier {
					return false
				}
				want, exception = true, token == "WITH"
			default:
				if !want {
					return false
				}
				want, identifier, exception = false, !exception, false
			}
		}
	}
}
