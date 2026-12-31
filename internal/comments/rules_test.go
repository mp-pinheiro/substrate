package comments

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

func scanCommentFixture(t *testing.T, scanner *Scanner, lm *config.LangMap, name, source string) FileScan {
	t.Helper()
	result, err := scanner.Scan(context.Background(), lm, name, []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func byRule(scan FileScan, rule string) []Finding {
	var result []Finding
	for _, f := range scan.Findings {
		if f.Rule == rule {
			result = append(result, f)
		}
	}
	return result
}

func TestScanReportsMalformedAST(t *testing.T) {
	for _, p := range []struct{ profile, name, broken, fixed string }{
		{"python", "sample.py", "# Now record the values\n" + "value = [1,\n", "# Now record the values\n" + "value = [1]\n"},
		{"typescript", "sample.ts", "function broken() {\n  " + "// Now record the values\n  const value = 1;\n", "function fixed() {\n  " + "// Now record the values\n  const value = 1;\n}\n"},
	} {
		t.Run(p.profile, func(t *testing.T) {
			scanner, lm, _ := profileScanner(t, p.profile)
			malformed := scanCommentFixture(t, scanner, lm, p.name, p.broken)
			if !malformed.Malformed {
				t.Fatalf("syntax recovery was not detected for %q", p.broken)
			}
			if len(malformed.Spans) != 1 || len(malformed.Findings) != 1 || malformed.Findings[0].Rule != "narration" {
				t.Errorf("syntax affected findings or spans: %+v", malformed)
			}
			for _, valid := range []string{p.fixed, ""} {
				if got := scanCommentFixture(t, scanner, lm, p.name, valid); got.Malformed {
					t.Errorf("valid content marked malformed: %q", valid)
				}
			}
		})
	}
}

func TestIgnoreCommentsHideNoSyntaxErrors(t *testing.T) {
	for _, tc := range []struct{ profile, name, source string }{
		{"python", "sample.py", "a = 1  # " + ignoreDirective + "\nb = [1,\n"},
		{"python", "sample.py", "a = 1\n# " + ignoreDirective + "\nb = [1,\n"},
		{"shell", "sample.sh", "a=1 # " + ignoreDirective + "\nb() { )\n"},
		{"typescript", "sample.ts", "const a = 1; // " + ignoreDirective + "\nconst = {;\n"},
	} {
		t.Run(tc.profile, func(t *testing.T) {
			scanner, lm, _ := profileScanner(t, tc.profile)
			if got := scanCommentFixture(t, scanner, lm, tc.name, tc.source); !got.Malformed {
				t.Errorf("%q was reported as valid", tc.source)
			}
		})
	}
}

func TestSyntaxRuleReportsAFileOnce(t *testing.T) {
	scanner, _, _ := profileScanner(t, "typescript")
	for lang, broken := range map[string]string{
		"bash":       "a() { )\n}}\nb ) (\n",
		"javascript": strings.Repeat("a=1;)(;b=2;", 50),
		"typescript": strings.Repeat("a=1;)(;b=2;", 50),
		"tsx":        strings.Repeat("a=1;)(;b=2;", 50),
		"go":         "package a\nfunc ) {\n)(\nvar = ]\n",
		"python":     "a = )\nb = (]\n",
		"c":          "int a = );\nint b = ];\n",
		"cpp":        "int a = );\nint b = ];\n",
		"lua":        "local = )\nend )\nx = ]\n",
		"yaml":       "a: [1\nb: }\n",
	} {
		t.Run(lang, func(t *testing.T) {
			ext, _, _ := strings.Cut(astExtensions(lang), " ")
			path := filepath.Join(t.TempDir(), "broken"+ext)
			if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
				t.Fatal(err)
			}
			rule := "id: c\nlanguage: " + lang + "\nrule: {kind: comment}" + syntaxRule(lang)
			res, err := xshell.Run(context.Background(), scanner.sgArgs[0], append(scanner.sgArgs[1:], "scan", "--inline-rules", rule, "--json=compact", path)...)
			if err := xshell.Check(res, err); err != nil {
				t.Fatal(err)
			}
			var matches []sgMatch
			if err := json.Unmarshal(res.Stdout, &matches); err != nil {
				t.Fatal(err)
			}
			if len(matches) != 1 || matches[0].Rule != syntaxRuleID {
				t.Fatalf("ast-grep printed %d matches, want one syntax match", len(matches))
			}
		})
	}
}

func TestDecodeMatchesKeepsOneSyntaxMatchPerFile(t *testing.T) {
	matches, err := decodeMatches(strings.NewReader(`[{"file":"a","ruleId":"syntax","text":"("},{"file":"a","ruleId":"c","text":"note"},` +
		`{"file":"a","ruleId":"syntax","text":")"},{"file":"b","ruleId":"syntax"},{"file":"a","ruleId":"c","text":"note"}]` + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, match := range matches {
		got = append(got, match.File+" "+match.Rule+" "+match.Text)
	}
	if want := []string{"a syntax ", "a c note", "b syntax ", "a c note"}; !slices.Equal(got, want) {
		t.Fatalf("matches = %q, want %q", got, want)
	}
}

func TestDecodeMatchesRefusesABrokenDetector(t *testing.T) {
	for _, output := range []string{"", "\n", "[", `[{"file":"a"}`, `[{"file":"a"},`, `[{"file":"a"},]`, `[{"file":"a"`, "{}", "null", `"[]"`, "[1]", "[]]", "[][]", "[] error"} {
		if matches, err := decodeMatches(strings.NewReader(output)); err == nil {
			t.Errorf("%q was accepted as %d matches", output, len(matches))
		}
	}
	if matches, err := decodeMatches(strings.NewReader("[]\n")); err != nil || len(matches) != 0 {
		t.Errorf("an empty list was refused: %v", err)
	}
}

func TestScanDoesNotParseLineMode(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "base")
	got := scanCommentFixture(t, scanner, lm, "sample.yml", "value: [1\n")
	if got.Malformed {
		t.Errorf("line-mode content marked malformed: %+v", got)
	}
}

func TestAdvisoryInlineRulePairs(t *testing.T) {
	profiles := []struct {
		profile, ext, marker, indent, head, statement, tail, disabled string
	}{
		{"go", ".go", "//", "\t", "package sample\nfunc fixture() {\n\tcount := 0\n", "count++", "}\n", "store(count);\nif count > 0 {"},
		{"python", ".py", "#", "    ", "def fixture():\n    count = 0\n", "count += 1", "", "store(count)\nif count > 0:"},
		{"typescript", ".ts", "//", "  ", "function fixture() {\n  let count = 0;\n", "count++;", "}\n", "store(count);\nif (count > 0) {"},
		{"shell", ".sh", "#", "  ", "fixture() {\n  local count=0\n", "((count++))", "}\n", "count=0\nif [ \"$count\" -gt 0 ]; then"},
	}
	for _, p := range profiles {
		t.Run(p.profile, func(t *testing.T) {
			scanner, lm, _ := profileScanner(t, p.profile)
			fixtures := []struct{ rule, bad, good string }{
				{"restates-template", "Increments the count.", "The count includes records that fail validation."},
				{"change-note", "Added the new counter.", "The operation is charged once per request."},
				{"chat-residue", "Certainly! Here is the update you requested.", "Quota starts over when the tenant changes."},
				{"commented-out-code", p.disabled, "The adapter reports retries separately.\nThe quota therefore counts attempts."},
				{"emoji", "Attempts include retries \U0001f680", "Attempts include retries."},
			}
			writeFixture := func(positive bool) (string, []int) {
				var b strings.Builder
				b.WriteString(p.head)
				n := strings.Count(p.head, "\n") + 1
				var expected []int
				for _, f := range fixtures {
					body := f.good
					if positive {
						body = f.bad
						expected = append(expected, n)
					}
					for _, line := range strings.Split(body, "\n") {
						b.WriteString(p.indent + p.marker + " " + line + "\n")
						n++
					}
					b.WriteString(p.indent + p.statement + "\n")
					n++
				}
				b.WriteString(p.tail)
				return b.String(), expected
			}
			bad, lines := writeFixture(true)
			result := scanCommentFixture(t, scanner, lm, "sample"+p.ext, bad)
			if len(result.Findings) != len(fixtures) {
				t.Fatalf("findings: %v", result.Findings)
			}
			for i, f := range fixtures {
				got := result.Findings[i]
				if got.Rule != f.rule || got.Line != lines[i] || got.Mode != config.ModeAdvisory {
					t.Errorf("got %v with mode %v, want %s on line %d (advisory)", got, got.Mode, f.rule, lines[i])
				}
			}
			if !strings.HasPrefix(result.Findings[2].Text, "[answer-preamble] ") {
				t.Errorf("preamble not marked in %v", result.Findings[2])
			}
			good, _ := writeFixture(false)
			if clean := scanCommentFixture(t, scanner, lm, "sample"+p.ext, good); len(clean.Findings) != 0 {
				t.Fatalf("useful comments flagged: %v", clean.Findings)
			}
		})
	}
}

func TestTemplateOperationAndOperand(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "typescript")
	for _, c := range []struct {
		comment, statement string
		want               bool
	}{
		{"Increases the failed attempts.", "failedAttempt2 += 1;", true},
		{"Decremented the retry total.", "--retry_total;", true},
		{"Decreasing the retry total.", "retry_total -= 1;", true},
		{"Initialises the HTTP server.", "let HTTPServer;", true},
		{"Has initialized the user.", "const user = find();", true},
		{"Declared a count.", "let count;", true},
		{"Assigns the data.", "let { data } = source;", true},
		{"Returns the user data.", "return (\n  userData\n);", true},
		{"Returns the user ID.", "return {userId};", true},
		{"Calls refresh cache.", "await refreshCache();", true},
		{"Invoked refresh cache.", "const result = refreshCache();", true},
		{"Imports the parser.", "import { parser } from './x';", true},
		{"Appends the values.", "values.push(item);", true},
		{"Adds an item.", "items.add(item);", true},
		{"Appended the values.", "values += item;", true},
		{"Increments failed attempts.", "failedAttempt2 += 12;", false},
		{"Increments failed attempts.", "failedAttempt2 += 1 + extra;", false},
		{"Increments total retries.", "retry_count++;", false},
		{"Increments attempts after a timeout.", "attempts++;", false},
		{"Set the count.", "count === 1;", false},
		{"Returns the user.", "return 'user';", false},
		{"Returns x.", "return 0x1;", false},
		{"Returns false.", "return false;", false},
		{"Calls save record.", "function saveRecord() {}", false},
		{"Calls save record.", "cache = saveRecord; saveRecord();", false},
		{"Increments attempts.", "}\nattempts++;", false},
	} {
		t.Run(c.comment+c.statement, func(t *testing.T) {
			source := "function task() {\n" + "// " + c.comment + "\n" + c.statement + "\n}\n"
			result := scanCommentFixture(t, scanner, lm, "sample.ts", source)
			if got := len(byRule(result, "restates-template")) != 0; got != c.want {
				t.Errorf("got %v, want template finding %v", result.Findings, c.want)
			}
		})
	}
}

func TestChangeNoteContextAndChatFamilies(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "shell")
	for _, c := range []struct {
		rule, text string
		want       bool
	}{
		{"change-note", "Updates the parser.", true},
		{"change-note", "Now uses a different transport.", true},
		{"change-note", "Previously used the first transport.", true},
		{"change-note", "No longer retries.", true},
		{"change-note", "New: the transport is configurable.", true},
		{"change-note", "(new) no retry limit.", true},
		{"change-note", "Fixed the transport in v2.", false},
		{"change-note", "Reverted in 1.2.3.", false},
		{"change-note", "Renamed the flag (#42).", false},
		{"change-note", "Removed the flag on 2026-01-31.", false},
		{"change-note", "Replaced the deprecated flag.", false},
		{"change-note", "Changed since 1.", false},
		{"change-note", "Switched according to https://example.com/issue.", false},
		{"chat-residue", "As requested, the limit is configurable.", true},
		{"chat-residue", "The reviewer pointed out the race.", true},
		{"chat-residue", "I fixed the cache invalidation.", true},
		{"chat-residue", "You're absolutely right about the cache.", true},
		{"chat-residue", "As of my last training update, it expires.", true},
		{"chat-residue", "Espero que isso ajude.", true},
		{"chat-residue", "Claro! Aqui está o ajuste.", true},
		{"chat-residue", "The user record expires after a deploy.", false},
		{"chat-residue", "The reviewer role can delete stale drafts.", false},
	} {
		t.Run(c.text, func(t *testing.T) {
			result := scanCommentFixture(t, scanner, lm, "sample.sh", "# "+c.text+"\ntrue\n")
			if got := len(byRule(result, c.rule)) != 0; got != c.want {
				t.Errorf("got %v, want %s finding %v", result.Findings, c.rule, c.want)
			}
		})
	}
	result := scanCommentFixture(t, scanner, lm, "sample.sh", "# Certainly!\n"+"# Here are the changes.\ntrue\n")
	if got := byRule(result, "chat-residue"); len(got) != 1 || !strings.HasPrefix(got[0].Text, "[answer-preamble] ") {
		t.Errorf("split preamble: %v", got)
	}
}

func TestDocRestatesNamePairs(t *testing.T) {
	for _, p := range []struct{ profile, file, before, bad, good, after, decl string }{
		{"go", "sample.go", "package sample\n", "/** Gets the user. */\n", "/** Return the user only after the cache has warmed. */\n", "func getUser() string { return \"\" }\n", "getUser"},
		{"python", "sample.py", "def get_user():\n", "    u'Gets the user.'\n", "    u'Return the user only after the cache has warmed.'\n", "    return user\n", "get_user"},
		{"typescript", "sample.ts", "", "/**\n * Gets the user.\n */\n", "/**\n * Return the user only after the cache has warmed.\n */\n", "export async function getUser() { return user; }\n", "getUser"},
	} {
		t.Run(p.profile, func(t *testing.T) {
			scanner, lm, _ := profileScanner(t, p.profile)
			bad := scanCommentFixture(t, scanner, lm, p.file, p.before+p.bad+p.after)
			good := scanCommentFixture(t, scanner, lm, p.file, p.before+p.good+p.after)
			if len(bad.Docs) != 1 || bad.Docs[0].Decl != p.decl || bad.Docs[0].Text != "Gets the user." || !bad.Spans[0].Doc {
				t.Errorf("doc span: %+v", bad)
			}
			if len(bad.Findings) != 1 || bad.Findings[0].Rule != "doc-restates-name" || bad.Findings[0].Mode != config.ModeAdvisory {
				t.Errorf("redundant doc findings: %v", bad.Findings)
			}
			if len(good.Docs) != 1 || len(good.Findings) != 0 {
				t.Errorf("useful doc flagged or lost: %+v", good)
			}
		})
	}
}

func TestPythonDocSpans(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "python")
	source := strings.Join([]string{
		"#!/usr/bin/env python3", "r\"Module contract.\"", "", "class Policy:", "    # per tenant", "    u'Unicode contract.'",
		"    @cached", "    async def user(self):", "        r\"\"\"Return the user only after authentication.",
		"", "        The ID is immutable.\"\"\"", "        return subject", "        'Not a docstring'", "",
		"def current(): ((\"Current contract.\"))", "def joined():", "    'Joined ' 'contract.'", "",
		"if enabled:", "    'Not a module, class, or function body'", "value = \"unrelated\"",
		"def calls():", "    print('Not a docstring')", "def interpolates():", "    ('Not ' + 'a docstring')",
		"def dynamic():", "    'Random {helper(\"name\")}.'",
	}, "\n") + "\n"
	var called []DocSpan
	scanner.DocCheck = func(doc DocSpan) []Finding {
		called = append(called, doc)
		if doc.Decl == "user" {
			return []Finding{{Line: doc.End, Rule: "prose/fixture", Mode: config.ModeBlock, Text: "Immutable ID"}}
		}
		return nil
	}
	got := scanCommentFixture(t, scanner, lm, "sample.py", source)
	want := []DocSpan{
		{Start: 2, End: 2, TextLine: 2, Text: "Module contract.", Decl: "sample"},
		{Start: 6, End: 6, TextLine: 6, Text: "Unicode contract.", Decl: "Policy"},
		{Start: 9, End: 11, TextLine: 9, Text: "Return the user only after authentication.\n\nThe ID is immutable.", Decl: "user"},
		{Start: 15, End: 15, TextLine: 15, Text: "Current contract.", Decl: "current"},
		{Start: 17, End: 17, TextLine: 17, Text: "Joined contract.", Decl: "joined"},
		{Start: 27, End: 27, TextLine: 27, Text: "Random {helper(\"name\")}.", Decl: "dynamic"},
	}
	if !slices.Equal(got.Docs, want) || !slices.Equal(called, want) {
		t.Fatalf("docs %+v, hook calls %+v, want %+v", got.Docs, called, want)
	}
	if len(got.Findings) != 1 || got.Findings[0].String() != "sample.py:11: prose/fixture: Immutable ID" {
		t.Errorf("doc-only checks: %v", got.Findings)
	}
}

func TestInnerBlockLinesAndHeredocs(t *testing.T) {
	ts, tsMap, _ := profileScanner(t, "typescript")
	block := scanCommentFixture(t, ts, tsMap, "sample.ts", "const start = 1;\n"+
		"/*\n * This text is ordinary.\n * A different detail.\n * Third note.\n */\n"+
		"const after = 2;\n")
	if got := byRule(block, "prose-block"); len(got) != 1 || got[0].Line != 3 || got[0].Mode != config.ModeBlock {
		t.Fatalf("missing inner-lines finding: %v", block.Findings)
	}
	if len(block.Spans) != 1 || block.Spans[0].Start != 2 || block.Spans[0].End != 6 || block.Spans[0].Doc || len(block.Docs) != 0 {
		t.Errorf("ordinary block extracted as %+v", block)
	}

	shell, shellMap, _ := profileScanner(t, "shell")
	source := "((count << 1))\ncat <<'END-TAG'\n" + "# count=2\n" + "# count=3\n" + "END-TAG\n" +
		"printf '%s' 'content\n" + "# count=8\n" + "tail'\n" + "n=${#name}\n" + "# count=4\ntrue\n"
	for _, name := range []string{"sample.sh", "sample.zsh"} {
		got := scanCommentFixture(t, shell, shellMap, name, source)
		if len(got.Spans) != 1 || got.Spans[0].Start != 10 || len(got.Docs) != 0 || len(got.Findings) != 0 {
			t.Errorf("%s classified a heredoc body or single code comment: %+v", name, got)
		}
	}
}
