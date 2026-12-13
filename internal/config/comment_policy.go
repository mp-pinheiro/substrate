package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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

func decodeCommentPolicy(raw json.RawMessage) (CommentPolicy, error) {
	p := CommentPolicy{Policy: PolicyIntent}
	if len(bytes.TrimSpace(raw)) == 0 {
		return p, nil
	}
	var v struct {
		Policy      *string  `json:"policy"`
		Block       []string `json:"block"`
		DocComments *string  `json:"doc_comments"`
		TaskFormat  *string  `json:"task_format"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return p, fmt.Errorf("comment: %w", err)
	}
	if v.Policy != nil {
		if *v.Policy != PolicyIntent && *v.Policy != PolicyDirectives {
			return p, fmt.Errorf("comment.policy must be %q or %q, found %q", PolicyIntent, PolicyDirectives, *v.Policy)
		}
		p.Policy = *v.Policy
	}
	for _, rule := range v.Block {
		if !slices.Contains(CommentRuleIDs, rule) {
			return p, fmt.Errorf("comment.block names unknown rule %q", rule)
		}
	}
	p.Block = v.Block
	if v.DocComments != nil {
		if *v.DocComments != DocCommentsAllowed && *v.DocComments != DocCommentsRefused {
			return p, fmt.Errorf("comment.doc_comments must be %q or %q, found %q", DocCommentsAllowed, DocCommentsRefused, *v.DocComments)
		}
		p.DocComments = *v.DocComments
	}
	if v.TaskFormat != nil {
		if _, err := regexp.Compile(*v.TaskFormat); err != nil {
			return p, fmt.Errorf("comment.task_format is not a valid regular expression: %w", err)
		}
		p.TaskFormats = []string{*v.TaskFormat}
	}
	return p, nil
}

func decodeProsePolicy(raw json.RawMessage) (ProsePolicy, error) {
	p := ProsePolicy{Preset: PresetDefault}
	if len(bytes.TrimSpace(raw)) == 0 {
		return p, nil
	}
	var v struct {
		Include      *[]string `json:"include"`
		Block        []string  `json:"block"`
		Preset       *string   `json:"preset"`
		Placeholders []string  `json:"placeholders"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return p, fmt.Errorf("prose: %w", err)
	}
	if v.Include != nil {
		p.Include, p.IncludeSet = *v.Include, true
	}
	for _, pack := range v.Block {
		if !slices.Contains(ProsePackIDs, pack) {
			return p, fmt.Errorf("prose.block names unknown pack %q", pack)
		}
	}
	p.Block = v.Block
	if v.Preset != nil {
		if *v.Preset != PresetDefault && *v.Preset != PresetStrict {
			return p, fmt.Errorf("prose.preset must be %q or %q, found %q", PresetDefault, PresetStrict, *v.Preset)
		}
		p.Preset = *v.Preset
	}
	for _, pattern := range v.Placeholders {
		if _, err := regexp.Compile(pattern); err != nil {
			return p, fmt.Errorf("prose.placeholders has an invalid regular expression %q: %w", pattern, err)
		}
	}
	p.Placeholders = v.Placeholders
	return p, nil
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
	if base == nil || !base.Present {
		return cand
	}
	out := *cand
	out.policyErr = errors.Join(base.policyErr, cand.policyErr)
	if base.Directives() {
		out.Comment.Policy = PolicyDirectives
	}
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
