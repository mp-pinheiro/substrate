package config

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/mp-pinheiro/substrate/internal/bashglob"
	"github.com/mp-pinheiro/substrate/internal/fastio"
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
		Match  *string         `json:"match"`
		Except json.RawMessage `json:"except"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&entry); err != nil || entry.Match == nil || *entry.Match == "" {
		return PathRule{}, false
	}
	rule := PathRule{Match: *entry.Match}
	if len(entry.Except) != 0 {
		if entry.Except[0] != '[' || json.Unmarshal(entry.Except, &rule.Except) != nil {
			return PathRule{}, false
		}
		for _, g := range rule.Except {
			if g == "" {
				return PathRule{}, false
			}
		}
	}
	return rule, true
}

func InvalidPathEntries(path string) ([]string, error) {
	data, err := fastio.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read path lists: %w", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse path lists: %w", err)
	}
	var problems []string
	for _, key := range []string{"protected_paths", "ask_paths"} {
		value := raw[key]
		if value == nil {
			continue
		}
		var entries []json.RawMessage
		if json.Unmarshal(value, &entries) != nil {
			problems = append(problems, key+" must be a list")
			continue
		}
		for i, entry := range entries {
			if entry[0] == '"' {
				continue
			}
			if _, ok := decodePathRule(entry); !ok {
				problems = append(problems, fmt.Sprintf("%s[%d] needs a glob or an object with match and optional except", key, i))
			}
		}
	}
	return problems, nil
}
