package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func loadPolicyConfig(t *testing.T, body string) *Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "substrate.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestCommentPolicyDefaults(t *testing.T) {
	cfg := loadPolicyConfig(t, `{"profiles":["base"]}`)
	if cfg.PolicyErr() != nil || cfg.PolicyName() != PolicyIntent || !cfg.DocCommentsAllowed() {
		t.Fatalf("defaults: err=%v policy=%s docs=%v", cfg.PolicyErr(), cfg.PolicyName(), cfg.DocCommentsAllowed())
	}
	for rule, want := range map[string]Mode{"narration": ModeBlock, "restates-code": ModeBlock, "change-note": ModeAdvisory, "emoji": ModeAdvisory, RuleAuthored: ModeBlock} {
		if got := cfg.CommentRuleMode(rule); got != want {
			t.Errorf("rule %s mode %v, want %v", rule, got, want)
		}
	}
	for _, tc := range []struct {
		pack   string
		commit bool
		want   Mode
	}{{PackArtifacts, false, ModeBlock}, {PackChatbotVoice, false, ModeAdvisory}, {PackChatbotVoice, true, ModeBlock}, {"vocabulary", true, ModeAdvisory}} {
		if got := cfg.ProsePackMode(tc.pack, tc.commit); got != tc.want {
			t.Errorf("pack %s commit=%v mode %v, want %v", tc.pack, tc.commit, got, tc.want)
		}
	}
	if cfg.ProseGoverns("README.md") || cfg.TaskAccepted("TODO(#1): x") {
		t.Fatal("no prose scope or task format by default")
	}
}

func TestCommentPolicySettings(t *testing.T) {
	cfg := loadPolicyConfig(t, `{"profiles":["base","docs"],"docs":{"include":["docs/**/*.md"]},"unscanned":["docs/vendor/**"],
		"comment":{"policy":"directives","block":["change-note"],"task_format":"TODO\\(#[0-9]+\\)"},
		"prose":{"preset":"strict"}}`)
	if cfg.PolicyErr() != nil || !cfg.Directives() || cfg.DocCommentsAllowed() {
		t.Fatalf("directives: err=%v directives=%v docs=%v", cfg.PolicyErr(), cfg.Directives(), cfg.DocCommentsAllowed())
	}
	if cfg.CommentRuleMode("change-note") != ModeBlock || cfg.ProsePackMode("cadence", false) != ModeBlock {
		t.Fatal("promotion and strict preset must block")
	}
	if !cfg.TaskAccepted("TODO(#12): drop after v2") || cfg.TaskAccepted("TODO: later") {
		t.Fatal("task format")
	}
	if !cfg.ProseGoverns("docs/guide.md") || cfg.ProseGoverns("docs/vendor/x.md") || cfg.ProseGoverns("README.md") {
		t.Fatal("prose scope follows docs.include minus unscanned")
	}
	allowed := loadPolicyConfig(t, `{"comment":{"policy":"directives","doc_comments":"allowed"}}`)
	if !allowed.DocCommentsAllowed() {
		t.Fatal("doc_comments allowed")
	}
}

func TestCommentPolicyCannotDemoteDefaultBlocks(t *testing.T) {
	attempts := []struct{ name, body string }{
		{"empty block lists", `{"comment":{"policy":%q,"block":[]},"prose":{"block":[]}}`},
		{"advisory lists", `{
			"comment":{"policy":%q,"advisory":["banner","todo-chatter","narration","step-numbering","prose-block","restates-code","authored-comment"]},
			"prose":{"advisory":["artifacts"]}
		}`},
		{"rule maps", `{
			"comment":{"policy":%q,"rules":{
				"banner":"advisory","todo-chatter":"advisory","narration":"advisory","step-numbering":"advisory",
				"prose-block":"advisory","restates-code":"advisory","authored-comment":"advisory"
			}},
			"prose":{"rules":{"artifacts":"advisory"}}
		}`},
	}
	for _, policy := range []string{PolicyIntent, PolicyDirectives} {
		for _, tc := range attempts {
			t.Run(policy+"/"+tc.name, func(t *testing.T) {
				cfg := loadPolicyConfig(t, fmt.Sprintf(tc.body, policy))
				if err := cfg.PolicyErr(); err != nil || cfg.PolicyName() != policy {
					t.Fatalf("policy = %q, err = %v; want %q without error", cfg.PolicyName(), err, policy)
				}
				for _, rule := range []string{"banner", "todo-chatter", "narration", "step-numbering", "prose-block", "restates-code", RuleAuthored} {
					if got := cfg.CommentRuleMode(rule); got != ModeBlock {
						t.Errorf("rule %s mode %v, want %v", rule, got, ModeBlock)
					}
				}
				if got := cfg.ProsePackMode(PackArtifacts, false); got != ModeBlock {
					t.Errorf("pack %s mode %v, want %v", PackArtifacts, got, ModeBlock)
				}
			})
		}
	}
}

func TestCommentPolicyRejectsInvalidValues(t *testing.T) {
	for name, body := range map[string]string{
		"policy":      `{"comment":{"policy":"none"}}`,
		"rule":        `{"comment":{"block":["no-such-rule"]}}`,
		"docs":        `{"comment":{"doc_comments":"sometimes"}}`,
		"task":        `{"comment":{"task_format":"("}}`,
		"preset":      `{"prose":{"preset":"loose"}}`,
		"pack":        `{"prose":{"block":["no-such-pack"]}}`,
		"placeholder": `{"prose":{"placeholders":["("]}}`,
	} {
		if loadPolicyConfig(t, body).PolicyErr() == nil {
			t.Errorf("%s: invalid value accepted", name)
		}
	}
}

func TestStricterKeepsTheStricterExemptions(t *testing.T) {
	base := loadPolicyConfig(t, `{"unscanned":["vendor/**"],"comment":{"policy":"directives","allow_tags":["WHY:","HACK:"]},"prose":{"preset":"strict","include":["README.md"]}}`)
	cand := loadPolicyConfig(t, `{"unscanned":["vendor/**","imported/**"],"comment":{"policy":"intent","doc_comments":"allowed","allow_tags":["WHY:","NOTE:"]},"prose":{"include":["docs/**/*.md"]}}`)
	got := Stricter(base, cand)
	if !got.Directives() || got.DocCommentsAllowed() || got.Prose.Preset != PresetStrict {
		t.Fatalf("policy loosened: directives=%v docs=%v preset=%s", got.Directives(), got.DocCommentsAllowed(), got.Prose.Preset)
	}
	if got.Unscans("imported/a.py") || !got.Unscans("vendor/a.py") {
		t.Fatal("a new unscanned path must not exempt the change that adds it")
	}
	if len(got.CommentTags) != 1 || got.CommentTags[0] != "WHY:" {
		t.Fatalf("allow tags %v", got.CommentTags)
	}
	if !got.ProseGoverns("README.md") || !got.ProseGoverns("docs/a.md") {
		t.Fatal("narrowing prose.include must not exempt the change that narrows it")
	}
	if Stricter(&Config{Present: false}, cand) != cand {
		t.Fatal("a base without substrate.json leaves the candidate config")
	}
}

func TestStricterTaskFormatsNeedBothSides(t *testing.T) {
	none := loadPolicyConfig(t, `{"comment":{"policy":"intent"}}`)
	issue := loadPolicyConfig(t, `{"comment":{"policy":"intent","task_format":"^TODO\\(#[0-9]+\\)"}}`)
	prefix := loadPolicyConfig(t, `{"comment":{"policy":"intent","task_format":"^TODO\\("}}`)
	const linked, owned = "TODO(#42) retire the proxy", "TODO(@ana) retire the proxy"
	if Stricter(none, issue).TaskAccepted(linked) {
		t.Fatal("a first task_format must not exempt the change that adds it")
	}
	if Stricter(issue, none).TaskAccepted(linked) {
		t.Fatal("removing task_format must apply to the change that removes it")
	}
	both := Stricter(prefix, issue)
	if !both.TaskAccepted(linked) || both.TaskAccepted(owned) {
		t.Fatalf("two formats must both match: linked=%v owned=%v", both.TaskAccepted(linked), both.TaskAccepted(owned))
	}
	if !Stricter(issue, issue).TaskAccepted(linked) {
		t.Fatal("an unchanged task_format stopped accepting its tasks")
	}
}
