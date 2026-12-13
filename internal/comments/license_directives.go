package comments

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	licenseTitle = regexp.MustCompile(`(?i)^(?:MIT License|Apache License(?:,? Version 2\.0)?|BSD(?:[- ](?:[0-4]|[234]-Clause))? License|GNU (?:Lesser |Affero )?General Public License(?:,? (?:Version |v)[123](?:\.0)?)?|Mozilla Public License(?:,? (?:Version |v\.? ?)[12]\.0)?|ISC License)$`)
	licensedUnder = regexp.MustCompile(`(?i)^licensed under (?:the )?(?:MIT License|Apache License(?:,? Version 2\.0)?|BSD(?:[- ](?:[234]-Clause|style))? License|(?:the )?GNU (?:Lesser |Affero )?General Public License(?:,? (?:Version |v)[123](?:\.0)?)?|Mozilla Public License(?:,? (?:Version |v\.? ?)[12]\.0)?|ISC License)\.?$`)
	licenseURL = regexp.MustCompile(`(?i)^https?://(?:(?:www\.)?apache\.org/licenses/LICENSE-2\.0(?:\.txt)?|(?:www\.)?mozilla\.org/MPL/2\.0/?|(?:www\.)?gnu\.org/licenses/(?:gpl|lgpl|agpl)(?:-[123]\.0)?(?:\.html)?/?)[.]?$`)
	copyrightPrefix = regexp.MustCompile(`(?i)^(copyright\b|SPDX-FileCopyrightText:)[ \t]+`)
	copyrightSymbol = regexp.MustCompile(`(?i)^(?:\(c\)|©)[ \t]*`)
	copyrightYears = regexp.MustCompile(`^[0-9]{4}(?:[ \t]*[-–][ \t]*[0-9]{2,4})?(?:[ \t]*,[ \t]*[0-9]{4}(?:[ \t]*[-–][ \t]*[0-9]{2,4})?)*[ \t]+`)
	copyrightHolderChars = regexp.MustCompile(`^[\pL\pN][\pL\pN \t'’._,&()\-]*$`)
	spdxToken = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*(?::LicenseRef-[A-Za-z0-9.-]+)?\+?`)
)

var licenseBoilerplate = makeLicenseBoilerplate()

func makeLicenseBoilerplate() []string {
	parts := []string{
		`Licensed under the Apache License, Version 2.0 (the "License"); you may not use this file except in compliance with the License. You may obtain a copy of the License at`,
		`Unless required by applicable law or agreed to in writing, software distributed under the License is distributed on an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied. See the License for the specific language governing permissions and limitations under the License.`,
		`Use of this source code is governed by a BSD-style license that can be found in the LICENSE file.`,
		`Redistribution and use in source and binary forms, with or without modification, are permitted provided that the following conditions are met:`,
		`Redistributions of source code must retain the above copyright notice, this list of conditions and the following disclaimer.`,
		`Redistributions in binary form must reproduce the above copyright notice, this list of conditions and the following disclaimer in the documentation and/or other materials provided with the distribution.`,
		`the names of its contributors may be used to endorse or promote products derived from this software without specific prior written permission.`,
		`All advertising materials mentioning features or use of this software must display the following acknowledgement:`,
		`THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.`,
		`Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:`,
		`The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.`,
		`THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.`,
		`Permission to use, copy, modify, and/or distribute this software for any purpose with or without fee is hereby granted, provided that the above copyright notice and this permission notice appear in all copies.`,
		`THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.`,
		`This Source Code Form is subject to the terms of the Mozilla Public License, v. 2.0. If a copy of the MPL was not distributed with this file, You can obtain one at https://mozilla.org/MPL/2.0/.`,
		`This Source Code Form is "Incompatible With Secondary Licenses", as defined by the Mozilla Public License, v. 2.0.`,
	}
	oldGNU := strings.NewReplacer("software:", "software;", "Foundation, either", "Foundation; either")
	for _, name := range []string{"GNU General Public License", "GNU Lesser General Public License", "GNU Affero General Public License", "GNU Library General Public License"} {
		for _, v := range []string{"2", "2.1", "3"} {
			notice := "is free software: you can redistribute it and/or modify it under the terms of the " + name + " as published by the Free Software Foundation, either version " + v + " of the License, or (at your option) any later version."
			parts = append(parts, notice, oldGNU.Replace(notice))
		}
		parts = append(parts,
			"is distributed in the hope that it will be useful, but WITHOUT ANY WARRANTY; without even the implied warranty of MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the "+name+" for more details.",
			"You should have received a copy of the "+name+" along with this program. If not, see <https://www.gnu.org/licenses/>.",
			"You should have received a copy of the "+name+" along with this library. If not, see <https://www.gnu.org/licenses/>.")
	}
	for i, text := range parts {
		parts[i] = strings.ToLower(text)
	}
	return parts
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
	if i := copyrightPrefix.FindStringIndex(text); i != nil {
		spdx := strings.HasPrefix(text, "SPDX-FileCopyrightText:")
		holder := copyrightSymbol.ReplaceAllString(text[i[1]:], "")
		if name, rest, ok := strings.Cut(holder, ". Licensed under "); ok && licensedUnder.MatchString("Licensed under "+rest) {
			holder = name
		}
		holder = strings.TrimSuffix(holder, " All rights reserved.")
		if i := copyrightYears.FindStringIndex(holder); i != nil {
			return legalHolder(holder[i[1]:], false)
		}
		validHolder := legalHolder(holder, true)
		if spdx || validHolder {
			return validHolder
		}
	}
	if project, ok := strings.CutPrefix(text, "This file is part of "); ok {
		return legalHolder(strings.TrimPrefix(project, "the "), true)
	}
	return licenseExcerpt(text)
}

func legalHolder(text string, titleCase bool) bool {
	if holder, contact, ok := strings.Cut(text, " <"); ok {
		if !strings.HasSuffix(contact, ">") || strings.ContainsAny(contact, " \t<") {
			return false
		}
		text = holder
	}
	if !copyrightHolderChars.MatchString(text) {
		return false
	}
	words := strings.Fields(text)
	for i, word := range words {
		last := i == len(words)-1
		if strings.HasSuffix(word, ".") && !last {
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
		first, _ := utf8.DecodeRuneInString(word)
		if titleCase && !unicode.IsUpper(first) {
			switch strings.TrimRight(word, ".,") {
			case "of", "to", "the", "and", "for", "da", "de", "van", "von", "&":
				if i > 0 {
					continue
				}
			}
			return false
		}
	}
	return true
}

func licenseExcerpt(text string) bool {
	text = normalizeCommentText(text)
	if len(text) > 3 && text[0] >= '1' && text[0] <= '4' && (text[1] == '.' || text[1] == ')') && text[2] == ' ' {
		text = text[3:]
	}
	for _, intro := range []string{" is free software:", " is free software;", " is distributed in the hope"} {
		if i := strings.Index(text, intro); i > 0 && legalHolder(text[:i], false) {
			text = text[i+1:]
			break
		}
	}
	text = strings.ToLower(strings.TrimRight(text, ".;:,"))
	if len(text) < 15 {
		return false
	}
	for _, boilerplate := range licenseBoilerplate {
		for from := 0; from < len(boilerplate); {
			i := strings.Index(boilerplate[from:], text)
			if i < 0 {
				break
			}
			i += from
			end := i + len(text)
			if (i == 0 || boilerplate[i-1] == ' ') && (end == len(boilerplate) || strings.ContainsRune(" .;:,", rune(boilerplate[end]))) {
				return true
			}
			from = i + 1
		}
	}
	return false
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
