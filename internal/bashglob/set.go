package bashglob

import (
	"strings"
	"unicode/utf8"
)

type Set struct {
	literals map[string]struct{}
	globs    [][]token
}

func NewSet(patterns []string) Set {
	set := Set{literals: make(map[string]struct{})}
	for _, pattern := range patterns {
		if !strings.ContainsAny(pattern, `*?[\`) {
			set.literals[replaceInvalid(pattern)] = struct{}{}
		} else if toks, poisoned := tokenize(pattern); !poisoned {
			set.globs = append(set.globs, toks)
		}
	}
	return set
}

func (s Set) Match(name string) bool {
	if _, ok := s.literals[replaceInvalid(name)]; ok {
		return true
	}
	if len(s.globs) == 0 {
		return false
	}
	runes := []rune(name)
	for _, toks := range s.globs {
		if matchTokens(toks, runes) {
			return true
		}
	}
	return false
}

func replaceInvalid(text string) string {
	if utf8.ValidString(text) {
		return text
	}
	return string([]rune(text))
}
