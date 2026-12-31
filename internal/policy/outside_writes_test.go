package policy

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestWritesOutsideTheRepository(t *testing.T) {
	away := func(rel string) func(string) map[string]any {
		return func(root string) map[string]any {
			payload := filePayload(filepath.Join(filepath.Dir(root), "away", rel))(root)
			payload["tool_name"] = "Write"
			return payload
		}
	}
	kit := func(version string) func(t *testing.T, root string) {
		return func(t *testing.T, root string) {
			kitVersion(version)(t, root)
			parent := filepath.Dir(root)
			writeRepoFile(t, parent, "away/other/.substrate/VERSION", "0.4.7\n")
			writeRepoFile(t, parent, "away/versionless/.git/HEAD", "ref: refs/heads/main\n")
			writeRepoFile(t, parent, "away/versionless/substrate.json", "{}")
			writeRepoFile(t, parent, "away/versionless/vendor/.git/HEAD", "ref: refs/heads/main\n")
			writeRepoFile(t, parent, "away/jj/.jj/repo/store/type", "git")
			writeRepoFile(t, parent, "away/jj/substrate.json", "{}")
			writeRepoFile(t, parent, "away/stray/substrate.json", "{}")
			writeRepoFile(t, parent, "away/plain/.git/HEAD", "ref: refs/heads/main\n")
			linkInRepo("plain", "away/linked")(t, parent)
			linkInRepo(filepath.Join(root, "substrate-baseline.json"), "away/alias.json")(t, parent)
			linkInRepo("loop", "away/loop")(t, parent)
		}
	}
	cfg := `{"protected_paths":["**/*.pem"],"ask_paths":["**/*.yml"]}`
	runRuleCases(t, "protect-paths", cfg, []ruleCase{
		{name: "file outside", target: away("a.txt"), want: LevelAllow, files: kit("1.0.0")},
		{name: "new folders outside", target: away("new/deep/a.txt"), want: LevelAllow, files: kit("1.0.0")},
		{name: "repository without a kit", target: away("plain/a.txt"), want: LevelAllow, files: kit("1.0.0")},
		{name: "config file outside any repository", target: away("stray/a.txt"), want: LevelAllow, files: kit("1.0.0")},
		{name: "protected name outside", target: away("server.pem"), want: LevelAllow, files: kit("1.0.0")},
		{name: "ask name outside", target: away("ci.yml"), want: LevelAllow, files: kit("1.0.0")},
		{name: "agent instructions outside", target: away("new/CLAUDE.md"), want: LevelAsk, files: kit("1.0.0")},
		{name: "baseline outside", target: away("substrate-baseline.json"), want: LevelBlock, files: kit("1.0.0")},
		{name: "kit file outside", target: away(".substrate/gate.sh"), want: LevelBlock, files: kit("1.0.0")},
		{name: "file in another checkout", target: away("other/new/a.txt"), want: LevelBlock, files: kit("1.0.0")},
		{name: "file in a checkout without its kit version", target: away("versionless/new/a.txt"), want: LevelBlock, files: kit("1.0.0")},
		{name: "file in a jj checkout without its kit version", target: away("jj/a.txt"), want: LevelBlock, files: kit("1.0.0")},
		{name: "repository inside such a checkout", target: away("versionless/vendor/a.txt"), want: LevelBlock, files: kit("1.0.0")},
		{name: "linked folder outside", target: away("linked/a.txt"), want: LevelBlock, files: kit("1.0.0")},
		{name: "linked file outside", target: away("alias.json"), want: LevelBlock, files: kit("1.0.0")},
		{name: "link loop outside", target: away("loop/a.txt"), want: LevelBlock, files: kit("1.0.0")},
		{name: "file outside a 0.x checkout", target: away("a.txt"), want: LevelBlock, files: kit("0.4.7")},
	})
}

func TestWritesOnlyOneFile(t *testing.T) {
	const script = `@@:open /tmp/a\n@@:find\none\n@@:rep\ntwo\n`
	for payload, want := range map[string]bool{
		`"tool_name":"Write","tool_input":{"file_path":"/tmp/a","content":"MV /repo/b"}`:                                                                  true,
		`"tool_name":"NotebookEdit","tool_input":{"notebook_path":"/tmp/a","new_source":"1"}`:                                                             true,
		`"tool_name":"write","tool_input":{"path":"/tmp/a","content":"x"}`:                                                                                true,
		`"tool_name":"edit","tool_input":{"path":"/tmp/a","old_string":"x","new_string":"y"}`:                                                             true,
		`"tool_name":"edit","routed","tool_input":{"file_path":"/tmp/a","input":"` + script + `"}`:                                                        true,
		`"tool_name":"edit","routed","tool_input":{"file_path":"/tmp/a","path":"/repo/b","input":"` + script + `"}`:                                       true,
		`"tool_name":"edit","routed","tool_input":{"file_path":"/tmp/a","input":"` + script + strings.Replace(script, "/tmp/a", "/tmp/b c", 1) + `"}`:     true,
		`"tool_name":"edit","routed","tool_input":{"file_path":"/tmp/a","input":"` + script + strings.Replace(script, "/tmp/a", "b", 1) + `"}`:            false,
		`"tool_name":"edit","routed","tool_input":{"file_path":"/tmp/a","input":"` + script + strings.Replace(script, " /tmp/a", "\\t/tmp/b", 1) + `"}`:   false,
		`"tool_name":"edit","routed","tool_input":{"file_path":"/tmp/a","input":"` + script + strings.Replace(script, "/tmp/a", "/tmp/a.zip:b", 1) + `"}`: false,
		`"tool_name":"edit","routed","tool_input":{"file_path":"/tmp/a","input":"[/tmp/a#0000]\nMV /repo/b\n` + script + `"}`:                             false,
		`"tool_name":"edit","routed","tool_input":{"file_path":"/tmp/a","input":"` + strings.Replace(script, "/tmp/a", "\u0085/tmp/a", 1) + `"}`:          false,
		`"tool_name":"edit","tool_input":{"path":"/tmp/a","input":"` + script + `"}`:                                                                      false,
		`"tool_name":"edit","routed","tool_input":{"file_path":"/tmp/a","input":"\n[/tmp/a#0000]\nMV\u00a0/repo/b"}`:                                      false,
		`"tool_name":"edit","routed","tool_input":{"file_path":"/tmp/a","input":"[/tmp/a#0000]\nCUT 1.=2 @x"}`:                                            false,
		`"tool_name":"edit","routed","tool_input":{"file_path":"/tmp/a","input":"` + script + `","_input":"MV /b"}`:                                       false,
		`"tool_name":"edit","routed","tool_input":{"file_path":"/tmp/a","input":"` + script + `","edits":[]}`:                                             false,
		`"tool_name":"edit","routed","tool_input":{"file_path":"/tmp/a","edits":[{"rename":"/repo/b","RENAME":""}]}`:                                      false,
		`"tool_name":"apply_patch","routed","tool_input":{"file_path":"/tmp/a","input":"` + script + `"}`:                                                 false,
		`"tool_name":"Write","tool_input":{"file_path":"/tmp/a\n","content":"x"}`:                                                                         false,
		`"tool_name":"Write","tool_input":{"file_path":"/repo/../tmp/a","FILE_PATH":"/tmp/a","content":"x"}`:                                              false,
		`"tool_name":"Write","tool_input":{"file_path":"/tmp/a","path":"/repo/b","Path":"/tmp/a","content":"x"}`:                                          false,
		`"tool_name":"NotebookEdit","tool_input":{"file_path":"/tmp/a","notebook_path":"/repo/b","NOTEBOOK_PATH":""}`:                                     false,
		`"tool_input":{"file_path":"/tmp/a"}`:                  false,
		`"tool_name":"Write","tool_input":["/tmp/a"]`:          false,
		`"tool_name":"unknown","tool_input":{"path":"/tmp/a"}`: false,
	} {
		raw := "{" + strings.Replace(payload, `"routed"`, `"substrate_resolved_target":true`, 1) + "}"
		if d := outsideWriteDecision("/tmp/a", []byte(raw)); (d.Level == LevelAllow) != want {
			t.Errorf("outside write %s: %v, want allow %t", raw, d, want)
		}
	}
}

func TestWritesOnlyRefusesUnusualPaths(t *testing.T) {
	for path, want := range map[string]bool{
		"/tmp/a b/é.txt": true, "/tmp/CLAUDE.md\u0085": false, "/tmp/CLAUDE.md ": false, "/tmp/a\u00a0b": false, "/tmp/a\ufeff": false, "/tmp/a\nb": false, "/tmp//a": false, "/tmp/b/../a": false, "a": false,
	} {
		for _, tool := range []string{"Write", "write", "edit"} {
			raw, err := json.Marshal(map[string]any{"tool_name": tool, "tool_input": map[string]any{"path": path}})
			if err != nil {
				t.Fatal(err)
			}
			d := outsideWriteDecision(path, raw)
			if (d.Level == LevelAllow) != want {
				t.Errorf("%s to %q: got %v, want allow %t", tool, path, d, want)
			}
			if strings.Contains(path, "\u00a0") && !strings.Contains(d.Message, "U+00A0") {
				t.Errorf("%s to %q did not identify the no-break space: %q", tool, path, d.Message)
			}
		}
	}
}

func TestWritesOnlyOneFileRefusesMemberPaths(t *testing.T) {
	const member = "/tmp/a.zip:b"
	for payload, want := range map[string]bool{
		`{"tool_name":"Write","tool_input":{"file_path":"/tmp/a.zip:b"}}`:                                  true,
		`{"tool_name":"write","tool_input":{"path":"/tmp/a.zip:b"}}`:                                       false,
		`{"tool_name":"edit","tool_input":{"path":"/tmp/a.zip:b","old_string":"x"}}`:                       false,
		`{"tool_name":"write","substrate_resolved_target":true,"tool_input":{"file_path":"/tmp/a.zip:b"}}`: false,
	} {
		d := outsideWriteDecision(member, []byte(payload))
		if (d.Level == LevelAllow) != want || (!want && !strings.Contains(d.Message, "colon (:)")) {
			t.Errorf("outside write %s: %v, want allow %t or a colon refusal", payload, d, want)
		}
	}
}
