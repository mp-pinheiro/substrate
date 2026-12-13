package config

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/kitver"
)

type LangEntry struct {
	Mode    string      `json:"mode"`
	ASTLang string      `json:"ast_lang"`
	Markers []string    `json:"markers"`
	Block   [][2]string `json:"block"`
	Heredoc bool        `json:"heredoc"`
	Profile string      `json:"profile"`
	Owner   string      `json:"owner"`
}

func IsSourceMode(mode string, strict bool) bool {
	if strict {
		return mode == "ast" || mode == "line"
	}
	return mode != "exempt"
}

func ValidateClaimMode(mode string, major int) error {
	if major < 1 {
		return nil
	}
	switch mode {
	case "ast", "line", "exempt", "owned":
		return nil
	default:
		return fmt.Errorf("invalid claim mode %q", mode)
	}
}

type shebangRule struct {
	match []string
	entry LangEntry
}

type LangMap struct {
	byExt   map[string]LangEntry
	shebang []shebangRule
	base    *LangMap
}

type langEntryJSON struct {
	LangEntry
	Owner json.RawMessage `json:"owner"`
}

func (wire *langEntryJSON) entry(major int) (LangEntry, error) {
	if err := ValidateClaimMode(wire.Mode, major); err != nil {
		return LangEntry{}, err
	}
	if major >= 1 && len(wire.Owner) != 0 {
		if err := json.Unmarshal(wire.Owner, &wire.LangEntry.Owner); err != nil {
			return LangEntry{}, fmt.Errorf("decode claim owner: %w", err)
		}
	}
	return wire.LangEntry, nil
}

type shebangRuleJSON struct {
	Match []string      `json:"match"`
	Entry langEntryJSON `json:"entry"`
}

func LoadLangMap(path string) (*LangMap, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read langmap %s: %w", path, err)
	}
	version, _ := os.ReadFile(filepath.Join(filepath.Dir(path), "VERSION"))
	return ParseLangMap(path, data, kitver.ParseMajor(string(version)))
}

func ParseLangMap(path string, data []byte, major int) (*LangMap, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("config: parse langmap %s: %w", path, err)
	}
	lm := &LangMap{byExt: make(map[string]LangEntry, len(raw))}
	if sb, ok := raw["__shebang__"]; ok {
		var rules []shebangRuleJSON
		if err := json.Unmarshal(sb, &rules); err != nil {
			return nil, fmt.Errorf("config: parse langmap shebang table %s: %w", path, err)
		}
		lm.shebang = make([]shebangRule, 0, len(rules))
		for _, r := range rules {
			entry, err := r.Entry.entry(major)
			if err != nil {
				return nil, fmt.Errorf("config: langmap shebang %v in %s: %w", r.Match, path, err)
			}
			lm.shebang = append(lm.shebang, shebangRule{match: r.Match, entry: entry})
		}
		delete(raw, "__shebang__")
	}
	for ext, val := range raw {
		var wire langEntryJSON
		if err := json.Unmarshal(val, &wire); err != nil {
			return nil, fmt.Errorf("config: parse langmap entry %s in %s: %w", ext, path, err)
		}
		entry, err := wire.entry(major)
		if err != nil {
			return nil, fmt.Errorf("config: langmap entry %s in %s: %w", ext, path, err)
		}
		lm.byExt[ext] = entry
	}
	return lm, nil
}

func StricterLangMap(base, cand *LangMap) *LangMap {
	if base == nil || base == cand {
		return cand
	}
	if cand == nil {
		return base
	}
	out := *cand
	out.base = base
	return &out
}

func (m *LangMap) EntryForExt(ext string) (LangEntry, bool) {
	e, ok := m.byExt[ext]
	if m.base != nil {
		previous, present := m.base.EntryForExt(ext)
		return stricterLangEntry(previous, present, e, ok)
	}
	return e, ok
}

func (m *LangMap) EntryForInterpreter(interp string) (LangEntry, bool) {
	entry, ok := m.entryForInterpreter(interp)
	if m.base != nil {
		previous, present := m.base.EntryForInterpreter(interp)
		return stricterLangEntry(previous, present, entry, ok)
	}
	return entry, ok
}

func (m *LangMap) entryForInterpreter(interp string) (LangEntry, bool) {
	for _, r := range m.shebang {
		for _, want := range r.match {
			if want == interp {
				return r.entry, true
			}
		}
	}
	return LangEntry{}, false
}

func (m *LangMap) EntryFor(path string) (LangEntry, bool) {
	if m.base != nil {
		var interp string
		var lookedUp, found bool
		return m.sourceEntry(extOf(path), func() (string, bool) {
			if !lookedUp {
				lookedUp = true
				if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
					interp, found = shebangInterp(path)
				}
			}
			return interp, found
		})
	}
	if e, ok := m.byExt[extOf(path)]; ok {
		return e, true
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return LangEntry{}, false
	}
	interp, ok := shebangInterp(path)
	if !ok {
		return LangEntry{}, false
	}
	return m.EntryForInterpreter(interp)
}

func (m *LangMap) EntryForSource(path, firstLine string) (LangEntry, bool) {
	return m.sourceEntry(extOf(path), func() (string, bool) {
		return parseShebang(firstLine)
	})
}

func (c *Config) ScopedEntryForSource(m *LangMap, rel, firstLine string) (LangEntry, bool) {
	if m == nil {
		return LangEntry{}, false
	}
	ext := extOf(rel)
	interpreter := func() (string, bool) { return parseShebang(firstLine) }
	if m.base == nil || c.basePolicyErr != nil {
		entry, ok := m.ownSourceEntry(ext, interpreter)
		return entry, ok && c.ScopeAllows(rel, entry.Profile)
	}
	base, present := m.base.sourceEntry(ext, interpreter)
	if prior := c.comparison; prior != nil {
		present = present && scopeAllows(prior.Scopes, rel, base.Profile)
		if present && IsSourceMode(base.Mode, true) {
			if !prior.Unscans(rel) {
				return base, true
			}
			present = false
		} else if (!present || base.Mode != "exempt") && prior.ProseGoverns(rel) {
			return base, present
		}
	}
	entry, ok := m.ownSourceEntry(ext, interpreter)
	ok = ok && scopeAllows(c.Scopes, rel, entry.Profile)
	return stricterLangEntry(base, present, entry, ok)
}

func (c *Config) MayScanSource(m *LangMap, rel string) bool {
	if m == nil {
		return false
	}
	ext := extOf(rel)
	if m.base == nil {
		return m.mayScanSource(ext, func(profile string) bool { return c.ScopeAllows(rel, profile) })
	}
	if m.mayScanSource(ext, func(profile string) bool { return scopeAllows(c.Scopes, rel, profile) }) {
		return true
	}
	return c.basePolicyErr == nil && m.base.mayScanSource(ext, func(profile string) bool {
		return c.comparison == nil || scopeAllows(c.comparison.Scopes, rel, profile)
	})
}

func (m *LangMap) mayScanSource(ext string, allowed func(string) bool) bool {
	if entry, ok := m.byExt[ext]; ok {
		return IsSourceMode(entry.Mode, true) && allowed(entry.Profile)
	}
	for _, rule := range m.shebang {
		if IsSourceMode(rule.entry.Mode, true) && allowed(rule.entry.Profile) {
			return true
		}
	}
	return false
}

func (m *LangMap) sourceEntry(ext string, interpreter func() (string, bool)) (LangEntry, bool) {
	if m.base != nil {
		previous, present := m.base.sourceEntry(ext, interpreter)
		if present && IsSourceMode(previous.Mode, true) {
			return previous, true
		}
		entry, ok := m.ownSourceEntry(ext, interpreter)
		return stricterLangEntry(previous, present, entry, ok)
	}
	return m.ownSourceEntry(ext, interpreter)
}

func (m *LangMap) ownSourceEntry(ext string, interpreter func() (string, bool)) (LangEntry, bool) {
	entry, ok := m.byExt[ext]
	if !ok {
		if interp, found := interpreter(); found {
			entry, ok = m.entryForInterpreter(interp)
		}
	}
	return entry, ok
}

func stricterLangEntry(base LangEntry, baseOK bool, cand LangEntry, candOK bool) (LangEntry, bool) {
	switch {
	case baseOK && IsSourceMode(base.Mode, true):
		return base, true
	case candOK && IsSourceMode(cand.Mode, true):
		return cand, true
	case candOK && cand.Mode == "exempt":
		return base, baseOK
	case candOK:
		return cand, true
	default:
		return base, baseOK && base.Mode != "exempt"
	}
}

func extOf(path string) string {
	idx := strings.LastIndexByte(path, '.')
	if idx < 0 {
		return "." + path
	}
	return path[idx:]
}

func shebangInterp(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()

	line, _ := bufio.NewReader(f).ReadString('\n')
	return parseShebang(line)
}

func parseShebang(line string) (string, bool) {
	if !strings.HasPrefix(line, "#!") {
		return "", false
	}

	fields := strings.Fields(line[len("#!"):])
	var first, second string
	if len(fields) > 0 {
		first = fields[0]
	}
	if len(fields) > 1 {
		second = fields[1]
	}
	interp := baseName(first)
	if interp == "env" {
		interp = baseName(second)
	}
	return interp, true
}

func baseName(s string) string {
	if s == "" {
		return ""
	}
	return filepath.Base(s)
}
