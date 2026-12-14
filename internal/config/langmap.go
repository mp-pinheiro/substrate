package config

import (
	"bufio"
	"bytes"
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
	return c.scopedSourceEntry(m, rel, func() (string, bool) { return ScopedShebangInterpreter(firstLine) })
}

func (c *Config) ScopedEntryForFile(m *LangMap, rel, path string) (LangEntry, bool) {
	return c.scopedSourceEntry(m, rel, func() (string, bool) {
		line, err := readShebang(path)
		if err != nil {
			return "", false
		}
		return ScopedShebangInterpreter(line)
	})
}

func (c *Config) ScopedEntryForChange(m *LangMap, rel string, current, before []byte) (LangEntry, bool) {
	entry, ok := c.ScopedEntryForSource(m, rel, shebangLine(current))
	if ok && IsSourceMode(entry.Mode, true) || m == nil || m.base == nil || c.comparison == nil || c.basePolicyErr != nil {
		return entry, ok
	}
	first := shebangLine(before)
	prior := c.comparison
	if first != "" && !prior.Unscans(rel) {
		if previous, found := prior.ScopedEntryForSource(m.base, rel, first); found && IsSourceMode(previous.Mode, true) {
			return previous, true
		}
	}
	return entry, ok
}

func shebangLine(content []byte) string {
	if !bytes.HasPrefix(content, []byte("#!")) {
		return ""
	}
	line, _, _ := bytes.Cut(content, []byte{'\n'})
	return string(line)
}

func (c *Config) scopedSourceEntry(m *LangMap, rel string, parse func() (string, bool)) (LangEntry, bool) {
	if m == nil {
		return LangEntry{}, false
	}
	ext := extOf(rel)
	var interp string
	var parsed, found bool
	interpreter := func() (string, bool) {
		if !parsed {
			interp, found = parse()
			parsed = true
		}
		return interp, found
	}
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
	line, err := readShebang(path)
	if err != nil {
		return "", false
	}
	return parseShebang(line)
}

func readShebang(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	line, _ := bufio.NewReader(f).ReadString('\n')
	return line, nil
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

const envSpace = " \t\n\v\f\r"

func ScopedShebangInterpreter(line string) (string, bool) {
	text, ok := strings.CutPrefix(line, "#!")
	if !ok {
		return "", false
	}
	program, options := firstEnvWord(strings.Trim(text, " \t\r\n"))
	if program == "" {
		return "", false
	}
	if interpreter := baseName(program); interpreter != "env" {
		return interpreter, true
	}
	if payload, split := strings.CutPrefix(options, "--split-string="); split {
		return envSplitInterpreter(payload)
	}
	if strings.HasPrefix(options, "-") && !strings.HasPrefix(options, "--") {
		for i := 1; i < len(options); i++ {
			switch options[i] {
			case 'i', 'v':
			case 'S':
				return envSplitInterpreter(options[i+1:])
			default:
				return "", false
			}
		}
		return "", false
	}
	if options == "" || strings.HasPrefix(options, "--") || strings.ContainsAny(options, envSpace+"=") {
		return "", false
	}
	return baseName(options), true
}

func firstEnvWord(text string) (word, rest string) {
	if i := strings.IndexAny(text, envSpace); i >= 0 {
		return text[:i], strings.TrimLeft(text[i:], envSpace)
	}
	return text, ""
}

func envSplitInterpreter(text string) (string, bool) {
	options, firstOperand := true, true
	for {
		word, rest, ok := nextSplitWord(text)
		if !ok {
			return "", false
		}
		text = rest
		if options && word == "--" {
			options = false
			continue
		}
		if firstOperand && word == "-" {
			firstOperand = false
			options = false
			continue
		}
		if options && strings.HasPrefix(word, "-") {
			if strings.HasPrefix(word, "--") {
				name, _, value := strings.Cut(word, "=")
				switch name {
				case "--unset", "--chdir", "--argv0":
					if !value {
						if _, text, ok = nextSplitWord(text); !ok {
							return "", false
						}
					}
				case "--block-signal", "--default-signal", "--ignore-signal":
				case "--ignore-environment", "--list-signal-handling", "--debug":
					if value {
						return "", false
					}
				default:
					return "", false
				}
				continue
			}
			for i := 1; i < len(word); i++ {
				switch word[i] {
				case 'i', 'v':
				case 'a', 'C', 'u':
					if i+1 == len(word) {
						if _, text, ok = nextSplitWord(text); !ok {
							return "", false
						}
					}
					i = len(word)
				default:
					return "", false
				}
			}
			continue
		}
		options, firstOperand = false, false
		if name, _, assignment := strings.Cut(word, "="); assignment && name != "" {
			continue
		}
		if word == "" {
			return "", false
		}
		return baseName(word), true
	}
}

func nextSplitWord(text string) (word, rest string, ok bool) {
	text = strings.TrimLeft(text, envSpace)
	for strings.HasPrefix(text, `\_`) {
		text = strings.TrimLeft(text[2:], envSpace)
	}
	if text == "" || text[0] == '#' {
		return "", "", false
	}
	if i := strings.IndexAny(text, envSpace+`"'\$`); i < 0 {
		return text, "", true
	} else if strings.IndexByte(envSpace, text[i]) >= 0 {
		return text[:i], text[i:], true
	}
	var buf strings.Builder
	var quote byte
	for i := 0; i < len(text); i++ {
		b := text[i]
		switch {
		case quote == 0 && strings.IndexByte(envSpace, b) >= 0:
			return buf.String(), text[i:], true
		case quote == 0 && (b == '\'' || b == '"'):
			quote = b
			continue
		case quote == b:
			quote = 0
			continue
		case b == '$' && quote != '\'':
			variable, after, found := strings.Cut(text[i+1:], "}")
			if !found || !strings.HasPrefix(variable, "{") || len(variable) < 2 || !strings.Contains(buf.String(), "=") {
				return "", "", false
			}
			i = len(text) - len(after) - 1
			continue
		case b == '\\' && (quote != '\'' || i+1 < len(text) && strings.ContainsRune(`\'`, rune(text[i+1]))):
			i++
			if i == len(text) {
				return "", "", false
			}
			b = text[i]
			switch b {
			case '_':
				if quote == 0 {
					return buf.String(), text[i+1:], true
				}
				b = ' '
			case 'c':
				return buf.String(), "", quote == 0
			case 'f', 'n', 'r', 't', 'v':
				b = "\f\n\r\t\v"[strings.IndexByte("fnrtv", b)]
			case '"', '#', '$', '\'', '\\':
			default:
				return "", "", false
			}
		}
		buf.WriteByte(b)
	}
	return buf.String(), "", quote == 0
}

func baseName(s string) string {
	if s == "" {
		return ""
	}
	return filepath.Base(s)
}
