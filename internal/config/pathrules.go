package config

import (
	"bytes"
	"encoding/json"

	"github.com/mp-pinheiro/substrate/internal/bashglob"
)

const PathRulesHint = `substrate.json protected_paths and ask_paths entries are globs or {"match": glob, "except": [globs]} objects`

type PathRule struct {
	Match  string
	Except []string
}

func (r PathRule) Matches(path string) bool {
	if !bashglob.Match(r.Match, path) {
		return false
	}
	for _, g := range r.Except {
		if bashglob.Match(g, path) {
			return false
		}
	}
	return true
}

func (c *Config) PathRulesValid(kitMajor int) bool {
	return !c.pathRulesInvalid && (kitMajor < 1 || !c.legacyPathEntries)
}

func (c *Config) Protects(path string) bool {
	return listMatches(c.ProtectedPaths, c.ProtectedRules, path)
}

func (c *Config) Asks(path string) bool {
	return listMatches(c.AskPaths, c.AskRules, path)
}

func listMatches(globs []string, rules []PathRule, path string) bool {
	for _, g := range globs {
		if g != "" && bashglob.Match(g, path) {
			return true
		}
	}
	for _, r := range rules {
		if r.Matches(path) {
			return true
		}
	}
	return false
}

func (c *Config) decodePathList(raw json.RawMessage) ([]string, []PathRule) {
	list := bytes.TrimSpace(raw)
	if len(list) == 0 {
		return nil, nil
	}
	if list[0] != '[' && string(list) != "null" {
		c.legacyPathEntries = true
	}
	var globs []string
	var rules []PathRule
	for _, el := range jqArrayLike(raw) {
		entry := bytes.TrimSpace(el)
		if hasMatchKey(entry) {
			if rule, ok := decodePathRule(entry); ok {
				rules = append(rules, rule)
			} else {
				c.pathRulesInvalid = true
			}
			continue
		}
		if len(entry) == 0 || entry[0] != '"' {
			c.legacyPathEntries = true
		}
		for _, line := range jqStringifyLines(el) {
			if line != "" {
				globs = append(globs, line)
			}
		}
	}
	return globs, rules
}

func hasMatchKey(entry []byte) bool {
	if len(entry) == 0 || entry[0] != '{' {
		return false
	}
	var keys map[string]json.RawMessage
	if json.Unmarshal(entry, &keys) != nil {
		return false
	}
	_, ok := keys["match"]
	return ok
}

func decodePathRule(raw []byte) (PathRule, bool) {
	var entry struct {
		Match  *string   `json:"match"`
		Except *[]string `json:"except"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&entry); err != nil || entry.Match == nil || *entry.Match == "" {
		return PathRule{}, false
	}
	rule := PathRule{Match: *entry.Match}
	if entry.Except != nil {
		for _, g := range *entry.Except {
			if g == "" {
				return PathRule{}, false
			}
			rule.Except = append(rule.Except, g)
		}
	}
	return rule, true
}
