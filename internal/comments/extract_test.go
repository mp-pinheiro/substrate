package comments

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

const fixtureHash = "#"
const fixtureSlash = "/"

func TestExtractDocTextLine(t *testing.T) {
	for _, tc := range []struct {
		profile, name, source string
		start, textLine       int
	}{
		{"typescript", "doc.ts", fixtureSlash + "**\n *\n * Summary text.\n */\nconst limit = 1;\n", 1, 3},
		{"python", "doc.py", "def example():\n    '''\n\n    Summary text.\n    '''\n", 2, 4},
		{"python", "joined.py", "def example():\n    (''\n     u'Summary text.')\n", 2, 3},
		{"python", "joined-with-comment.py", "def example():\n    (''\n     " + fixtureHash + " A 'quoted' note\n     'Summary text.')\n", 2, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scanner, lm, _ := profileScanner(t, tc.profile)
			got := scanCommentFixture(t, scanner, lm, tc.name, tc.source)
			if len(got.Docs) != 1 || got.Docs[0].Start != tc.start || got.Docs[0].TextLine != tc.textLine || got.Docs[0].Text != "Summary text." {
				t.Fatalf("docs = %+v, want span starting at %d with text on %d", got.Docs, tc.start, tc.textLine)
			}
		})
	}
}

func TestExtractContinuedFinalCPPComment(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "cpp")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	source := "int value;\n" + fixtureSlash + "/ Preserve the generated column alignment \\\n"
	got := scanCommentFixture(t, scanner, lm, "value.cpp", source)
	if len(got.Spans) != 1 || got.Spans[0].Start != 2 || got.Spans[0].End != 2 {
		t.Fatalf("spans = %+v, want only line 2", got.Spans)
	}
	assertAuthoredLines(t, got, 2)
}

func TestExtractYAMLComments(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "base")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	for _, tc := range []struct {
		name, source string
		want         []int
	}{
		{"literal", "body:\n  - type: markdown\n    attributes:\n      value: | " + fixtureHash + " Header note\n" +
			"        " + fixtureHash + "# Before you start\n        See issue #12 for the template rules.\n" +
			"      " + fixtureHash + " After the scalar\n", []int{4, 7}},
		{"folded", "- text: >-2 " + fixtureHash + " Header note\n    " + fixtureHash + " Scalar text\n\n" +
			"  " + fixtureHash + " Outside the scalar\n", []int{1, 4}},
		{"detached", "nested:\n  value:\n    >3- " + fixtureHash + " Header note\n     " + fixtureHash + " Scalar text\n" +
			"   " + fixtureHash + " Outside the scalar\n", []int{3, 5}},
		{"plain", "name: Build the project's binary # The runner drops the cache.\n" +
			"title: Say \"hello # A quote in a plain scalar is data.\n" +
			"continued: A plain value\n  'still plain # A trailing comment on a folded plain value.\n", []int{1, 2, 4}},
		{"quoted", "flow: {'it''s # data': \"also # data\", title: isn't quoted} # Flow note\n" +
			"title: \"starts here\n  " + fixtureHash + " still quoted\n  ends here\" # Quoted scalar note\n", []int{1, 4}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertAuthoredLines(t, scanCommentFixture(t, scanner, lm, "fixture.yml", tc.source), tc.want...)
		})
	}
}

func TestExtractASTHeadersAndInvalidUTF8(t *testing.T) {
	scanner, lm, root := profileScanner(t, "cpp")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	for _, tc := range []struct{ name, source, comment string }{
		{"api.h", "namespace api {\nint version(); // The registry owns the version.\n}\n", "The registry owns the version."},
		{"legacy.cpp", "const char *example = \"é\xe9\";\nint port = 0; // Store the \xe9 byte unchanged.\n", "Store the \xe9 byte unchanged."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := scanCommentFixture(t, scanner, lm, tc.name, tc.source)
			if got.Malformed {
				t.Fatal("comment extraction marked valid C++ syntax malformed")
			}
			assertAuthoredLines(t, got, 2)
			if !strings.HasSuffix(got.Findings[0].Text, tc.comment) {
				t.Errorf("finding lost its source text: %+v", got.Findings)
			}
			path := filepath.Join(root, tc.name)
			if err := os.WriteFile(path, []byte(tc.source), 0o600); err != nil {
				t.Fatal(err)
			}
			findings, err := scanner.ScanFiles(context.Background(), lm, []string{path})
			if err != nil {
				t.Fatal(err)
			}
			if len(findings) != 1 || findings[0].Name != path || findings[0].Line != 2 || !strings.HasSuffix(findings[0].Text, tc.comment) {
				t.Fatalf("findings from on-disk source = %+v, want %s:2 with original text", findings, path)
			}
		})
	}
}

func TestExtractValidZeroWidthNodes(t *testing.T) {
	for _, tc := range []struct{ profile, name, source string }{
		{"go", "empty.go", "package sample\nvar empty = ``\n"},
		{"shell", "empty.sh", "cat <<EOF\nEOF\n"},
		{"lua", "empty.lua", "-" + "-[[]]\nreturn [[]]\n"},
		{"cpp", "empty.cpp", `auto empty = R"()";` + "\n"},
	} {
		t.Run(tc.profile, func(t *testing.T) {
			scanner, lm, _ := profileScanner(t, tc.profile)
			if got := scanCommentFixture(t, scanner, lm, tc.name, tc.source); got.Malformed {
				t.Fatalf("valid empty literal was marked malformed: %q", tc.source)
			}
		})
	}
}

func TestExtractHCLTemplates(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "terraform")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	source := "locals {\n" +
		`  host = "${replace(var.url, "https://", "")}"` + "\n" +
		`  nested = "%{ if var.ok }${lookup({a = "${var.url}"}, "a", "#data")} // literal %{ endif } # literal"` + "\n" +
		`  escaped = "$${literal} %%{literal} // literal"` + " # Escaped template note\n" +
		`  checked = "${lookup({a = "x#1" /* Inline note */}, "a", "x")}"` + "\n}\n"
	assertAuthoredLines(t, scanCommentFixture(t, scanner, lm, "values.tf", source), 4, 5)
}

func TestExtractZshANSIQuotesAndGlobQualifiers(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "shell")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	ansi := `data=$'it\'s'` + "\n" + fixtureHash + " An ordinary comment after the quoted assignment\n"
	assertAuthoredLines(t, scanCommentFixture(t, scanner, lm, "fixture.zsh", ansi), 2)
	source := "setopt extended_glob\n" +
		`data=$'it\'s # inside the value'` + " # ANSI quote note\n" +
		fixtureHash + " An ordinary comment after the quoted assignment\n" +
		"print -l *(#qN.)(#qL+0) # Glob qualifier note\n" +
		"print -r (#i)*.txt\n" +
		"( # Subshell comment\n  true\n)\n"
	assertAuthoredLines(t, scanCommentFixture(t, scanner, lm, "fixture.zsh", source), 2, 3, 4, 6)
}

func TestExtractOnlyPythonStringDocstrings(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "python")
	source := `def formatted():
    f"Not documentation."
def raw_formatted():
    ("Not " rF"documentation.")
def bytes_value():
    b"Not documentation."
def raw_bytes_value():
    Br"Not " b"documentation."
def raw_text():
    R"Raw text."
def unicode_text():
    (u"Unicode " "text.")
`
	got := scanCommentFixture(t, scanner, lm, "samples.py", source)
	if len(got.Docs) != 2 || got.Docs[0].Decl != "raw_text" || got.Docs[0].Text != "Raw text." ||
		got.Docs[1].Decl != "unicode_text" || got.Docs[1].Text != "Unicode text." {
		t.Fatalf("docs = %+v, want only the raw and unicode text literals", got.Docs)
	}
}

func TestExtractSQLDollarQuotes(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "sql")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	dash := "-" + "-"
	for _, tc := range []struct {
		name, source string
		want         []int
	}{
		{"untagged", "SELECT $$It's literal " + dash + " text\n" + fixtureSlash + "* Still literal */\n$$; " + dash + " Actual comment\n", []int{3}},
		{"tagged", "SELECT $éTag_2$One " + dash + " literal\n$éTAG_2$Two " + dash + " literal\n$inner$Three$inner$\n$éTag_2$; " + dash + " Actual comment\n", []int{4}},
		{"boundaries", "SELECT column$tag$ FROM names; " + dash + " Identifier with dollars\n" +
			`SELECT E'It\'s literal $tag$'; ` + dash + " Escaped quote\n" +
			`SELECT "label\", $$ ` + dash + ` literal$$; ` + dash + " Delimited identifier\n", []int{1, 2, 3}},
		{"dollars in nested comments", "SELECT " + fixtureSlash + "* Outer " + fixtureSlash + "* Nested */ $not_a_quote$ still comment */ 1;\n" +
			"SELECT 2; " + dash + " Actual comment\n", []int{1, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertAuthoredLines(t, scanCommentFixture(t, scanner, lm, "fixture.sql", tc.source), tc.want...)
		})
	}
}

func TestExtractSQLRoutineBodies(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "sql")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	dash := "-" + "-"
	note := dash + " Now we retry the request."
	for _, tc := range []struct {
		name, source string
		want         []int
	}{
		{"function", "CREATE OR REPLACE FUNCTION public.retry(message text DEFAULT $data$" + dash + " Default data$data$)\n" +
			"RETURNS void AS $fn$\nBEGIN\n  " + note + "\n  PERFORM $inner$" + dash + " Literal payload$inner$;\nEND;\n" +
			"$fn$ LANGUAGE 'plpgsql' SET application_name TO language VOLATILE;\n", []int{4}},
		{"procedure", "CREATE PROCEDURE retry() LANGUAGE plpgsql SET application_name = $data$" + dash + " GUC value$data$\n" +
			"AS $$\nBEGIN\n  " + fixtureSlash + "* The scheduler retains this state. */\n  NULL;\nEND;\n$$;\n", []int{4}},
		{"sql-language", "CREATE FUNCTION f() RETURNS int LANGUAGE SQL AS $$\n  " + note + "\n  SELECT 1;\n$$;\n", []int{2}},
		{"anonymous-default", "DO $$\nBEGIN\n  " + note + "\n  NULL;\nEND;\n$$;\n", []int{3}},
		{"anonymous-language-first", "DO LANGUAGE \"plpgsql\" $code$\nBEGIN\n  " + note + "\n  NULL;\nEND;\n$code$;\n", []int{3}},
		{"inline-boundary", "DO $$BEGIN NULL; END; " + note + " $$ LANGUAGE PLPGSQL; " + dash + " Outside the body\n", []int{1, 1}},
		{"non-sql-and-data", "CREATE FUNCTION f() RETURNS int AS $$lib" + dash + "old$$, $$symbol" + dash + "old$$ LANGUAGE c;\n" +
			"DO $py$value = a" + dash + "b$py$ LANGUAGE plpython3u;\n" +
			"SELECT $$" + dash + " Literal data$$; " + dash + " Outside the data\n", []int{3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertAuthoredLines(t, scanCommentFixture(t, scanner, lm, "retry.sql", tc.source), tc.want...)
		})
	}
}

func TestExtractSQLDialectBodies(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "sql")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	dash := "-" + "-"
	note := "  " + dash + " Now we retry the request."
	pgBody := "CREATE FUNCTION retry() RETURNS void AS $$\nBEGIN\n" + note + "\n  PERFORM 1;\nEND;\n$$ LANGUAGE plpgsql;\n"
	for _, tc := range []struct {
		name, source string
		line         int
	}{
		{"mysql-dollar-delimiter", "DELIMITER $$\nCREATE PROCEDURE retry()\nBEGIN\n" + note + "\n  SELECT 1;\nEND$$\nDELIMITER ;\n", 4},
		{"mysql-quoted-delimiter", "delimiter '//'\nCREATE PROCEDURE retry()\nBEGIN\n  SELECT 'O\\'Brien //';\n" + note + "\nEND//\nDELIMITER ;\n", 5},
		{"psql-set", "\\set ON_ERROR_STOP on\n\n" + pgBody, 5},
		{"psql-connect", "\\connect app\n" + pgBody, 4},
		{"psql-variable", "\\set schema app\nSET search_path TO :schema;\n" + pgBody, 5},
		{"psql-resume", "\\echo starting \\\\ " + pgBody, 3},
		{"snowflake-execute-immediate", "EXECUTE IMMEDIATE $$\nBEGIN\n" + note + "\n  RETURN 1;\nEND;\n$$;\n", 3},
		{"snowflake-execute-expression", "EXECUTE IMMEDIATE 'BEGIN RETURN 1; ' || $$\n" + note + "\nEND;\n$$;\n", 2},
		{"snowflake-parenthesized-execute", "DECLARE result RESULTSET;\nBEGIN\n  result := (EXECUTE IMMEDIATE $$\n" + note + "\nSELECT 1;\n$$);\n  RETURN TABLE(result);\nEND;\n", 4},
		{"unclassified-dollar-body", "$code$\nBEGIN\n" + note + "\nEND;\n$code$;\n", 3},
		{"supabase", "create or replace function public.retry()\nreturns void\nlanguage plpgsql\nsecurity definer set search_path = ''\nas $$\nbegin\n" + note + "\n  perform 1;\nend;\n$$;\n", 7},
		{"pg-dump-tag", "CREATE FUNCTION public.retry() RETURNS trigger\n    LANGUAGE plpgsql\n    AS $_$\nBEGIN\n" + note + "\n  RETURN NEW;\nEND;\n$_$;\n", 5},
		{"returns-table", "CREATE FUNCTION retry() RETURNS TABLE (id int) AS $$\n" + note + "\n  SELECT 1;\n$$ LANGUAGE sql STABLE;\n", 2},
		{"transaction", "BEGIN;\n" + pgBody + "COMMIT;\n", 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertAuthoredLines(t, scanCommentFixture(t, scanner, lm, "dialect.sql", tc.source), tc.line)
		})
	}
}

func TestExtractSQLDollarDataContexts(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "sql")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	dash := "-" + "-"
	value := "$s$" + dash + " literal data$s$"
	source := strings.Join([]string{
		"SELECT DISTINCT ON (id) " + value + ", " + value + " FROM events;",
		"SELECT CASE WHEN true THEN " + value + " ELSE " + value + " END;",
		"INSERT INTO events VALUES (" + value + "), (" + value + ");",
		"UPDATE events SET message = " + value + " WHERE message LIKE " + value + ";",
		"CALL log_event(" + value + ");",
		"COMMENT ON TABLE events IS " + value + ";",
		"SET application_name TO " + value + ";",
		"SELECT",
		"\\set local_name '" + value + "'",
		value + ";",
		"DO $body$",
		"BEGIN",
		"  COMMENT ON TABLE events IS " + value + ";",
		"  PERFORM " + value + ", " + value + ";",
		"  RAISE NOTICE 'Value: %', " + value + ";",
		"  ASSERT true, " + value + ";",
		"  EXECUTE 'SELECT $1' USING " + value + ";",
		"END;",
		"$body$;",
		"CREATE FUNCTION labels() RETURNS SETOF text LANGUAGE plpgsql AS $fn$",
		"BEGIN",
		"  RETURN NEXT " + value + ";",
		"END;",
		"$fn$;",
		"SELECT 1; " + dash + " Actual comment",
	}, "\n") + "\n"
	assertAuthoredLines(t, scanCommentFixture(t, scanner, lm, "literal.sql", source), strings.Count(source, "\n"))
}

func TestExtractPythonAttributeDocstrings(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "python")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	scanner.cfg.Comment.DocComments = config.DocCommentsAllowed
	source := strings.Join([]string{
		"GLOBAL_TIMEOUT = 30",
		`"""Global fallback delay."""`,
		"class Config:",
		"    timeout: int = 30",
		`    (r"Request " "timeout in seconds.")`,
		"    @trace",
		"    def __init__(config: 'Config'):",
		"        config.transport = make_transport()",
		`        """`,
		"        Socket transport selected for this request.",
		`        """`,
		"        other.transport = None",
		`        "Not the instance's own attribute."`,
		"        local = 1",
		`        "Local variable, not an attribute."`,
		"    def reset(self):",
		"        self.transport = None",
		`        "Not in the initializer."`,
		"if enabled:",
		"    conditional = 1",
		`    "Not at module level."`,
		"left = right = 1",
		`"Not a single-target assignment."`,
		"binary = b'payload'",
		`b"Bytes are not an attribute docstring."`,
		"label = 'payload'",
		`f"Formatted text is not an attribute docstring."`,
	}, "\n") + "\n"
	got := scanCommentFixture(t, scanner, lm, "config.py", source)
	want := []DocSpan{
		{Start: 2, End: 2, TextLine: 2, Text: "Global fallback delay.", Decl: "GLOBAL_TIMEOUT"},
		{Start: 5, End: 5, TextLine: 5, Text: "Request timeout in seconds.", Decl: "timeout"},
		{Start: 9, End: 11, TextLine: 10, Text: "Socket transport selected for this request.", Decl: "transport"},
	}
	if !slices.Equal(got.Docs, want) {
		t.Errorf("docstrings = %+v, want %+v", got.Docs, want)
	}
	assertAuthoredLines(t, got, 13, 15, 18, 21, 23, 25, 27)
}

func TestExtractBareStringStatements(t *testing.T) {
	for _, tc := range []struct{ profile, path, source string }{
		{"python", "bare.py", "def f():\n    value = 1\n    \"\"\"Now we parse the header.\"\"\"\n    return value\n"},
		{"typescript", "bare.ts", "export function f() {\n  const value = 1;\n  'Now we parse the header.';\n  return value;\n}\n"},
		{"typescript", "bare.js", "function f() {\n  const value = 1;\n  ('Now we parse the header.');\n  return value;\n}\n"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			scanner, lm, _ := profileScanner(t, tc.profile)
			got := scanCommentFixture(t, scanner, lm, tc.path, tc.source)
			if findings := byRule(got, "narration"); len(findings) != 1 || findings[0].Line != 3 || len(got.Docs) != 0 {
				t.Errorf("intent: findings %v, docs %v; want narration on line 3 only", got.Findings, got.Docs)
			}
			scanner.cfg.Comment.Policy = config.PolicyDirectives
			assertAuthoredLines(t, scanCommentFixture(t, scanner, lm, tc.path, tc.source), 3)
		})
	}
}

func TestExtractBarePythonStringContexts(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "python")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	source := strings.Join([]string{
		"'Runtime module contract.'",
		"def f():",
		"    ('Runtime function contract.')",
		"    value = 'Assigned text'",
		"    'This is a tuple', 'not a bare string'",
		"    f'{do_work()}'",
		"    (",
		"        'Now we parse the ' r'header.'",
		"        " + fixtureHash + " gate:allow-comment",
		"        ' A continuation.'",
		"    )",
		"    return value",
	}, "\n") + "\n"
	got := scanCommentFixture(t, scanner, lm, "contexts.py", source)
	assertAuthoredLines(t, got, 1, 3, 8)
	if len(got.Docs) != 2 || got.Docs[0].Start != 1 || got.Docs[1].Start != 3 {
		t.Errorf("docstrings = %+v, want the module and function docs only", got.Docs)
	}
	if len(got.Markers) != 1 || got.Markers[0].Line != 9 {
		t.Errorf("markers = %+v, want just the marker in the real comment on line 9", got.Markers)
	}
	tuple := scanCommentFixture(t, scanner, lm, "tuple.py", "'first', 'second'\n")
	if len(tuple.Docs) != 0 || len(tuple.Findings) != 0 {
		t.Errorf("a tuple expression became a docstring or a comment: %+v", tuple)
	}
}

func TestExtractJavaScriptDirectivePrologues(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "typescript")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	source := strings.Join([]string{
		fixtureHash + "!/usr/bin/env node",
		"'use strict'",
		"'use client';",
		"'package-specific directive';",
		"const value = 'An assigned literal.';",
		"'Now we parse the header.';",
		"function run() {",
		"  'use server';",
		"  'implementation directive'",
		"  serve();",
		"  ('Now we parse the payload.');",
		"  `This template has no substitutions.`;",
		"  `Rendering ${makeValue()}`;",
		"}",
		"if (value) { 'use client'; }",
		"class Example { static { 'Not a directive prologue.'; } }",
		"'eslint-disable-next-line no-console';",
	}, "\n") + "\n"
	for _, ext := range []string{".js", ".ts", ".tsx"} {
		t.Run(ext, func(t *testing.T) {
			assertAuthoredLines(t, scanCommentFixture(t, scanner, lm, "fixture"+ext, source), 4, 6, 9, 11, 12, 15, 16, 17)
		})
	}
}

func TestExtractWebpackDirectiveContexts(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "typescript")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	option := fixtureSlash + "* webpackChunkName: 'fixture' */"
	source := strings.Join([]string{
		"const lazy = import(",
		"  " + fixtureSlash + "/ webpackPrefetch: true",
		"  './fixture'",
		"  " + option,
		");",
		"loader.import(" + option + " './fixture');",
		"type T = import(" + option + " './fixture').T;",
		"const runtime = import(" + option + " './fixture') as Promise<T>;",
		"const typed = stub as import(" + option + " './fixture').T;",
	}, "\n") + "\n"
	assertAuthoredLines(t, scanCommentFixture(t, scanner, lm, "imports.ts", source), 6, 7, 9)
}

func assertAuthoredLines(t *testing.T, scan FileScan, want ...int) {
	t.Helper()
	findings := byRule(scan, config.RuleAuthored)
	lines := make([]int, 0, len(findings))
	for _, f := range findings {
		lines = append(lines, f.Line)
	}
	if !slices.Equal(lines, want) {
		t.Fatalf("authored comment lines = %v, want %v; findings: %v", lines, want, findings)
	}
}
