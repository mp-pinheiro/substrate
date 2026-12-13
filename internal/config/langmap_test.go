package config

import "testing"

func TestStricterLangMapKeepsSourceClaimsFromEitherSide(t *testing.T) {
	parse := func(body string) *LangMap {
		t.Helper()
		m, err := ParseLangMap("langmap.json", []byte(body), 1)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	base := parse(`{".old":{"mode":"line","profile":"old"},".md":{"mode":"owned","profile":"docs"},".ignore":{"mode":"exempt"},"__shebang__":[{"match":["sh"],"entry":{"mode":"ast","profile":"shell"}}]}`)
	cand := parse(`{".new":{"mode":"line","profile":"new"},".md":{"mode":"exempt"},".ignore":{"mode":"exempt"},".wrapper":{"mode":"exempt"}}`)
	merged := StricterLangMap(base, cand)
	for _, tc := range []struct{ rel, first, mode, profile string }{
		{"file.old", "", "line", "old"},
		{"file.new", "", "line", "new"},
		{"guide.md", "", "owned", "docs"},
		{"file.ignore", "", "exempt", ""},
		{"run.wrapper", "#!/usr/bin/env sh", "ast", "shell"},
	} {
		entry, ok := merged.EntryForSource(tc.rel, tc.first)
		if !ok || entry.Mode != tc.mode || entry.Profile != tc.profile {
			t.Errorf("%s: claim = %+v, present = %t; want %s from %q", tc.rel, entry, ok, tc.mode, tc.profile)
		}
	}
}

func TestStricterLangMapKeepsTheCommittedSourceParser(t *testing.T) {
	base, err := ParseLangMap("base", []byte(`{
		".sh":{"mode":"line","markers":["#"]},
		".go":{"mode":"ast","ast_lang":"go","markers":["//"]},
		"__shebang__":[{"match":["sh"],"entry":{"mode":"line","markers":["#"]}}]
	}`), 1)
	if err != nil {
		t.Fatal(err)
	}
	cand, err := ParseLangMap("candidate", []byte(`{
		".sh":{"mode":"line","markers":["//"]},
		".go":{"mode":"line","markers":["#"]},
		"__shebang__":[{"match":["sh"],"entry":{"mode":"line","markers":["//"]}}]
	}`), 1)
	if err != nil {
		t.Fatal(err)
	}
	merged := StricterLangMap(base, cand)
	baseCfg := loadPolicyConfig(t, `{"unscanned":["imported.sh"]}`)
	candCfg := loadPolicyConfig(t, `{}`)
	cfg := Stricter(baseCfg, candCfg)
	for _, tc := range []struct{ rel, first, mode, marker string }{
		{"script.sh", "", "line", "#"},
		{"main.go", "", "ast", "//"},
		{"entrypoint", "#!/usr/bin/env sh", "line", "#"},
		{"imported.sh", "", "line", "//"},
	} {
		if entry, ok := cfg.ScopedEntryForSource(merged, tc.rel, tc.first); !ok || entry.Mode != tc.mode ||
			len(entry.Markers) != 1 || entry.Markers[0] != tc.marker {
			t.Errorf("%s: scoped claim = %+v, present = %t; want %s with %q", tc.rel, entry, ok, tc.mode, tc.marker)
		}
	}
	if entry, ok := merged.EntryForExt(".sh"); !ok || len(entry.Markers) != 1 || entry.Markers[0] != "#" {
		t.Errorf(".sh: extension claim = %+v, present = %t; want committed marker", entry, ok)
	}
	if entry, ok := merged.EntryForInterpreter("sh"); !ok || len(entry.Markers) != 1 || entry.Markers[0] != "#" {
		t.Errorf("sh: interpreter claim = %+v, present = %t; want committed marker", entry, ok)
	}
}

func TestStricterLangMapKeepsCommittedMarkdownGovernance(t *testing.T) {
	base, err := ParseLangMap("base", []byte(`{".md":{"mode":"owned","profile":"docs"}}`), 1)
	if err != nil {
		t.Fatal(err)
	}
	cand, err := ParseLangMap("candidate", []byte(`{
		".md":{"mode":"line","markers":["%%"]},
		".txt":{"mode":"line","markers":["%%"]}
	}`), 1)
	if err != nil {
		t.Fatal(err)
	}
	merged := StricterLangMap(base, cand)
	cfg := Stricter(loadPolicyConfig(t, `{"prose":{"include":["guide.md","manual.txt"]}}`), loadPolicyConfig(t, `{}`))
	for _, path := range []string{"guide.md", "manual.txt"} {
		entry, ok := cfg.ScopedEntryForSource(merged, path, "")
		if !cfg.ProseGoverns(path) || ok && (entry.Mode == "exempt" || IsSourceMode(entry.Mode, true)) {
			t.Errorf("%s: candidate source claim overrode committed prose: %+v", path, entry)
		}
	}
	entry, ok := cfg.ScopedEntryForSource(merged, "snippet.md", "")
	if !ok || entry.Mode != "line" {
		t.Errorf("new claim for previously ungoverned snippet.md = %+v, present = %t", entry, ok)
	}
}
