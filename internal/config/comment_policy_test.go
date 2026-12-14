package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"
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
	for _, policy := range []string{PolicyIntent, PolicyDirectives} {
		cfg := loadPolicyConfig(t, `{"comment":{"policy":"`+policy+`","block":[]},"prose":{"block":[]}}`)
		if err := cfg.PolicyErr(); err != nil {
			t.Fatal(err)
		}
		for _, rule := range []string{"banner", "todo-chatter", "narration", "step-numbering", "prose-block", "restates-code", "authored-comment"} {
			if got := cfg.CommentRuleMode(rule); got != ModeBlock {
				t.Errorf("%s: rule %s mode %v, want block", policy, rule, got)
			}
		}
		if got := cfg.ProsePackMode(PackArtifacts, false); got != ModeBlock {
			t.Errorf("%s: artifacts mode %v, want block", policy, got)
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

func TestTaskFormatMustRequireReference(t *testing.T) {
	for _, pattern := range []string{`""`, `"."`, `".*"`, `"^TODO$"`, `"^TODO\\("`, `"TODO: fix later"`, `"FIXME placeholder"`, `"for now"`} {
		cfg := loadPolicyConfig(t, `{"comment":{"task_format":`+pattern+`}}`)
		if err := cfg.PolicyErr(); err == nil || !strings.Contains(err.Error(), "comment.task_format must require a task reference") {
			t.Errorf("task_format %s: got %v", pattern, err)
		}
	}
}

func TestTaskFormatRejectsReferenceFreeChatter(t *testing.T) {
	for _, pattern := range []string{
		`"TODO "`, `"(?i)(todo\\s|xxx|temporar|stub)"`, `"^XXX: fix later$"`,
		`"^placeholder fix the upload later$"`, `"^for now\\(owner\\): fix later$"`,
		`"^Temporary$"`, `"^STUB: fix later$"`,
		`"^(TODO|FIXME) - "`,
		`"^(TODO --|FIXME —) "`, `"^TODO\\B[[:punct:]]{2}\\Bfix later$"`,
	} {
		cfg := loadPolicyConfig(t, `{"comment":{"task_format":`+pattern+`}}`)
		if err := cfg.PolicyErr(); err == nil || !strings.Contains(err.Error(), "comment.task_format must require a task reference") {
			t.Errorf("task_format %s: got %v", pattern, err)
		}
	}
}

func TestTaskFormatRejectsASCIISeparatorsWithoutReference(t *testing.T) {
	for r := rune(0); r <= unicode.MaxASCII; r++ {
		if !unicode.IsSpace(r) && !unicode.IsPunct(r) && !unicode.IsSymbol(r) {
			continue
		}
		assertReferenceFreeSeparatorRejected(t, string(r))
	}
}

func TestTaskFormatRejectsCompoundAndUnicodeSeparatorsWithoutReference(t *testing.T) {
	for _, sep := range [...]string{"--", "->", "=>", "::", "...", "!?_", "‑", "—", "﹘", "\U00010EAD", "：", "∶"} {
		for _, infix := range [...]string{sep, sep + " ", " " + sep, " " + sep + " "} {
			assertReferenceFreeSeparatorRejected(t, infix)
		}
	}
}

func assertReferenceFreeSeparatorRejected(t *testing.T, sep string) {
	t.Helper()
	pattern, err := json.Marshal("^" + regexp.QuoteMeta("TODO"+sep+"fix later") + "$")
	if err != nil {
		t.Fatal(err)
	}
	err = loadPolicyConfig(t, `{"comment":{"task_format":`+string(pattern)+`}}`).PolicyErr()
	if err == nil || !strings.Contains(err.Error(), "comment.task_format must require a task reference") {
		t.Errorf("separator %q: got %v", sep, err)
	}
}

func TestTaskFormatAllowsReferenceWithExpandedSeparators(t *testing.T) {
	cfg := loadPolicyConfig(t, `{"comment":{"task_format":"^TODO (--|—) TASK-[0-9]+$"}}`)
	if err := cfg.PolicyErr(); err != nil {
		t.Fatal(err)
	}
}

func TestPolicyRejectsMisspelledAndDuplicateKeys(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"comment typo", `{"comment":{"polcy":"directives"}}`, `comment: unknown key "polcy"`},
		{"prose typo", `{"prose":{"includes":["guide.md"]}}`, `prose: unknown key "includes"`},
		{"advisory list", `{"comment":{"advisory":["narration"]}}`, `comment: unknown key "advisory"`},
		{"rule map", `{"prose":{"rules":{"artifacts":"advisory"}}}`, `prose: unknown key "rules"`},
		{"case variant", `{"comment":{"Policy":"directives"}}`, `comment: unknown key "Policy"`},
		{"comment duplicate", `{"comment":{"policy":"directives","POLICY":"intent"}}`, `comment: duplicate key "POLICY"`},
		{"prose duplicate", `{"prose":{"Include":["guide.md"],"include":[]}}`, `prose: duplicate key "include"`},
		{"empty tag", `{"comment":{"allow_tags":["WHY:",""]}}`, `comment.allow_tags`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := loadPolicyConfig(t, tc.body).PolicyErr()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestProseIncludeRejectsNonCanonicalRepoPaths(t *testing.T) {
	for _, pattern := range []string{`""`, `"."`, `"./docs/**"`, `"/docs/**"`, `"../docs/**"`, `"docs/../**"`, `"docs//**"`, `"docs/"`, `"docs/.git/**"`, `"docs\\**"`, `"docs:/**/*"`, `"docs/\u007f*"`} {
		cfg := loadPolicyConfig(t, `{"prose":{"include":[`+pattern+`]}}`)
		if err := cfg.PolicyErr(); err == nil || !strings.Contains(err.Error(), "prose.include") {
			t.Errorf("prose.include %s: want validation error, got %v", pattern, err)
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

func TestStricterKeepsCommittedPolicyUntilSwitchLands(t *testing.T) {
	intent := loadPolicyConfig(t, `{"comment":{"policy":"intent"}}`)
	directives := loadPolicyConfig(t, `{"comment":{"policy":"directives","doc_comments":"allowed"}}`)
	for _, pair := range [][2]*Config{{intent, directives}, {directives, intent}} {
		if got := Stricter(pair[0], pair[1]).PolicyName(); got != pair[0].PolicyName() {
			t.Errorf("switch from %s to %s judged by %s", pair[0].PolicyName(), pair[1].PolicyName(), got)
		}
	}
}

func TestStricterKeepsScopesFromEitherSide(t *testing.T) {
	base := loadPolicyConfig(t, `{"scopes":{"both/":{"profiles":["go"]},"new/":{"profiles":["docs"]}}}`)
	cand := loadPolicyConfig(t, `{"scopes":{"both/":{"profiles":["lua"]},"old/":{"profiles":["docs"]}}}`)
	got := Stricter(base, cand)
	for _, tc := range []struct {
		path, profile string
		want          bool
	}{
		{"both/a.go", "go", true},
		{"both/a.lua", "lua", true},
		{"both/a.sh", "base", false},
		{"old/a.go", "go", true},
		{"new/a.go", "go", true},
		{"elsewhere/a.go", "go", true},
	} {
		if allows := got.ScopeAllows(tc.path, tc.profile); allows != tc.want {
			t.Errorf("scope allows %s for %s = %t, want %t", tc.path, tc.profile, allows, tc.want)
		}
	}
}

func TestStricterTaskFormatsNeedBothSides(t *testing.T) {
	none := loadPolicyConfig(t, `{"comment":{"policy":"intent"}}`)
	issue := loadPolicyConfig(t, `{"comment":{"policy":"intent","task_format":"^TODO\\(#[0-9]+\\)"}}`)
	project := loadPolicyConfig(t, `{"comment":{"policy":"intent","task_format":"^TODO\\((#|TASK-)[0-9]+\\)"}}`)
	const linked, otherProject = "TODO(#42) retire the proxy", "TODO(TASK-55) retire the proxy"
	if Stricter(none, issue).TaskAccepted(linked) {
		t.Fatal("a first task_format must not exempt the change that adds it")
	}
	if Stricter(issue, none).TaskAccepted(linked) {
		t.Fatal("removing task_format must apply to the change that removes it")
	}
	both := Stricter(project, issue)
	if !both.TaskAccepted(linked) || both.TaskAccepted(otherProject) {
		t.Fatalf("two formats must both match: shared=%v other project=%v", both.TaskAccepted(linked), both.TaskAccepted(otherProject))
	}
	if !Stricter(issue, issue).TaskAccepted(linked) {
		t.Fatal("an unchanged task_format stopped accepting its tasks")
	}
}

func TestSlopChecksDisabledByPathOnlyWhenBothSidesMatch(t *testing.T) {
	base := loadPolicyConfig(t, `{"checks":{"disabled":["checks.d/10-comments.sh","checks.d/11-prose.sh"]}}`)
	cand := loadPolicyConfig(t, `{"checks":{"disabled":["10-comments.sh","checks.d/11-prose.sh.backup"]}}`)
	enabled := loadPolicyConfig(t, `{}`)
	for _, name := range []string{"10-comments.sh", "11-prose.sh"} {
		if !Stricter(base, cand).SlopCheckDisabled(name) {
			t.Errorf("both configurations disable %s by the gate's substring rule", name)
		}
		if Stricter(base, enabled).SlopCheckDisabled(name) || Stricter(enabled, cand).SlopCheckDisabled(name) {
			t.Errorf("one side cannot disable %s", name)
		}
		if !Stricter(nil, cand).SlopCheckDisabled(name) {
			t.Errorf("candidate configuration alone disables %s when there is no base policy", name)
		}
	}
}
