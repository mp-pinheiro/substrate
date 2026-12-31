package hook

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/policy"
)

const writeTestLangMap = `{
  ".yml": {"mode":"line","markers":["#"]},
  ".ts": {"mode":"line","markers":["//"]},
  ".json": {"mode":"exempt"},
  ".py": {"mode":"ast","ast_lang":"python","markers":["#"]}
}`

const (
	writeTestComment = "#" + " The API retries after a deploy."
	writeTestMarker  = "#" + " The API retries after a deploy. gate:allow-comment"
	writeTestSource  = "state: steady\n"
	writeDirectives  = `{"comment":{"policy":"directives"}}`
)

func writeFixture(t *testing.T, committed *string) env {
	t.Helper()
	root := t.TempDir()
	writeGit(t, root, "init", "-q", "-b", "main")
	writeReadNoteFixture(t, root, ".substrate/VERSION", "1.0.0\n")
	writeReadNoteFixture(t, root, ".substrate/langmap.json", writeTestLangMap)
	writeReadNoteFixture(t, root, ".substrate/profiles/base/profile.json", `{"name":"base"}`)
	if committed != nil {
		if *committed != "" {
			writeReadNoteFixture(t, root, "substrate.json", *committed)
		}
		writeGit(t, root, "add", ".")
		writeGit(t, root, "commit", "-qm", "fixture")
	}
	return env{repoRoot: root, substrateDir: filepath.Join(root, ".substrate")}
}

func writeGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.net", "-c", "core.hooksPath=/dev/null", "-c", "commit.gpgSign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writePolicyCase(t *testing.T, e env, tool, name, mode, event string, fields map[string]any) policy.Decision {
	t.Helper()
	if tool == "edit" || tool == "write" {
		fields["path"] = name
	} else {
		fields["file_path"] = name
	}
	data, err := json.Marshal(map[string]any{
		"hook_event_name": event, "tool_name": tool, "cwd": e.repoRoot, "permission_mode": mode, "tool_input": fields,
	})
	if err != nil {
		t.Fatal(err)
	}
	v, malformed := decodePayload(data)
	payload := hookPayload{data: data, value: v, malformed: malformed}
	in, cfg, err := pathInput(e, payload, 1)
	if err != nil || in.FilePath == "" {
		t.Fatalf("could not resolve fixture path %q: %v", in.FilePath, err)
	}
	return protectWriteDecision(context.Background(), e, payload, in, cfg, true)
}

func writeFixtureDecision(t *testing.T, e env, name, content string) policy.Decision {
	t.Helper()
	return writePolicyCase(t, e, "Write", name, "default", "PreToolUse", map[string]any{"content": content})
}

func TestWriteRefusalCommentIdentity(t *testing.T) {
	const (
		one   = "#" + " Set the count.\n"
		two   = "#" + " Set the limit.\n"
		three = "#" + " Set the result.\n"
	)
	cfg := `{"comment":{"block":["restates-template"]}}`
	e := writeFixture(t, &cfg)
	writeReadNoteFixture(t, e.repoRoot, "job.yml", writeTestSource+one+two+three)
	writeReadNoteFixture(t, e.repoRoot, "counter.ts", "let total = 0;\n"+"//"+" Increments the count.\ntotal++;\n")
	const trimmedLine = "# layered defaults\n"
	writeReadNoteFixture(t, e.repoRoot, "prose.yml", writeTestSource+"# custom layout\n"+trimmedLine+"# stable order\n# early policy\n")
	for _, tc := range []struct {
		name, file, old, next string
		all                   bool
		want                  policy.Level
	}{
		{"deleting from a grandfathered run", "job.yml", two, "", false, policy.LevelAllow},
		{"deleting from a grandfathered prose block", "prose.yml", trimmedLine, "", false, policy.LevelAllow},
		{"rewording a grandfathered comment into another flagged one", "job.yml", two, "#" + " Set the timeout.\n", false, policy.LevelBlock},
		{"renaming code under an untouched comment", "counter.ts", "total", "count", true, policy.LevelAllow},
		{"inserting the matching comment over the renamed code", "counter.ts", "total++;\n", "\n" + "//" + " Increments the count.\ncount++;\n", false, policy.LevelBlock},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := writePolicyCase(t, e, "Edit", tc.file, "default", "PreToolUse", map[string]any{"old_string": tc.old, "new_string": tc.next, "replace_all": tc.all})
			if d.Level != tc.want {
				t.Fatalf("got decision %v, want level %v", d, tc.want)
			}
		})
	}
}

func TestWriteRefusalMessages(t *testing.T) {
	const (
		artifact      = "The record ends with turn0search2."
		restatesState = "# Set the state.\n"
		intentRefusal = "substrate: this edit adds comments the comment policy refuses\njob.yml:2: restates-code: " + restatesState +
			"Delete these comments, or move the fact into names or structure. A comment that stays states a reason, invariant, unit or external constraint the code cannot show, for example: // The API drops the first request after a deploy, so retry once (#412).\n"
	)
	for _, tc := range []struct {
		name, cfg, file, after, want string
	}{
		{"intent", `{}`, "job.yml", writeTestSource + restatesState, intentRefusal},
		{
			"empty promotion lists keep defaults", `{"comment":{"policy":"intent","block":[]},"prose":{"block":[]}}`,
			"job.yml", writeTestSource + restatesState, intentRefusal,
		},
		{
			"directives", writeDirectives, "job.yml", writeTestSource + writeTestComment + "\n",
			"substrate: this edit adds comments the comment policy refuses\njob.yml:2: authored-comment: " + writeTestComment + "\n" +
				"This repository allows no authored comments except machine directives. Delete them and move the fact into names or structure.\n",
		},
		{
			"prose", `{"prose":{"include":["README.md"]}}`, "README.md", artifact + "\n",
			"substrate: this edit adds sentences the prose policy refuses\nREADME.md:1: prose/artifacts: chat-citation: turn0search2\nRewrite these sentences in plain language.\n",
		},
		{
			"blocked document pack", `{"prose":{"include":["README.md"],"block":["volatile"]}}`, "README.md", "The gate runs 17 checks.\n",
			"substrate: this edit adds sentences the prose policy refuses\nREADME.md:1: prose/volatile: count: 17 checks\nRewrite these sentences in plain language.\n" +
				"Drop figures, counts and line numbers that change with the code, or keep a reference value in a table.\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := writeFixture(t, &tc.cfg)
			d := writeFixtureDecision(t, e, tc.file, tc.after)
			out, errOut, code := hookOutput(d, true)
			if len(out) != 0 || string(errOut) != tc.want || code != 2 {
				t.Fatalf("got exit=%d stdout=%q stderr=%q; want stderr=%q", code, out, errOut, tc.want)
			}
		})
	}
}

func TestWriteMarkerApproval(t *testing.T) {
	cfg := `{"comment":{"policy":"directives"},"prose":{"include":["README.md"]}}`
	e := writeFixture(t, &cfg)
	const prose = "The record ends with turn0search2. " + "<!--" + " gate:allow-prose -->"
	for _, tc := range []struct{ name, after, want string }{
		{"job.yml", writeTestSource + writeTestMarker + "\n", "Approve the new gate:allow-comment at job.yml:2? It exempts this text from the comment policy: " + writeTestMarker},
		{"README.md", prose + "\n", "Approve the new gate:allow-prose at README.md:1? It exempts this text from the prose policy: " + prose},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fields := map[string]any{"content": tc.after}
			d := writePolicyCase(t, e, "Write", tc.name, "default", "PreToolUse", fields)
			if d.Level != policy.LevelAsk || d.Message != tc.want {
				t.Fatalf("marker ask = %v, want %q", d, tc.want)
			}
			if _, stderr, code := hookOutput(d, false); code != 2 || !strings.Contains(string(stderr), tc.want) {
				t.Fatalf("the legacy protocol did not refuse the marker: exit=%d stderr=%q", code, stderr)
			}
			for _, mode := range []string{"bypassPermissions", "dontAsk"} {
				d = writePolicyCase(t, e, "Write", tc.name, mode, "PreToolUse", fields)
				if d.Level != policy.LevelBlock || !strings.HasPrefix(d.Message, tc.want+"\n") {
					t.Fatalf("Claude mode %s did not refuse the marker: %v", mode, d)
				}
			}
			d = writePolicyCase(t, e, "Write", tc.name, "auto", "PreToolUse", fields)
			if d.Level != policy.LevelAsk {
				t.Fatalf("Claude auto mode should still ask for a marker: %v", d)
			}
			writeReadNoteFixture(t, e.repoRoot, tc.name, tc.after)
			if d := writeFixtureDecision(t, e, tc.name, "\n"+tc.after); d.Level != policy.LevelAllow {
				t.Fatalf("moving an approved marker prompted again: %v", d)
			}
		})
	}
}

func TestWriteRefusalUsesCommittedConfig(t *testing.T) {
	committed := `{"comment":{"policy":"directives"},"prose":{"include":["README.md"]}}`
	e := writeFixture(t, &committed)
	writeReadNoteFixture(t, e.repoRoot, "substrate.json", `{"comment":{"policy":"intent"},"unscanned":["job.yml"],"prose":{"include":[]}}`)
	for name, after := range map[string]string{
		"job.yml":   writeTestSource + writeTestComment + "\n",
		"README.md": "The record ends with turn0search2.\n",
	} {
		if d := writeFixtureDecision(t, e, name, after); d.Level != policy.LevelBlock {
			t.Errorf("a worktree-only exemption passed for %s: %v", name, d)
		}
	}
}

func TestWriteRefusalUsesCommittedConfigForAllowTags(t *testing.T) {
	const after = writeTestSource + "# Note: custom layout\n# Note: layered defaults\n# Note: fixed order\n"
	committed := `{"comment":{"policy":"intent","allow_tags":["WHY:"]}}`
	e := writeFixture(t, &committed)
	writeReadNoteFixture(t, e.repoRoot, "substrate.json", `{"comment":{"policy":"intent","allow_tags":["WHY:","Note:"]}}`)
	writeGit(t, e.repoRoot, "add", "substrate.json")
	if d := writeFixtureDecision(t, e, "job.yml", after); d.Level != policy.LevelBlock {
		t.Fatalf("staged allow tag: got %v, want block", d)
	}
	writeGit(t, e.repoRoot, "commit", "-qm", "allow Note tags")
	if d := writeFixtureDecision(t, e, "job.yml", after); d.Level != policy.LevelAllow {
		t.Fatalf("committed allow tag: got %v, want allow", d)
	}
}

func TestWriteRefusalUsesCommittedConfigForTaskFormat(t *testing.T) {
	const after = writeTestSource + "# TODO(#42) retire the proxy\n"
	committed := `{"comment":{"policy":"intent"}}`
	e := writeFixture(t, &committed)
	writeReadNoteFixture(t, e.repoRoot, "substrate.json", `{"comment":{"policy":"intent","task_format":"^TODO\\(#[0-9]+\\)"}}`)
	writeGit(t, e.repoRoot, "add", "substrate.json")
	if d := writeFixtureDecision(t, e, "job.yml", after); d.Level != policy.LevelBlock {
		t.Fatalf("staged task format: got %v, want block", d)
	}
	writeGit(t, e.repoRoot, "commit", "-qm", "accept issue-linked tasks")
	if d := writeFixtureDecision(t, e, "job.yml", after); d.Level != policy.LevelAllow {
		t.Fatalf("committed task format: got %v, want allow", d)
	}
}

func TestWriteRefusalUnavailableCommittedConfig(t *testing.T) {
	for _, tc := range []struct {
		name      string
		committed *string
		remove    string
		want      policy.Level
		warning   bool
	}{
		{"unborn branch", nil, "", policy.LevelBlock, false},
		{"no config at HEAD", writeString(""), "", policy.LevelBlock, false},
		{"unparseable config at HEAD", writeString("{"), "", policy.LevelBlock, true},
		{"unreadable config at HEAD", writeString(writeDirectives), "substrate.json", policy.LevelAllow, false},
		{"unreadable langmap with no config", writeString(""), ".substrate/langmap.json", policy.LevelBlock, false},
		{"unreadable langmap with invalid config", writeString("{"), ".substrate/langmap.json", policy.LevelBlock, true},
		{"unreadable langmap with valid config", writeString("{}"), ".substrate/langmap.json", policy.LevelAllow, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := writeFixture(t, tc.committed)
			if tc.remove != "" {
				hash := writeGit(t, e.repoRoot, "rev-parse", "HEAD:"+tc.remove)
				if err := os.Remove(filepath.Join(e.repoRoot, ".git", "objects", hash[:2], hash[2:])); err != nil {
					t.Fatal(err)
				}
			}
			writeReadNoteFixture(t, e.repoRoot, "substrate.json", writeDirectives)
			d := writeFixtureDecision(t, e, "job.yml", writeTestSource+writeTestComment+"\n")
			if d.Level != tc.want {
				t.Fatalf("got level %v, want level %v: %v", d.Level, tc.want, d.Message)
			}
			if strings.Contains(d.Message, "committed substrate.json is invalid") != tc.warning {
				t.Fatalf("got decision %v, want committed config warning %t", d, tc.warning)
			}
		})
	}
}

func TestWriteRefusalJJBaseConfig(t *testing.T) {
	if _, err := exec.LookPath("jj"); err != nil {
		t.Skip("jj unavailable")
	}
	t.Setenv("JJ_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	for _, tc := range []struct {
		name, committed, working string
	}{
		{"parent policy wins", writeDirectives, `{}`},
		{"no config in parent", "", writeDirectives},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := writeFixture(t, &tc.committed)
			cmd := exec.Command("jj", "git", "init", "--colocate")
			cmd.Dir = e.repoRoot
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("jj git init: %v\n%s", err, out)
			}
			writeReadNoteFixture(t, e.repoRoot, "substrate.json", tc.working)
			d := writeFixtureDecision(t, e, "job.yml", writeTestSource+writeTestComment+"\n")
			if d.Level != policy.LevelBlock {
				t.Fatalf("jj edit was not refused under the effective config: %v", d)
			}
		})
	}
}

func writeString(s string) *string { return &s }

func TestWriteRefusalDecisionPrecedence(t *testing.T) {
	cfg := `{"comment":{"policy":"directives"},"protected_paths":["protected.yml"],"ask_paths":["job.yml","other.py"]}`
	e := writeFixture(t, &cfg)
	bad := writeTestSource + writeTestComment + "\n"
	if d := writeFixtureDecision(t, e, "protected.yml", bad); d.Level != policy.LevelBlock || d.Message != "blocked: protected.yml is protected by substrate.json protected_paths\n" {
		t.Fatalf("content check overrode a hard path block: %v", d)
	}
	if d := writeFixtureDecision(t, e, "job.yml", bad+"\n"+writeTestMarker+"\n"); d.Level != policy.LevelBlock || !strings.Contains(d.Message, "authored-comment") || strings.Contains(d.Message, "Approve") {
		t.Fatalf("an ask overrode the content block: %v", d)
	}
	if d := writeFixtureDecision(t, e, "job.yml", writeTestSource+writeTestMarker+"\n"); d.Level != policy.LevelAsk || !strings.Contains(d.Message, "ask_paths") || !strings.Contains(d.Message, "Approve the new gate:allow-comment") {
		t.Fatalf("concurrent path and marker asks were not combined: %v", d)
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(git, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	python := "value = 1\n" + writeTestComment + "\n"
	if d := writeFixtureDecision(t, e, "job.py", python); d.Level != policy.LevelWarn || !strings.Contains(d.Message, "ast-grep is unavailable") {
		t.Fatalf("missing ast-grep did not warn and allow the AST edit: %v", d)
	}
	if d := writeFixtureDecision(t, e, "other.py", python); d.Level != policy.LevelAsk || strings.Contains(d.Message, "ast-grep") {
		t.Fatalf("the missing-ast-grep warning overrode the path approval: %v", d)
	}
	if d := writeFixtureDecision(t, e, "job.yml", bad); d.Level != policy.LevelBlock {
		t.Fatalf("missing ast-grep disabled a line-mode refusal: %v", d)
	}
}

func TestWriteRefusalUncertainAllows(t *testing.T) {
	e := writeFixture(t, writeString(writeDirectives))
	writeReadNoteFixture(t, e.repoRoot, "job.yml", "state: steady\r\n")
	if d := writeFixtureDecision(t, e, "job.yml", writeTestSource+writeTestComment+"\n"); d.Level != policy.LevelAllow {
		t.Fatalf("a CRLF base blocked a write: %v", d)
	}
	if _, err := exec.LookPath("ast-grep"); err != nil {
		t.Skip("ast-grep unavailable")
	}
	python := "values = [1]\n" + writeTestComment + "\n"
	if d := writeFixtureDecision(t, e, "job.py", python); d.Level != policy.LevelBlock {
		t.Fatalf("fixture was not refused on a parseable base: %v", d)
	}
	writeReadNoteFixture(t, e.repoRoot, "job.py", "values = [1,\n")
	if d := writeFixtureDecision(t, e, "job.py", python); d.Level != policy.LevelAllow {
		t.Fatalf("a malformed AST base blocked a write: %v", d)
	}
	writeReadNoteFixture(t, e.repoRoot, ".substrate/langmap.json", `{".sh":{"mode":"ast","ast_lang":"bash","markers":["#"]}}`)
	const name = "job.sh"
	for _, heredoc := range []string{"cat <<EOF\nx\nEOF\n", "cat <<EOF>out\nx\nEOF\n", "cat <<E\"OF\"\nx\nEOF\n", "cat <<END\nENDPOINT=x\nEND\n"} {
		open := heredoc + "if true; then\n  echo a\n"
		complete := open + "fi\n"
		writeReadNoteFixture(t, e.repoRoot, name, complete)
		if d := writeFixtureDecision(t, e, name, complete+writeTestComment+"\n"); d.Level != policy.LevelBlock {
			t.Errorf("%q hid a new comment from the hook: %v", heredoc, d)
		}
		if d := writeFixtureDecision(t, e, name, open+writeTestComment+"\n"); d.Level != policy.LevelAllow {
			t.Errorf("%q without fi was judged as exact: %v", heredoc, d)
		}
		writeReadNoteFixture(t, e.repoRoot, name, open)
		if d := writeFixtureDecision(t, e, name, complete+writeTestComment+"\n"); d.Level != policy.LevelAllow {
			t.Errorf("a base with %q and no fi was judged as exact: %v", heredoc, d)
		}
	}
}

func TestWriteRefusalPairsTSXRevisions(t *testing.T) {
	if _, err := exec.LookPath("ast-grep"); err != nil {
		t.Skip("ast-grep unavailable")
	}
	e := writeFixture(t, nil)
	writeReadNoteFixture(t, e.repoRoot, ".substrate/langmap.json", `{".tsx":{"mode":"ast","ast_lang":"tsx","markers":["//"]}}`)
	writeReadNoteFixture(t, e.repoRoot, "substrate.json", writeDirectives)
	const name = "component.tsx"
	const base = "export const node = <span>á</span>;\n" + "//" + " The previous label stays.\n"
	const added = "//" + " The new label is visible.\n"
	writeReadNoteFixture(t, e.repoRoot, name, base)
	if d := writeFixtureDecision(t, e, name, "\n"+base); d.Level != policy.LevelAllow {
		t.Fatalf("moving an authored comment was not grandfathered: %v", d)
	}
	d := writeFixtureDecision(t, e, name, "\n"+base+added)
	if d.Level != policy.LevelBlock || !strings.Contains(d.Message, name+":4: authored-comment: "+added) ||
		strings.Contains(d.Message, "The previous label stays.") {
		t.Fatalf("expected only the newly authored TSX comment at its logical path: %v", d)
	}
}

func TestWriteRefusalChecksJSONPatchRenameDestination(t *testing.T) {
	e := writeFixture(t, writeString(writeDirectives))
	writeReadNoteFixture(t, e.repoRoot, "source.txt", writeTestSource)
	d := writePolicyCase(t, e, "edit", "source.txt", "", "PreToolUse", map[string]any{
		"edits": []map[string]any{{"op": "update", "rename": "job.yml", "diff": "@@\n state: steady\n+" + writeTestComment}},
	})
	if d.Level != policy.LevelBlock || !strings.Contains(d.Message, "job.yml:2: authored-comment:") {
		t.Fatalf("JSON patch wrote a finding at its move destination: %v", d)
	}
}

func TestWriteHookAllowsOnlyPlainWritesOutside(t *testing.T) {
	e := writeFixture(t, writeString(writeDirectives))
	away := t.TempDir()
	outside, inside := filepath.Join(away, "kept.yml"), filepath.Join(e.repoRoot, "kept.yml")
	for _, dir := range []string{away, filepath.Join(away, "folder"), e.repoRoot} {
		writeReadNoteFixture(t, dir, "kept.yml", writeTestSource)
	}
	if err := os.Symlink(filepath.Join(away, "folder"), filepath.Join(e.repoRoot, "link")); err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(e.repoRoot, outside)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", away)
	text := writeTestSource + writeTestComment + "\n"
	for _, c := range []struct {
		tool, name string
		fields     map[string]any
		want       policy.Level
	}{
		{"Write", outside, map[string]any{"content": text}, policy.LevelAllow},
		{"Edit", outside, map[string]any{"old_string": "steady", "new_string": "ready"}, policy.LevelAllow},
		{"write", outside, map[string]any{"content": text}, policy.LevelAllow},
		{"Write", e.repoRoot + "/link/../kept.yml", map[string]any{"content": text}, policy.LevelBlock},
		{"Write", relative, map[string]any{"content": text}, policy.LevelBlock},
		{"Write", "~/kept.yml", map[string]any{"content": text}, policy.LevelBlock},
		{"Write", "@" + outside, map[string]any{"content": text}, policy.LevelBlock},
		{"Write", "file://" + outside, map[string]any{"content": text}, policy.LevelBlock},
		{"Write", outside + "\n", map[string]any{"content": text}, policy.LevelBlock},
		{"Write", outside, map[string]any{"content": text, "path": inside}, policy.LevelBlock},
		{"NotebookEdit", outside, map[string]any{"new_source": "1", "notebook_path": inside}, policy.LevelBlock},
		{"edit", outside, map[string]any{"edits": []map[string]any{{"op": "update", "rename": inside + ".new"}}}, policy.LevelBlock},
		{"edit", inside, map[string]any{"edits": []map[string]any{{"op": "update", "rename": outside + ".new"}}}, policy.LevelBlock},
	} {
		d := writePolicyCase(t, e, c.tool, c.name, "default", "PreToolUse", c.fields)
		if d.Level != c.want || c.want == policy.LevelBlock && !strings.Contains(d.Message, "change it with the write tool") {
			t.Errorf("%s %q %v: got %v, want level %v", c.tool, c.name, c.fields, d, c.want)
		}
	}
}

func TestWriteRefusalSkipIgnoredOnlyWhenUntracked(t *testing.T) {
	e := writeFixture(t, writeString(writeDirectives))
	writeReadNoteFixture(t, e.repoRoot, ".gitignore", "scratch/\n")
	writeReadNoteFixture(t, e.repoRoot, "scratch/retained.yml", writeTestSource)
	writeGit(t, e.repoRoot, "add", "-f", "scratch/retained.yml")
	after := writeTestSource + writeTestComment + "\n"
	for name, want := range map[string]policy.Level{
		"scratch/new.yml": policy.LevelAllow, "scratch/retained.yml": policy.LevelBlock, "regular.yml": policy.LevelBlock,
	} {
		if d := writeFixtureDecision(t, e, name, after); d.Level != want {
			t.Errorf("write to %s: got %v, want level %v", name, d, want)
		}
	}
}

func TestWriteRefusalUsesPhysicalTarget(t *testing.T) {
	cfg := `{"comment":{"policy":"directives"},"unscanned":["unscanned/**"]}`
	e := writeFixture(t, &cfg)
	writeReadNoteFixture(t, e.repoRoot, "unscanned/kept.yml", writeTestSource)
	if err := os.Symlink("unscanned", filepath.Join(e.repoRoot, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alias/kept.yml", "alias/missing/new.yml"} {
		if d := writeFixtureDecision(t, e, name, writeTestSource+writeTestComment+"\n"); d.Level != policy.LevelAllow {
			t.Errorf("unscanned file via symlinked directory %s was refused: %v", name, d)
		}
	}
	if err := os.Symlink(".", filepath.Join(e.repoRoot, "physical")); err != nil {
		t.Fatal(err)
	}
	if d := writeFixtureDecision(t, e, "physical/kept.yml", writeTestSource+writeTestComment+"\n"); d.Level != policy.LevelBlock || !strings.Contains(d.Message, "\nkept.yml:2:") {
		t.Errorf("a write through a symlinked directory lost the real finding path: %v", d)
	}
}

func TestWriteRefusalInvalidPolicyCanBeRepaired(t *testing.T) {
	e := writeFixture(t, writeString(writeDirectives))
	writeReadNoteFixture(t, e.repoRoot, "substrate.json", `{"comment":{"policy":"intnet"}}`)
	if d := writeFixtureDecision(t, e, "substrate.json", writeDirectives); d.Level != policy.LevelAsk || !strings.Contains(d.Message, "holds this repo's Substrate policy") {
		t.Errorf("a repair must retain the governance ask: %v", d)
	}
	if d := writeFixtureDecision(t, e, "data.json", "{}\n"); d.Level != policy.LevelAllow {
		t.Errorf("an exempt JSON file was refused: %v", d)
	}
	if d := writeFixtureDecision(t, e, "job.yml", writeTestSource+writeTestComment+"\n"); d.Level != policy.LevelBlock || !strings.Contains(d.Message, "invalid comment or prose policy") {
		t.Errorf("an invalid policy no longer blocks a source edit: %v", d)
	}
}

func TestWriteRefusalClaudeUncertainDeletion(t *testing.T) {
	e := writeFixture(t, writeString(writeDirectives))
	writeReadNoteFixture(t, e.repoRoot, "job.yml", writeTestSource+"second: steady\n")
	deletion := map[string]any{"old_string": "second: steady", "new_string": ""}
	change := map[string]any{"old_string": "state: steady", "new_string": "state: steady\n" + writeTestComment}
	if d := writePolicyCase(t, e, "MultiEdit", "job.yml", "default", "PreToolUse", map[string]any{"edits": []map[string]any{deletion, change}}); d.Level != policy.LevelAllow {
		t.Errorf("an uncertain MultiEdit was judged as exact: %v", d)
	}
	change["new_string"] = "state: steady\n" + writeTestMarker
	if d := writePolicyCase(t, e, "MultiEdit", "job.yml", "default", "PreToolUse", map[string]any{"edits": []map[string]any{deletion, change}}); d.Level != policy.LevelAsk || !strings.Contains(d.Message, "gate:allow-comment") {
		t.Errorf("an uncertain MultiEdit lost the marker ask: %v", d)
	}
}

func TestWriteRefusalJJUsesFirstParentOfMerge(t *testing.T) {
	if _, err := exec.LookPath("jj"); err != nil {
		t.Skip("jj unavailable")
	}
	e := writeFixture(t, writeString("{}"))
	t.Setenv("JJ_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("jj", args...)
		cmd.Dir = e.repoRoot
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("jj %v: %v\n%s", args, err, out)
		}
	}
	run("git", "init", "--colocate")
	run("bookmark", "create", "shared-base", "-r", "@-")
	writeReadNoteFixture(t, e.repoRoot, "substrate.json", writeDirectives)
	run("bookmark", "create", "refusing-parent", "-r", "@")
	run("new", "shared-base")
	writeReadNoteFixture(t, e.repoRoot, "unrelated", "second parent\n")
	run("bookmark", "create", "other-parent", "-r", "@")
	run("new", "refusing-parent", "other-parent")
	writeReadNoteFixture(t, e.repoRoot, "substrate.json", "{}")
	after := writeTestSource + writeTestComment + "\n"
	if d := writeFixtureDecision(t, e, "job.yml", after); d.Level != policy.LevelBlock || !strings.Contains(d.Message, "authored-comment") {
		t.Fatalf("the first parent of the jj merge did not govern the write: %v", d)
	}
	run("new", "other-parent", "refusing-parent")
	writeReadNoteFixture(t, e.repoRoot, "substrate.json", "{}")
	if d := writeFixtureDecision(t, e, "job.yml", after); d.Level != policy.LevelAllow {
		t.Fatalf("a policy from the second parent governed the write: %v", d)
	}
}
