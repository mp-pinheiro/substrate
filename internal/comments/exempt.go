package comments

import (
	"regexp"
	"slices"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

var (
	shellcheckRe = lazyre.MustCompile(`^[[:space:]]*#[[:space:]]*shellcheck`)
	todoRemoveRe = lazyre.MustCompile(`todo:?[[:space:]]remove[[:space:]]in[[:space:]]`)
	intentTodoRemoveRe = lazyre.MustCompile(`(?i)` + todoRemoveRe.String())
)

func buildAllowTagsRegex(cfg *config.Config) *regexp.Regexp {
	if cfg == nil || len(cfg.CommentTags) == 0 {
		return nil
	}
	pattern := "^[[:space:]]*(" + strings.Join(cfg.CommentTags, "|") + ")"
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil
	}
	return re
}

const commentMarker = "gate:allow-comment"

var markerRe = lazyre.MustCompile(`\bgate:allow-[\w-]+`)

var bareMarkers = lazyre.MustCompile(`^gate:allow-[\w-]+(?:[ \t]+gate:allow-[\w-]+)*$`)

func removeCommentMarker(kind string) string {
	if kind == commentMarker {
		return ""
	}
	return kind
}

func markerExempts(text string, scoped bool) bool {
	if !strings.Contains(text, "gate:allow-") {
		return false
	}
	if !scoped {
		return true
	}
	kinds := markerRe.FindAllString(text, -1)
	for _, kind := range kinds {
		if kind == commentMarker {
			return true
		}
	}
	return len(kinds) > 0 && !hasAlnum(markerRe.ReplaceAllString(text, ""))
}

func scopedMarkerExempts(line commentLine) bool {
	if !strings.Contains(line.raw, "gate:allow-") {
		return false
	}
	kinds := markerRe.FindAllString(line.raw, -1)
	return slices.Contains(kinds, commentMarker) ||
		bareMarkers.MatchString(line.body) && slices.Equal(kinds, strings.Fields(line.body))
}

func appendMarkerUses(uses []MarkerUse, line int, text string) []MarkerUse {
	if !strings.Contains(text, "gate:allow-") {
		return uses
	}
	for _, kind := range markerRe.FindAllString(text, -1) {
		switch kind {
		case "gate:allow-prose", "gate:allow-skip":
		default:
			uses = append(uses, MarkerUse{Line: line, Kind: kind, Text: text})
		}
	}
	return uses
}

func isDirectiveExempt(text string, allowTagsRe *regexp.Regexp) bool {
	if strings.HasPrefix(text, "#!") {
		return true
	}
	if shellcheckRe.MatchString(text) {
		return true
	}
	if strings.Contains(text, "SPDX-License-Identifier") {
		return true
	}
	lower := strings.ToLower(text)
	if todoRemoveRe.MatchString(lower) {
		return true
	}
	if allowTagsRe != nil {
		stripped := strings.TrimLeft(text, "#/- ")
		if allowTagsRe.MatchString(stripped) {
			return true
		}
	}
	return false
}
