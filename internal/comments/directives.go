package comments

import (
	"regexp"
	"strings"
)

var (
	machinePrefix = regexp.MustCompile(`(?i)^(?:go:|\+build\b|nolint(?:nextline)?\b|lint:ignore\b|` +
		`type:[ \t]*ignore\b|noqa\b|pyright:|mypy:|ruff:|pylint:|pragma:|fmt:[ \t]*(?:off|on|skip)\b|isort:|nosec\b|` +
		`shellcheck\b|@formatter:[ \t]*(?:off|on)\b|` +
		`eslint\b|prettier-ignore\b|@ts-(?:ignore|expect-error|nocheck|check)\b|biome-ignore\b|oxlint\b|` +
		`deno-(?:lint|fmt)-ignore\b|(?:istanbul|c8|v8)[ \t]+ignore\b|/[ \t]*<reference\b|` +
		`@jsx(?:frag|runtime|importsource)?\b|[@#]__pure__\b|webpackchunkname\b|` +
		`clang-format[ \t]+(?:off|on)\b|iwyu[ \t]+pragma\b|luacheck:|-@|` +
		`tflint-ignore\b|checkov:skip\b|trivy:ignore\b|tfsec:ignore\b|sqlfluff\b|` +
		`yaml-language-server:|keep-sorted\b|(?:end)?region\b|swiftlint:|ktlint\b|noinspection\b|` +
		`gitleaks:allow\b|cspell:|markdownlint-disable\b)`)
	machineAnywhere = regexp.MustCompile(`(?i)-\*-.*-\*-|\bvim:|\bcoding[ \t]*[:=][ \t]*[-\w.]+|` +
		`\bspdx-license-identifier\b|@generated\b|\bdo[ \t]+not[ \t]+edit\b`)
	licenseHeader = regexp.MustCompile(`(?i)\b(?:copyright|license)\b`)
	cgoExport     = regexp.MustCompile(`^export[ \t]+[\pL_][\pL\pN_]*$`)
	versionPin    = regexp.MustCompile(`(?i)^v?[0-9]+(?:\.[0-9]+){0,2}(?:[-+][-.0-9a-z]+)*$`)
	pinnedUses    = regexp.MustCompile(`^[ \t]*(?:-[ \t]+)?uses:[ \t]*['"]?[^@\s'"#]+@(?:[a-fA-F0-9]{40}|[a-fA-F0-9]{64})['"]?[ \t]*$`)
	typeTag       = regexp.MustCompile(`^@(?:type|satisfies)[ \t]*\{.*\}$|^@typedef[ \t]*\{.*\}[ \t]*[\pL_$][\pL\pN_$]*$|^@import[ \t]+.+[ \t]+from[ \t]+(?:"[^"]*"|'[^']*')$`)
)

func machineDirective(line commentLine, code string) bool {
	return isDirectiveExempt(line.raw, nil) ||
		strings.HasPrefix(line.body, "substrate:") || strings.HasPrefix(line.body, "substrate-") ||
		machinePrefix.MatchString(line.body) || machineAnywhere.MatchString(line.body) ||
		strings.HasPrefix(line.raw, "//") && cgoExport.MatchString(line.body) ||
		strings.HasPrefix(line.raw, "#") && versionPin.MatchString(line.body) && pinnedUses.MatchString(code) ||
		typeTag.MatchString(line.body)
}

func onlyTypeTags(span sourceComment) bool {
	tagged := false
	for _, line := range span.lines {
		if line.body == "" {
			continue
		}
		if !typeTag.MatchString(line.body) {
			return false
		}
		tagged = true
	}
	return tagged
}

func authoredLine(span sourceComment, code []string, header, python bool) int {
	if header {
		for _, line := range span.lines {
			if licenseHeader.MatchString(line.body) {
				return 0
			}
		}
	}

	firstEmpty := 0
	hasDirective := false
	for i := 0; i < len(span.lines); i++ {
		line := span.lines[i]
		lineno := span.start + i
		if line.body == "" {
			if firstEmpty == 0 {
				firstEmpty = lineno
			}
			continue
		}
		if python && line.full && line.body == "/// script" {
			for j := i + 1; j < len(span.lines); j++ {
				if span.lines[j].body == "///" {
					i = j
					hasDirective = true
					break
				}
			}
			if i != lineno-span.start {
				continue
			}
		}
		if machineDirective(line, code[lineno-1]) || markerExempts(line.raw, true) {
			hasDirective = true
			continue
		}
		return lineno
	}
	if hasDirective {
		return 0
	}
	return firstEmpty
}
