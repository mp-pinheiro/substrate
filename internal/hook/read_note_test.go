package hook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readNoteFixture(t *testing.T, version, baseline string) env {
	t.Helper()
	root := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	writeReadNoteFixture(t, root, ".substrate/VERSION", version+"\n")
	writeReadNoteFixture(t, root, ".substrate/langmap.json", `{".go":{"mode":"ast","ast_lang":"go","markers":["//"],"block":[["/*","*/"]]}}`)
	writeReadNoteFixture(t, root, "src/debt.go", "package debt\n\n"+
		"var state = \"steady\" // Set the state.\n"+
		"var timeout = 3 // Set the timeout.\n")
	writeReadNoteFixture(t, root, "src/second.go", "package debt\n")
	writeReadNoteFixture(t, root, "src/clean.go", "package debt\n")
	writeReadNoteFixture(t, root, "substrate-baseline.json", baseline)
	return env{repoRoot: root, substrateDir: filepath.Join(root, ".substrate")}
}

func writeReadNoteFixture(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readNotePayload(session, cwd, name, path string) hookPayload {
	data := []byte(fmt.Sprintf(`{"session_id":%q,"cwd":%q,"tool_input":{%q:%q}}`, session, cwd, name, path))
	val, malformed := decodePayload(data)
	return hookPayload{data: data, value: val, malformed: malformed}
}

func readNoteContext(t *testing.T, output []byte) string {
	t.Helper()
	if len(output) == 0 {
		return ""
	}
	if output[len(output)-1] != '\n' || bytes.Count(output, []byte{'\n'}) != 1 {
		t.Fatalf("expected one JSON output line, got %q", output)
	}
	var result struct {
		Specific struct {
			Event   string `json:"hookEventName"`
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(output, &result); err != nil {
		t.Fatal(err)
	}
	if result.Specific.Event != "PostToolUse" || result.Specific.Context == "" {
		t.Fatalf("unexpected read hook output %s", output)
	}
	return result.Specific.Context
}

func TestReadNoteText(t *testing.T) {
	e := readNoteFixture(t, "1.0.0", `{"metrics":{"comments:src/debt.go":"2","prose:src/debt.go":3,"comments:src/guide.md":7,"prose:src/guide.md":1}}`)
	writeReadNoteFixture(t, e.repoRoot, "substrate.json", `{"prose":{"include":["src/guide.md"]}}`)
	writeReadNoteFixture(t, e.repoRoot, "src/guide.md", "The retry window is one minute.\n")
	ctx := context.Background()
	cwd := filepath.Join(e.repoRoot, "src")
	intent := `Substrate: this file has 2 grandfathered comment finding(s) recorded as debt in substrate-baseline.json. They are not this repository's comment style, and new or edited comments that match a comment rule are refused. A comment here states a reason, invariant, unit or external constraint the code cannot show, such as "// The API drops the first request after a deploy, so retry once (#412)."`
	prose := `Substrate: this document has 1 grandfathered prose finding(s) recorded as debt in substrate-baseline.json. They are not this repository's writing style, and new or edited sentences that match a blocking prose rule are refused.`
	p := readNotePayload("session", cwd, "path", "debt.go:raw:10-20,-3")
	if got := readNoteContext(t, readNote(ctx, e, p)); got != intent {
		t.Fatalf("intent note = %q, want %q", got, intent)
	}
	p = readNotePayload("session", cwd, "file_path", filepath.Join(cwd, "guide.md"))
	if got := readNoteContext(t, readNote(ctx, e, p)); got != prose {
		t.Fatalf("prose note = %q, want %q", got, prose)
	}

	writeReadNoteFixture(t, e.repoRoot, "substrate.json", `{"comment":{"policy":"directives"}}`)
	directives := `Substrate: this file has 2 grandfathered comment(s) recorded as debt in substrate-baseline.json. They are not this repository's comment style. This repository allows no authored comments except machine directives, so put the fact in names or structure; new or edited comments are refused.`
	p = readNotePayload("session", cwd, "file_path", "debt.go")
	if got := readNoteContext(t, readNote(ctx, e, p)); got != directives {
		t.Fatalf("directives note = %q, want %q", got, directives)
	}
	p = readNotePayload("no-prose-claim", cwd, "file_path", "guide.md")
	if got := readNoteContext(t, readNote(ctx, e, p)); got != "" {
		t.Fatalf("unclaimed prose received a note: %q", got)
	}
	writeReadNoteFixture(t, e.repoRoot, ".substrate/langmap.json", `{".go":{"mode":"exempt"}}`)
	p = readNotePayload("exempt-language", cwd, "file_path", "debt.go")
	if got := readNoteContext(t, readNote(ctx, e, p)); got != "" {
		t.Fatalf("an exempt language received a note: %q", got)
	}
}

func TestReadNoteSilent(t *testing.T) {
	const debt = `{"metrics":{"comments:src/debt.go":2}}`
	for _, tt := range []struct {
		name, version, path, baseline, config string
	}{
		{"legacy kit", "0.4.7", "debt.go", debt, ""},
		{"clean file", "1.0.0", "clean.go", debt, ""},
		{"missing file", "1.0.0", "absent.go", `{"metrics":{"comments:src/absent.go":2}}`, ""},
		{"directory", "1.0.0", ".", `{"metrics":{"comments:src":2}}`, ""},
		{"invalid baseline JSON", "1.0.0", "debt.go", `{"metrics":`, ""},
		{"invalid allowance", "1.0.0", "debt.go", `{"metrics":{"comments:src/debt.go":1.5,"prose:src/debt.go":2}}`, ""},
		{"invalid policy", "1.0.0", "debt.go", debt, `{"comment":{"policy":"unknown"}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := readNoteFixture(t, tt.version, tt.baseline)
			if tt.config != "" {
				writeReadNoteFixture(t, e.repoRoot, "substrate.json", tt.config)
			}
			p := readNotePayload("session", filepath.Join(e.repoRoot, "src"), "path", tt.path)
			if got := readNote(context.Background(), e, p); len(got) != 0 {
				t.Fatalf("expected silence, got %q", got)
			}
		})
	}
}

func TestReadNotePreservesCommittedScriptClaim(t *testing.T) {
	e := readNoteFixture(t, "1.0.0", `{"metrics":{"comments:tool":1}}`)
	writeReadNoteFixture(t, e.repoRoot, "substrate.json", `{}`)
	writeReadNoteFixture(t, e.repoRoot, ".substrate/langmap.json",
		`{"__shebang__":[{"match":["bash"],"entry":{"mode":"line","markers":["#"]}}]}`)
	writeReadNoteFixture(t, e.repoRoot, "tool", "#!/usr/bin/env bash\n"+"# Keep the previous payload until the next run.\n")
	writeGit(t, e.repoRoot, "add", ".")
	writeGit(t, e.repoRoot, "commit", "-qm", "chore: seed scanned tool")
	writeReadNoteFixture(t, e.repoRoot, "tool", "#"+" Keep the previous payload until the next run.\n")
	p := readNotePayload("session", e.repoRoot, "file_path", "tool")
	if got := readNoteContext(t, readNote(context.Background(), e, p)); !strings.Contains(got, "1 grandfathered comment finding(s)") {
		t.Fatalf("dropping the working shebang hid committed debt: %q", got)
	}
}

func TestReadNoteRejectsOutsideTarget(t *testing.T) {
	e := readNoteFixture(t, "1.0.0", `{"metrics":{"comments:../outside.go":2,"comments:alias.go":2}}`)
	outside := filepath.Join(filepath.Dir(e.repoRoot), "outside.go")
	writeReadNoteFixture(t, filepath.Dir(outside), filepath.Base(outside), "package outside\n")
	if err := os.Symlink(outside, filepath.Join(e.repoRoot, "alias.go")); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{outside, "alias.go"} {
		p := readNotePayload("session", e.repoRoot, "file_path", target)
		if got := readNote(context.Background(), e, p); len(got) != 0 {
			t.Fatalf("outside target %q got %s", target, got)
		}
	}
}

func TestReadNoteKeepsLiteralColonFilename(t *testing.T) {
	e := readNoteFixture(t, "1.0.0", `{"metrics":{"comments:src/debt.go":2,"comments:src/debt.go:10-20":4}}`)
	writeReadNoteFixture(t, e.repoRoot, ".substrate/langmap.json",
		`{".go":{"mode":"line","markers":["//"]},".go:10-20":{"mode":"line","markers":["//"]}}`)
	writeReadNoteFixture(t, e.repoRoot, "src/debt.go:10-20", "package literal\n")
	p := readNotePayload("session", e.repoRoot, "path", "src/debt.go:10-20")
	if got := readNoteContext(t, readNote(context.Background(), e, p)); !strings.Contains(got, "4 grandfathered comment finding(s)") {
		t.Fatalf("literal filename got %q", got)
	}
}

func TestReadNoteDedupe(t *testing.T) {
	e := readNoteFixture(t, "1.0.0", `{"metrics":{"comments:src/debt.go":2,"comments:src/second.go":2}}`)
	ctx := context.Background()
	p := readNotePayload("session", e.repoRoot, "path", "src/debt.go:10-20")
	if got := readNote(ctx, e, p); len(got) == 0 {
		t.Fatal("missing first read note")
	}
	for _, payload := range []hookPayload{
		readNotePayload("session", e.repoRoot, "file_path", filepath.Join(e.repoRoot, "src", "debt.go")),
		readNotePayload("session", e.repoRoot, "path", "src/debt.go:-5"),
	} {
		if got := readNote(ctx, e, payload); len(got) != 0 {
			t.Fatalf("already seen file got %q", got)
		}
	}
	for _, payload := range []hookPayload{
		readNotePayload("other-session", e.repoRoot, "path", "src/debt.go"),
		readNotePayload("session", e.repoRoot, "path", "src/second.go"),
	} {
		if got := readNote(ctx, e, payload); len(got) == 0 {
			t.Fatal("missing note for a different session or path")
		}
	}
	writeReadNoteFixture(t, e.repoRoot, "substrate-baseline.json", `{"metrics":{"comments:src/debt.go":2,"comments:src/second.go":1}}`)
	if got := readNote(ctx, e, p); len(got) != 0 {
		t.Fatalf("another file's changed allowance repeated the note: %s", got)
	}
	writeReadNoteFixture(t, e.repoRoot, "substrate-baseline.json", `{"metrics":{"comments:src/debt.go":1,"comments:src/second.go":1}}`)
	if got := readNoteContext(t, readNote(ctx, e, p)); !strings.Contains(got, "1 grandfathered comment finding(s)") {
		t.Fatalf("updated allowance got note %q", got)
	}
}

func TestReadNoteDedupePerClaudeSubagent(t *testing.T) {
	e := readNoteFixture(t, "1.0.0", `{"metrics":{"comments:src/debt.go":2}}`)
	ctx := context.Background()
	for _, agent := range []string{"", "agent-one", "agent-two"} {
		data := []byte(fmt.Sprintf(`{"session_id":"shared-session","agent_id":%q,"cwd":%q,"tool_input":{"file_path":"src/debt.go"}}`, agent, e.repoRoot))
		value, malformed := decodePayload(data)
		payload := hookPayload{data: data, value: value, malformed: malformed}
		if got := readNoteContext(t, readNote(ctx, e, payload)); !strings.Contains(got, "2 grandfathered comment finding(s)") {
			t.Errorf("agent %q did not see its first read note: %q", agent, got)
		}
		if got := readNote(ctx, e, payload); len(got) != 0 {
			t.Errorf("agent %q got a repeated note: %s", agent, got)
		}
	}
}

func TestReadNoteDedupeParallel(t *testing.T) {
	e := readNoteFixture(t, "1.0.0", `{"metrics":{"comments:src/debt.go":2}}`)
	p := readNotePayload("session", e.repoRoot, "path", "src/debt.go")
	ctx := context.Background()
	const calls = 6
	results := make(chan []byte, calls)
	for range calls {
		go func() { results <- readNote(ctx, e, p) }()
	}
	notes := 0
	for range calls {
		if len(<-results) != 0 {
			notes++
		}
	}
	if notes != 1 {
		t.Fatalf("parallel reads emitted %d notes, want 1", notes)
	}
}

func TestReadNotePrunesExpiredEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "read-notes.json")
	now := time.Unix(1_800_000_000, 0)
	if !rememberReadNote(path, "expired", now.Add(-7*24*time.Hour-time.Second)) ||
		!rememberReadNote(path, "valid", now.Add(-7*24*time.Hour)) {
		t.Fatal("could not record initial reads")
	}
	if rememberReadNote(path, "valid", now) {
		t.Fatal("a note exactly seven days old repeated")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var entries map[string]int64
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatal(err)
	}
	if _, ok := entries["expired"]; ok {
		t.Fatal("expired read not pruned")
	}
	if !rememberReadNote(path, "valid", now.Add(time.Second)) {
		t.Fatal("expired read did not rearm")
	}
}
