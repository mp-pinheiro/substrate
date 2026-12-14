package comments

import (
	"slices"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

const (
	qgSlash     = "/" + "/"
	qgDash      = "-" + "-"
	qgHash      = "#"
	qgNarration = "Now we loop over the items and return the first match"
)

func TestLuaOverlappingCommentRanges(t *testing.T) {
	for _, tc := range []struct{ name, trigger string }{
		{"empty-dashes", qgDash + qgDash},
		{"spaced-dashes", qgDash + " " + qgDash},
		{"after-code", "x = 1 " + qgDash + " " + qgDash},
		{"after-block", qgDash + "[[ x ]]" + qgDash + qgDash},
		{"separate-block", qgDash + "\n\n" + qgDash + "[[ ]]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := "local x = 1\n" + tc.trigger + "\n\n"
			source := before + qgDash + " TODO: decide what to return\nreturn x\n"
			scanner, lm, _ := profileScanner(t, "lua")
			for _, policy := range []string{config.PolicyIntent, config.PolicyDirectives} {
				scanner.cfg.Comment.Policy = policy
				got := scanCommentFixture(t, scanner, lm, "sample.lua", source)
				line := strings.Count(before, "\n") + 1
				if !slices.ContainsFunc(got.Findings, func(f Finding) bool { return f.Line == line && f.Mode == config.ModeBlock }) {
					t.Errorf("%s lost the comment after %s: %v", policy, tc.name, got.Findings)
				}
				if tc.name == "separate-block" && (len(got.Spans) != 3 || got.Spans[0].Start != 2 || got.Spans[0].End != 2 || got.Spans[1].Start != 4) {
					t.Errorf("separate long comment was absorbed into the empty line: %+v", got.Spans)
				}
			}
		})
	}
}

func TestIntentDirectiveRunContext(t *testing.T) {
	for _, tc := range []struct {
		profile, path, source, rule string
		line int
	}{
		{"python", "k1.py", "import os  # noqa: F401\n" + qgHash + " " + qgNarration + "\nx = 1\n", "narration", 2},
		{"typescript", "k2.ts", "const a = 1 as any; // eslint-disable-line @typescript-eslint/no-explicit-any\n" + qgSlash + " " + qgNarration + "\nexport const b = a;\n", "narration", 2},
		{"go", "k3.go", "package foo\n\nfunc f() int {\n	x, _ := g() //nolint:errcheck\n\t" + qgSlash + " " + qgNarration + "\n\treturn x\n}\n", "narration", 5},
		{"python", "k5.py", "x = 1\n" + qgHash + " The loader reads every entry in the cache\n" + qgHash + " and keeps the newest copy of each record\n" + qgHash + " fmt: off\n" + qgHash + " then it writes the merged table to disk\n" + qgHash + " and logs the number of records it kept\ny = 2\n", "prose-block", 2},
	} {
		t.Run(tc.path, func(t *testing.T) {
			scanner, lm, _ := profileScanner(t, tc.profile)
			got := scanCommentFixture(t, scanner, lm, tc.path, tc.source)
			findings := Introduced(got, FileScan{})
			if len(findings) != 1 || findings[0].Rule != tc.rule || findings[0].Line != tc.line {
				t.Errorf("want %s at %d, got %v", tc.rule, tc.line, findings)
			}
		})
	}
	assertPolicyLines(t, "python", config.PolicyIntent, "two.py", "x = 1\n"+qgHash+" User IDs must remain stable.\n"+qgHash+" fmt: off\n"+qgHash+" Clients store them as cache keys.\ny = 2\n", nil)
}

func TestGoExampleOutputBoundaries(t *testing.T) {
	const output = "    " + qgSlash + " uNoRdErEd OuTpUt:\n    " + qgSlash + " TODO: emitted verbatim\n"
	const good = "package sample\nfunc Example() {\n    println(\"TODO: emitted verbatim\")\n" + output + "}\n"
	for _, policy := range []string{config.PolicyDirectives, config.PolicyIntent} {
		assertPolicyLines(t, "go", policy, "sample_test.go", good, nil)
	}
	for _, tc := range []struct{ path, source string }{
		{"sample.go", good},
		{"sample_test.go", strings.Replace(good, "func Example()", "func Examplelike()", 1)},
		{"sample_test.go", strings.Replace(good, "func Example()", "func (x T) Example()", 1)},
		{"sample_test.go", strings.Replace(good, "func Example()", "func Example(x int)", 1)},
		{"sample_test.go", strings.Replace(good, output, "    "+qgSlash+" Unrelated comment\n"+output, 1)},
	} {
		assertPolicyLines(t, "go", config.PolicyDirectives, tc.path, tc.source, []int{4})
	}
	last := strings.Replace(good, output, output+"\n    "+qgSlash+" This is the last comment group.\n", 1)
	assertPolicyLines(t, "go", config.PolicyDirectives, "sample_test.go", last, []int{4, 7})
}

func TestUnexpectedJavaScriptPrologueStrings(t *testing.T) {
	for _, tc := range []struct {
		path, source string
		line int
	}{
		{"load.ts", "export function load(): number {\n  \"" + qgNarration + "\";\n  return 1;\n}\n", 2},
		{"module.js", "'use strict';\n'TODO: rewrite this module once the vendor fixes the API';\n", 2},
		{"callback.ts", "export const f = () => {\n  'TODO: remove the duplicate lookup';\n  return 1;\n};\n", 2},
	} {
		for _, policy := range []string{config.PolicyDirectives, config.PolicyIntent} {
			assertPolicyLines(t, "typescript", policy, tc.path, tc.source, []int{tc.line})
		}
	}
	for _, src := range []string{
		"'use\\x20strict';\n",
		"('use strict');\n",
		"const x = 1;\n'use strict';\n",
		"function f() {\n'use client';\n}\n",
		"'use cache: a comment disguised as a cache kind';\n",
	} {
		line := 1
		if strings.HasPrefix(src, "const ") || strings.HasPrefix(src, "function ") {
			line++
		}
		assertPolicyLines(t, "typescript", config.PolicyDirectives, "fake.ts", src, []int{line})
	}
}

func TestPylintProseAfterPragma(t *testing.T) {
	for _, policy := range []string{config.PolicyDirectives, config.PolicyIntent} {
		assertPolicyLines(t, "python", policy, "pylint.py", qgHash+" pylint: disable=invalid-name  # "+qgNarration+"\nx = 1\n", []int{1})
		assertPolicyLines(t, "python", policy, "pylint.py", qgHash+" pylint: disable=invalid-name  # noqa: F401\nx = 1\n", nil)
	}
}

func TestAllowedGoAndLuaDocComments(t *testing.T) {
	const goDocs = qgSlash + " Package foo computes answers.\npackage foo\n\n" + qgSlash + " Answer reports the answer to the question.\nfunc Answer() int { return 42 }\n\n" + qgSlash + " Detached note.\n\nvar limit = 1\n"
	const luaDocs = qgDash + "-Returns the answer.\n" + qgDash + "-@return integer\nlocal function answer() return 42 end\nreturn answer\n"
	for _, tc := range []struct {
		profile, path, source string
		line                  int
	}{
		{"go", "answer.go", goDocs, 7},
		{"lua", "answer.lua", luaDocs, 0},
	} {
		t.Run(tc.profile, func(t *testing.T) {
			scanner, lm, _ := profileScanner(t, tc.profile)
			scanner.cfg.Comment.DocComments = config.DocCommentsAllowed
			scanner.cfg.Comment.Policy = config.PolicyDirectives
			got := scanCommentFixture(t, scanner, lm, tc.path, tc.source)
			if tc.profile == "lua" {
				assertAuthoredLines(t, got)
				assertAuthoredLines(t, scanCommentFixture(t, scanner, lm, tc.path, qgDash+" Ordinary note.\n"+tc.source), 1)
			} else {
				assertAuthoredLines(t, got, tc.line)
			}
			scanner.cfg.Comment.Policy = config.PolicyIntent
			got = scanCommentFixture(t, scanner, lm, tc.path, tc.source)
			if len(got.Docs) != 0 {
				t.Errorf("intent should not treat line comments as doc spans: %+v", got.Docs)
			}
		})
	}
}

func TestNonSQLRoutineLanguages(t *testing.T) {
	const head = "CREATE FUNCTION f(n integer) RETURNS integer AS $$\n"
	const body = "  for (var i = n; i > 0; i--) {}\n  return n;\n$$ LANGUAGE "
	for _, lang := range []string{"plv8", "PLLua", "plsh", "plr", "java", "pljava", "plrust", `"plv8"`} {
		t.Run(lang, func(t *testing.T) {
			assertPolicyLines(t, "sql", config.PolicyDirectives, "f.sql", head+body+lang+";\n", nil)
		})
	}
	assertPolicyLines(t, "sql", config.PolicyDirectives, "f.sql", head+qgDash+" TODO: handle SQL errors\nSELECT n;\n$$ LANGUAGE plpgsql;\n", []int{2})
}

func TestBlockDocPlacement(t *testing.T) {
	const block = "/" + "** TODO: handle the error */"
	for _, tc := range []struct{ profile, path, source string }{
		{"go", "err.go", "package a\nfunc f() {\n    " + block + "\n    use()\n}\n"},
		{"typescript", "err.ts", "function f() {\n    " + block + "\n    use();\n}\n"},
		{"cpp", "err.cpp", "void f() {\n    " + block + "\n    use();\n}\n"},
	} {
		line := 2
		if tc.profile == "go" {
			line++
		}
		assertPolicyLines(t, tc.profile, config.PolicyIntent, tc.path, tc.source, []int{line})
	}
	const good = "/" + "** Describes the on-disk form. */\nexport const name = 'cache';\n"
	scanner, lm, _ := profileScanner(t, "typescript")
	scanner.cfg.Comment.DocComments = config.DocCommentsAllowed
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	assertAuthoredLines(t, scanCommentFixture(t, scanner, lm, "ok.ts", good))
	assertPolicyLines(t, "python", config.PolicyIntent, "local.py", "def f():\n    x = 1\n    'TODO: correct the fallback value'\n    return x\n", []int{3})
}
