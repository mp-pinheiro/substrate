package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/bashglob"
)

type Mode int

const (
	ModeAdvisory Mode = iota
	ModeBlock
)

const (
	PolicyIntent       = "intent"
	PolicyDirectives   = "directives"
	DocCommentsAllowed = "allowed"
	DocCommentsRefused = "refused"
	PresetDefault      = "default"
	PresetStrict       = "strict"
	PackArtifacts      = "artifacts"
	PackChatbotVoice   = "chatbot-voice"
	RuleAuthored       = "authored-comment"
)

var CommentRuleIDs = []string{
	"banner", "todo-chatter", "narration", "step-numbering", "prose-block", "restates-code",
	"restates-template", "change-note", "chat-residue", "commented-out-code", "doc-restates-name", "emoji",
	RuleAuthored,
}

var commentRuleBlocks = map[string]bool{
	"banner": true, "todo-chatter": true, "narration": true, "step-numbering": true,
	"prose-block": true, "restates-code": true, RuleAuthored: true,
}

var ProsePackIDs = []string{
	PackArtifacts, PackChatbotVoice, "vocabulary", "cadence", "parallelism", "typography", "headings",
	"volatile", "identifiers", "timeless", "density",
}

type CommentPolicy struct {
	Policy      string
	Block       []string
	DocComments string
	TaskFormats []string
}

type ProsePolicy struct {
	Include      []string
	IncludeSet   bool
	Block        []string
	Preset       string
	Placeholders []string
}

func decodePolicyFields(raw json.RawMessage, section string, fields map[string]any) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	if raw[0] != '{' {
		return fmt.Errorf("%s must be an object", section)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return fmt.Errorf("%s: %w", section, err)
	}
	seen := make(map[string]struct{}, len(fields))
	var unknown error
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return fmt.Errorf("%s: %w", section, err)
		}
		key := token.(string)
		folded := strings.ToLower(key)
		if _, ok := seen[folded]; ok {
			return fmt.Errorf("%s: duplicate key %q", section, key)
		}
		seen[folded] = struct{}{}
		dest, ok := fields[key]
		if !ok {
			if unknown == nil {
				unknown = fmt.Errorf("%s: unknown key %q", section, key)
			}
			dest = new(json.RawMessage)
		}
		if err := dec.Decode(dest); err != nil {
			return fmt.Errorf("%s.%s: %w", section, key, err)
		}
	}
	return unknown
}

func decodeCommentPolicy(raw json.RawMessage) (CommentPolicy, error) {
	p := CommentPolicy{Policy: PolicyIntent}
	if len(raw) == 0 {
		return p, nil
	}
	var policy, docComments, taskFormat *string
	var block, tags []string
	if err := decodePolicyFields(raw, "comment", map[string]any{
		"policy": &policy, "block": &block, "doc_comments": &docComments, "task_format": &taskFormat, "allow_tags": &tags,
	}); err != nil {
		return p, err
	}
	if slices.Contains(tags, "") {
		return p, fmt.Errorf("comment.allow_tags must not contain an empty prefix")
	}
	if policy != nil {
		if *policy != PolicyIntent && *policy != PolicyDirectives {
			return p, fmt.Errorf("comment.policy must be %q or %q, found %q", PolicyIntent, PolicyDirectives, *policy)
		}
		p.Policy = *policy
	}
	for _, rule := range block {
		if !slices.Contains(CommentRuleIDs, rule) {
			return p, fmt.Errorf("comment.block names unknown rule %q", rule)
		}
	}
	p.Block = block
	if docComments != nil {
		if *docComments != DocCommentsAllowed && *docComments != DocCommentsRefused {
			return p, fmt.Errorf("comment.doc_comments must be %q or %q, found %q", DocCommentsAllowed, DocCommentsRefused, *docComments)
		}
		p.DocComments = *docComments
	}
	if taskFormat != nil {
		format, err := regexp.Compile(*taskFormat)
		if err != nil {
			return p, fmt.Errorf("comment.task_format is not a valid regular expression: %w", err)
		}
		if matchesReferenceFreeTask(format) {
			return p, fmt.Errorf("comment.task_format must require a task reference")
		}
		p.TaskFormats = []string{*taskFormat}
	}
	return p, nil
}

func decodeProsePolicy(raw json.RawMessage) (ProsePolicy, error) {
	p := ProsePolicy{Preset: PresetDefault}
	if len(raw) == 0 {
		return p, nil
	}
	var include *[]string
	var block, placeholders []string
	var preset *string
	if err := decodePolicyFields(raw, "prose", map[string]any{
		"include": &include, "block": &block, "preset": &preset, "placeholders": &placeholders,
	}); err != nil {
		return p, err
	}
	if include != nil {
		for _, pattern := range *include {
			if !validDocsPattern(pattern) {
				return p, fmt.Errorf("prose.include must contain repository-relative globs, found %q", pattern)
			}
		}
		p.Include, p.IncludeSet = *include, true
	}
	for _, pack := range block {
		if !slices.Contains(ProsePackIDs, pack) {
			return p, fmt.Errorf("prose.block names unknown pack %q", pack)
		}
	}
	p.Block = block
	if preset != nil {
		if *preset != PresetDefault && *preset != PresetStrict {
			return p, fmt.Errorf("prose.preset must be %q or %q, found %q", PresetDefault, PresetStrict, *preset)
		}
		p.Preset = *preset
	}
	for _, pattern := range placeholders {
		if _, err := regexp.Compile(pattern); err != nil {
			return p, fmt.Errorf("prose.placeholders has an invalid regular expression %q: %w", pattern, err)
		}
	}
	p.Placeholders = placeholders
	return p, nil
}

func validDocsPattern(pattern string) bool {
	if pattern == "" || pattern == "." || pattern == ".." || strings.HasPrefix(pattern, "../") ||
		path.IsAbs(pattern) || path.Clean(pattern) != pattern || strings.ContainsAny(pattern, "\\:") {
		return false
	}
	for _, ch := range pattern {
		if ch < 0x20 || ch == 0x7f {
			return false
		}
	}
	for {
		part, rest, more := strings.Cut(pattern, "/")
		if part == ".git" {
			return false
		}
		if !more {
			return true
		}
		pattern = rest
	}
}

func decodeDocsInclude(raw json.RawMessage) []string {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	var v struct {
		Include []string `json:"include"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	return v.Include
}

func (c *Config) PolicyErr() error {
	return c.policyErr
}

func (c *Config) BasePolicyErr() error {
	return c.basePolicyErr
}

func (c *Config) WithInvalidBase(err error) *Config {
	if c.policyErr != nil {
		return c
	}
	out := *c
	out.basePolicyErr = fmt.Errorf("committed substrate.json is invalid: %w; using the candidate configuration", err)
	return &out
}

func (c *Config) SlopCheckDisabled(name string) bool {
	matches := func(entries []string) bool {
		for _, entry := range entries {
			if strings.Contains(entry, name) {
				return true
			}
		}
		return false
	}
	return matches(c.disabledChecks) &&
		(c.comparison == nil || matches(c.comparison.disabledChecks))
}

func (c *Config) Directives() bool {
	return c.Comment.Policy == PolicyDirectives
}

func (c *Config) PolicyName() string {
	if c.Directives() {
		return PolicyDirectives
	}
	return PolicyIntent
}

func (c *Config) CommentRuleMode(rule string) Mode {
	if commentRuleBlocks[rule] || slices.Contains(c.Comment.Block, rule) {
		return ModeBlock
	}
	return ModeAdvisory
}

func (c *Config) DocCommentsAllowed() bool {
	return !c.Directives() || c.Comment.DocComments == DocCommentsAllowed
}

func (c *Config) TaskAccepted(text string) bool {
	if len(c.Comment.TaskFormats) == 0 {
		return false
	}
	for _, pattern := range c.Comment.TaskFormats {
		re, err := regexp.Compile(pattern)
		if err != nil || !re.MatchString(text) {
			return false
		}
	}
	return true
}

func (c *Config) ProsePackMode(pack string, commitMessage bool) Mode {
	switch {
	case c.Prose.Preset == PresetStrict, slices.Contains(c.Prose.Block, pack), pack == PackArtifacts:
		return ModeBlock
	case pack == PackChatbotVoice && commitMessage:
		return ModeBlock
	}
	return ModeAdvisory
}

func (c *Config) ProseInclude() []string {
	if c.Prose.IncludeSet {
		return c.Prose.Include
	}
	if slices.Contains(c.Profiles, "docs") {
		return c.DocsInclude
	}
	return nil
}

func (c *Config) ProseGoverns(rel string) bool {
	if c.Unscans(rel) {
		return false
	}
	for _, glob := range c.ProseInclude() {
		if DocsGlobMatch(glob, rel) {
			return true
		}
	}
	return false
}

func DocsGlobMatch(glob, rel string) bool {
	if glob == "" {
		return false
	}
	var b strings.Builder
	b.WriteString("^")
	segments := strings.Split(glob, "/")
	for i, segment := range segments {
		if segment == "**" {
			if i == len(segments)-1 {
				b.WriteString(".*")
			} else {
				b.WriteString("(?:[^/]+/)*")
			}
			continue
		}
		for _, ch := range segment {
			switch ch {
			case '*':
				b.WriteString("[^/]*")
			case '?':
				b.WriteString("[^/]")
			default:
				b.WriteString(regexp.QuoteMeta(string(ch)))
			}
		}
		if i < len(segments)-1 {
			b.WriteString("/")
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	return err == nil && re.MatchString(rel)
}

func (c *Config) Unscans(rel string) bool {
	if !anyGlob(c.Unscanned, rel) {
		return false
	}
	return c.baseUnscanned == nil || anyGlob(*c.baseUnscanned, rel)
}

func anyGlob(globs []string, rel string) bool {
	for _, glob := range globs {
		if glob != "" && bashglob.Match(glob, rel) {
			return true
		}
	}
	return false
}

func Stricter(base, cand *Config) *Config {
	if cand == nil {
		return base
	}
	if cand.policyErr != nil || base == nil || !base.Present {
		return cand
	}
	if base.policyErr != nil {
		return cand.WithInvalidBase(base.policyErr)
	}
	out := *cand
	out.comparison = base
	out.Comment.Policy = base.PolicyName()
	out.Comment.Block = union(base.Comment.Block, cand.Comment.Block)
	if out.Directives() {
		out.Comment.DocComments = DocCommentsRefused
		if base.DocCommentsAllowed() && cand.DocCommentsAllowed() {
			out.Comment.DocComments = DocCommentsAllowed
		}
	}
	out.Comment.TaskFormats = nil
	if len(base.Comment.TaskFormats) > 0 && len(cand.Comment.TaskFormats) > 0 {
		out.Comment.TaskFormats = union(base.Comment.TaskFormats, cand.Comment.TaskFormats)
	}
	out.CommentTags = intersect(base.CommentTags, cand.CommentTags)
	baseUnscanned := append([]string(nil), base.Unscanned...)
	out.baseUnscanned = &baseUnscanned
	if base.Prose.Preset == PresetStrict {
		out.Prose.Preset = PresetStrict
	}
	out.Prose.Block = union(base.Prose.Block, cand.Prose.Block)
	out.Prose.Include, out.Prose.IncludeSet = union(base.ProseInclude(), cand.ProseInclude()), true
	out.Prose.Placeholders = union(base.Prose.Placeholders, cand.Prose.Placeholders)
	return &out
}

func union(a, b []string) []string {
	out := append([]string(nil), a...)
	for _, s := range b {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func intersect(a, b []string) []string {
	var out []string
	for _, s := range a {
		if slices.Contains(b, s) && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}
