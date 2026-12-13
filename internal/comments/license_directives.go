package comments

import (
	_ "embed"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

//go:embed license-notices.txt
var licenseNotices string

var (
	licenseTitle         = regexp.MustCompile(`(?i)^(?:MIT License|Apache License(?:,? Version 2\.0)?|BSD(?:[- ](?:[0-4]|[234]-Clause))? License|GNU (?:Lesser |Affero |Library )?General Public License(?:,? (?:Version |v)[123](?:\.[01])?)?|Mozilla Public License(?:,? (?:Version |v\.? ?)[12]\.0)?|ISC License)$`)
	licensedUnder        = regexp.MustCompile(`(?i)^licensed under (?:the )?(?:MIT License|Apache License(?:,? Version 2\.0)?|BSD(?:[- ](?:[234]-Clause|style))? License|GNU (?:Lesser |Affero |Library )?General Public License(?:,? (?:Version |v)[123](?:\.[01])?)?|Mozilla Public License(?:,? (?:Version |v\.? ?)[12]\.0)?|ISC License)\.?$`)
	licenseURL           = regexp.MustCompile(`(?i)^https?://(?:(?:www\.)?apache\.org/licenses/LICENSE-2\.0(?:\.txt)?|(?:www\.)?mozilla\.org/MPL/2\.0/?|(?:www\.)?gnu\.org/licenses/(?:gpl|lgpl|agpl)(?:-[123]\.0)?(?:\.html)?/?)[.]?$`)
	copyrightPrefix      = regexp.MustCompile(`(?i)^(?:copyright\b|SPDX-FileCopyrightText:)[ \t]+`)
	copyrightSymbol      = regexp.MustCompile(`(?i)^(?:\(c\)|©)[ \t]*`)
	copyrightYears       = regexp.MustCompile(`^[0-9]{4}(?:[ \t]*[-–][ \t]*[0-9]{2,4})?(?:[ \t]*,[ \t]*[0-9]{4}(?:[ \t]*[-–][ \t]*[0-9]{2,4})?)*(?:[ \t]*,[ \t]*|[ \t]+|\.?$)`)
	copyrightHandle      = regexp.MustCompile(`^@?[\pL\pN_][\pL\pN._-]*(?:/[\pL\pN_][\pL\pN._-]*)*$`)
	copyrightEmail       = regexp.MustCompile(`^[\pL\pN._%+\-]+@[\pL\pN][\pL\pN.-]*$`)
	copyrightURL         = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://[\pL\pN\[][^\s<>]*$`)
	copyrightHolderChars = regexp.MustCompile(`^[\pL\pN][\pL\pN \t'’._,&()\-]*$`)
	spdxToken            = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*(?::LicenseRef-[A-Za-z0-9.-]+)?\+?`)

	licenseTypography = strings.NewReplacer("``", `"`, "''", `"`, "“", `"`, "”", `"`, "https://", "http://")
	licenseStarts     = indexLicenseNotices()
)

func indexLicenseNotices() map[string][][]string {
	starts := make(map[string][][]string)
	for _, text := range strings.Split(licenseNotices, "\n\n===\n\n") {
		var words []string
		for _, line := range strings.Split(text, "\n") {
			words = append(words, licenseWords(line)...)
		}
		for i, word := range words {
			starts[word] = append(starts[word], words[i:])
		}
	}
	return starts
}

type licenseRow struct {
	words []string
	size  int
	blank bool
}

func licenseHeaderLines(span sourceComment, firstCode int) []bool {
	limit := min(len(span.lines), firstCode-span.start)
	if limit <= 0 || span.pythonDoc || span.bareString {
		return nil
	}
	var exempt []bool
	rows := make([]licenseRow, limit)
	bang := strings.HasPrefix(span.lines[0].raw, "/*!")
	for i, line := range span.lines[:limit] {
		if !line.full {
			continue
		}
		body := line.body
		if i == 0 && bang {
			body = strings.TrimSpace(strings.TrimPrefix(body, "!"))
		}
		if body == "" {
			rows[i].blank = true
			continue
		}
		if licenseNoticeLine(body) {
			exempt = markDirectiveLines(exempt, len(span.lines), i, i)
		}
		words := licenseWords(gnuWorkName(body))
		size := 0
		for _, word := range words {
			size += len(word) + 1
		}
		rows[i].words, rows[i].size = words, size
	}
	for i := 0; i < len(rows); i++ {
		if len(rows[i].words) == 0 {
			continue
		}
		if end := lastLicenseRow(rows, i); end >= i {
			exempt = markDirectiveLines(exempt, len(span.lines), i, end)
			i = end
		}
	}
	if exempt != nil && bang && rows[0].blank {
		exempt[0] = true
	}
	return exempt
}

func lastLicenseRow(rows []licenseRow, start int) int {
	last := start - 1
	for _, candidate := range licenseStarts[rows[start].words[0]] {
		rest, size := candidate, 0
		for i := start; i < len(rows); i++ {
			row := rows[i]
			if row.blank {
				continue
			}
			if len(row.words) == 0 || len(row.words) > len(rest) || !slices.Equal(row.words, rest[:len(row.words)]) {
				break
			}
			rest = rest[len(row.words):]
			size += row.size
			if size-1 >= 15 {
				last = max(last, i)
			}
		}
	}
	return last
}

func licenseWords(text string) []string {
	text = strings.TrimSpace(text)
	if len(text) >= 2 && strings.ContainsRune("*-+", rune(text[0])) && isSpaceByte(text[1]) {
		text = text[2:]
	} else if len(text) >= 3 && text[0] >= '1' && text[0] <= '4' && (text[1] == '.' || text[1] == ')') && isSpaceByte(text[2]) {
		text = text[3:]
	}
	words := strings.Fields(strings.ToLower(licenseTypography.Replace(text)))
	for i, word := range words {
		words[i] = strings.TrimRight(word, ".,:;")
	}
	return words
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
	if prefix := copyrightPrefix.FindString(text); prefix != "" {
		holder := text[len(prefix):]
		holder = holder[len(copyrightSymbol.FindString(holder)):]
		if name, rest, ok := strings.Cut(holder, ". Licensed under "); ok && licensedUnder.MatchString("Licensed under "+rest) {
			holder = name
		}
		holder = strings.TrimSuffix(holder, " All rights reserved.")
		if date := copyrightYears.FindString(holder); date != "" {
			holder = strings.TrimPrefix(holder[len(date):], "by ")
		}
		return legalHolder(holder)
	}
	if project, ok := strings.CutPrefix(text, "This file is part of "); ok {
		return legalHolder(project)
	}
	return false
}

func legalHolder(text string) bool {
	text = strings.TrimSuffix(strings.TrimSpace(text), ".")
	if i := strings.LastIndexAny(text, " \t"); i < 0 {
		return copyrightHandle.MatchString(text) || copyrightContact(text)
	} else if copyrightContact(text[i+1:]) {
		text = strings.TrimRight(text[:i], " \t,")
		if copyrightHandle.MatchString(text) {
			return true
		}
	}
	if !copyrightHolderChars.MatchString(text) {
		return false
	}
	words := strings.Fields(text)
	named := false
	for i, word := range words {
		first, width := utf8.DecodeRuneInString(word)
		if strings.HasSuffix(word, ".") && i < len(words)-1 && width+1 != len(word) {
			switch word {
			case "Jr.", "Sr.", "St.":
			case "Inc.", "Corp.", "Co.", "Ltd.", "LLC.", "S.A.", "L.L.C.":
				if words[i+1] != "and" {
					return false
				}
			default:
				return false
			}
		}
		if unicode.IsLetter(first) && !unicode.IsLower(first) || unicode.IsDigit(first) {
			named = true
			continue
		}
		switch strings.TrimRight(word, ".,") {
		case "of", "to", "the", "and", "for", "da", "de", "der", "van", "von", "&", "(other)",
			"authors", "contributors", "maintainers", "developers", "owners", "team", "project":
		default:
			return false
		}
	}
	return named
}

func copyrightContact(text string) bool {
	if len(text) > 1 && text[0] == '<' && text[len(text)-1] == '>' {
		text = text[1 : len(text)-1]
	}
	return copyrightEmail.MatchString(strings.TrimPrefix(text, "mailto:")) || copyrightURL.MatchString(text)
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
