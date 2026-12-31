package comments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type sgOffsets struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

type sgMatch struct {
	File  string `json:"file"`
	Text  string `json:"text"`
	Rule  string `json:"ruleId"`
	Range struct {
		Bytes sgOffsets `json:"byteOffset"`
		Start struct {
			Line int `json:"line"`
		} `json:"start"`
	} `json:"range"`
	Meta struct {
		Single struct {
			Decl struct {
				Text string `json:"text"`
			} `json:"DECL"`
			Joined        *struct{} `json:"JOINED"`
			DynamicImport *struct{} `json:"DYNAMIC_IMPORT"`
			Namespace     struct {
				Text string `json:"text"`
			} `json:"NAMESPACE"`
			Literal struct {
				Range struct {
					Bytes sgOffsets `json:"byteOffset"`
				} `json:"range"`
			} `json:"LITERAL"`
		} `json:"single"`
	} `json:"metaVariables"`
}

func astSourceTokens(lines []string, lang string, matches []sgMatch) []sourceToken {
	tokens := make([]sourceToken, 0, len(matches))
	lua := strings.EqualFold(lang, "lua")
	for _, match := range matches {
		start, end := match.Range.Bytes.Start, match.Range.Bytes.End
		if lua && luaCommentBlock(match.Text)[0] == "" {
			if newline := strings.IndexByte(match.Text, '\n'); newline >= 0 {
				end = start + newline
			}
		}
		tokens = append(tokens, sourceToken{
			first: start, last: end,
			pythonDoc: match.Rule == "doc", joined: match.Meta.Single.Joined != nil, decl: match.Meta.Single.Decl.Text,
			bareString: match.Rule == bareStringRuleID, literal: match.Meta.Single.Literal.Range.Bytes,
			dynamicImport: match.Meta.Single.DynamicImport != nil,
			inStatement: match.Rule == statementCommentRuleID, luaDoc: match.Rule == luaDocRuleID,
			closesNamespace: match.Rule == namespaceRuleID, namespace: match.Meta.Single.Namespace.Text,
		})
	}
	return orderSourceTokens(lines, tokens)
}

func canonicalExt(lang string) string {
	switch lang {
	case "bash":
		return ".sh"
	case "typescript":
		return ".ts"
	case "javascript":
		return ".js"
	case "go":
		return ".go"
	case "lua":
		return ".lua"
	case "python":
		return ".py"
	case "cpp":
		return ".cpp"
	case "yaml":
		return ".yml"
	default:
		return ".txt"
	}
}

func (s *Scanner) extractAST(ctx context.Context, jobs []scanJob, checkSyntax bool) (map[string][]sgMatch, error) {
	groups := map[scanGroup][]string{}
	for _, j := range jobs {
		if j.entry.Mode != "ast" {
			continue
		}
		if j.entry.ASTLang == "" {
			return nil, infraErrf("langmap: ast mode without ast_lang for %s", j.path)
		}
		group := scanGroup{lang: j.entry.ASTLang, ignores: checkSyntax && j.ignores}
		groups[group] = append(groups[group], j.path)
	}
	if len(groups) == 0 {
		return nil, nil
	}
	if len(s.sgArgs) == 0 {
		return nil, infraErrf("comment gate: ast-grep unavailable (install ast-grep, or bun for bunx) — refusing to scan AST-mode files blind")
	}

	tmpdir := &stageDir{}
	defer tmpdir.remove()

	defer s.startWarm(groups)()
	set := map[string][]sgMatch{}
	for group, files := range groups {
		scanList, tmpmap, stageErr := stageASTFiles(tmpdir, group.lang, files, s.Scoped)
		if stageErr != nil {
			return nil, stageErr
		}
		if len(scanList) == 0 {
			continue
		}
		matches, runErr := s.runASTGrep(ctx, group, scanList, checkSyntax)
		if runErr != nil {
			return nil, runErr
		}
		for _, m := range matches {
			path := m.File
			if staged, ok := tmpmap[path]; ok {
				path = staged.path
				if staged.original != "" {
					lo, hi := m.Range.Bytes.Start, m.Range.Bytes.End
					if lo < 0 || hi < lo || hi > len(staged.original) {
						return nil, infraErrf("comment gate: invalid AST range for %s", path)
					}
					m.Text = staged.original[lo:hi]
				}
			}
			set[path] = append(set[path], m)
		}
	}
	return set, nil
}

const syntaxRuleID = "syntax"

const bareStringRuleID = "bare-string"

func splitSyntaxMatches(matches []sgMatch) ([]sgMatch, bool) {
	for i, match := range matches {
		if match.Rule != syntaxRuleID {
			continue
		}
		kept := matches[:i]
		for _, rest := range matches[i+1:] {
			if rest.Rule != syntaxRuleID {
				kept = append(kept, rest)
			}
		}
		return kept, true
	}
	return matches, false
}

func legacyASTComments(matches []sgMatch) map[int]string {
	if len(matches) == 0 {
		return nil
	}
	comments := make(map[int]string, len(matches))
	for _, m := range matches {
		if m.Rule == "doc" {
			continue
		}
		n := m.Range.Start.Line + 1
		text := m.Text
		if previous := comments[n]; previous != "" {
			text = previous + " " + text
		}
		comments[n] = text
	}
	return comments
}

func validateASTSource(name, source string, matches []sgMatch) error {
	for _, match := range matches {
		lo, hi := match.Range.Bytes.Start, match.Range.Bytes.End
		if lo < 0 || hi < lo || hi > len(source) || source[lo:hi] != match.Text {
			return infraErrf("comment gate: source changed during AST extraction: %s", name)
		}
		if match.Rule == bareStringRuleID {
			r := match.Meta.Single.Literal.Range.Bytes
			if r.Start < lo || r.End > hi || r.End-r.Start < 2 {
				return infraErrf("comment gate: invalid AST literal range for %s", name)
			}
		}
	}
	return nil
}

type stagedASTFile struct {
	path, original string
}

type stageDir struct {
	path string
}

func (d *stageDir) join(name string) (string, error) {
	if d.path == "" {
		path, err := os.MkdirTemp("", "substrate-comments-")
		if err != nil {
			return "", fmt.Errorf("comments: create ast-grep tmp dir: %w", err)
		}
		d.path = path
	}
	return filepath.Join(d.path, name), nil
}

func (d *stageDir) remove() {
	if d.path != "" {
		_ = os.RemoveAll(d.path)
	}
}

func stageASTFiles(tmpdir *stageDir, lang string, files []string, scoped bool) ([]string, map[string]stagedASTFile, error) {
	if scoped {
		return stageScopedASTFiles(tmpdir, lang, files)
	}
	scanList := make([]string, 0, len(files))
	tmpmap := map[string]stagedASTFile{}
	cext := canonicalExt(lang)
	for _, f := range files {
		if strings.Contains(filepath.Base(f), ".") {
			scanList = append(scanList, f)
			continue
		}
		t, err := tmpdir.join(strings.ReplaceAll(f, "/", "_") + cext)
		if err != nil {
			return nil, nil, err
		}
		if err := copyFile(f, t); err != nil {
			return nil, nil, infraErrf("comment gate: tmp copy failed for %s: %w", f, err)
		}
		tmpmap[t] = stagedASTFile{path: f}
		scanList = append(scanList, t)
	}
	return scanList, tmpmap, nil
}

func stageScopedASTFiles(tmpdir *stageDir, lang string, files []string) ([]string, map[string]stagedASTFile, error) {
	exts := astExtensions(lang)
	if exts == "" {
		return nil, nil, infraErrf("comment gate: no ast-grep extension for language %q", lang)
	}
	canonical, _, _ := strings.Cut(exts, " ")
	scanList := make([]string, 0, len(files))
	staged := map[string]stagedASTFile{}
	for i, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, infraErrf("comment gate: read AST source %s: %w", path, err)
		}
		var original string
		if !utf8.Valid(data) {
			original = string(data)
			for j := 0; j < len(data); {
				r, n := utf8.DecodeRune(data[j:])
				if r == utf8.RuneError && n == 1 {
					data[j] = 'x'
				}
				j += n
			}
		}
		if original == "" && astExtensionMatches(path, exts) {
			scanList = append(scanList, path)
			continue
		}
		dest, err := tmpdir.join(strconv.Itoa(i) + canonical)
		if err != nil {
			return nil, nil, err
		}
		if err := os.WriteFile(dest, data, 0o600); err != nil {
			return nil, nil, infraErrf("comment gate: tmp copy failed for %s: %w", path, err)
		}
		staged[dest] = stagedASTFile{path: path, original: original}
		scanList = append(scanList, dest)
	}
	return scanList, staged, nil
}

func astExtensionMatches(path, exts string) bool {
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	if ext == "" || ext == base {
		return false
	}
	for exts != "" {
		var match string
		match, exts, _ = strings.Cut(exts, " ")
		if ext == match {
			return true
		}
	}
	return false
}

func astExtensions(lang string) string {
	switch strings.ToLower(lang) {
	case "bash":
		return ".sh .bash .bats .cgi .command .env .fcgi .ksh .tmux .tool .zsh"
	case "c":
		return ".c .h"
	case "cc", "c++", "cpp", "cxx":
		return ".cpp .cc .hpp .c++ .hh .cxx .cu .ino"
	case "cs", "csharp":
		return ".cs"
	case "css":
		return ".css .scss"
	case "dart":
		return ".dart"
	case "ex", "elixir":
		return ".ex .exs"
	case "go", "golang":
		return ".go"
	case "hs", "haskell":
		return ".hs"
	case "hcl":
		return ".hcl"
	case "html":
		return ".html .htm .xhtml"
	case "java":
		return ".java"
	case "javascript", "js", "jsx":
		return ".js .cjs .mjs .jsx"
	case "json":
		return ".json"
	case "kotlin", "kt":
		return ".kt .ktm .kts"
	case "lua":
		return ".lua"
	case "markdown", "md":
		return ".md .markdown"
	case "nix":
		return ".nix"
	case "php":
		return ".php"
	case "py", "python":
		return ".py .py3 .pyi .bzl"
	case "rb", "ruby":
		return ".rb .rbw .gemspec"
	case "rs", "rust":
		return ".rs"
	case "scala":
		return ".scala .sc .sbt"
	case "sol", "solidity":
		return ".sol"
	case "swift":
		return ".swift"
	case "ts", "typescript":
		return ".ts .cts .mts"
	case "tsx":
		return ".tsx"
	case "yaml", "yml":
		return ".yml .yaml"
	case "zig":
		return ".zig"
	default:
		return ""
	}
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("comments: read %s: %w", src, err)
	}
	mode := fs.FileMode(0o644)
	if info, statErr := os.Stat(src); statErr == nil {
		mode = info.Mode().Perm()
	}
	if err := os.WriteFile(dst, data, mode); err != nil {
		return fmt.Errorf("comments: write %s: %w", dst, err)
	}
	return nil
}

func (s *Scanner) runASTGrep(ctx context.Context, group scanGroup, files []string, checkSyntax bool) ([]sgMatch, error) {
	lang := group.lang
	prefix := "id: c\nlanguage: " + lang
	rule := prefix + "\nrule: {kind: comment}"
	if s.Scoped {
		switch normalized := strings.ToLower(lang); normalized {
		case "python", "py":
			rule += pythonStringRules
		case "javascript", "js", "jsx", "typescript", "ts", "tsx":
			rule = prefix + javascriptCommentRule
			typescript := normalized == "typescript" || normalized == "ts" || normalized == "tsx"
			if typescript {
				rule += typescriptImportGuard
			}
			rule += "    - {kind: comment}\n---\nid: " + bareStringRuleID + "\nlanguage: " + lang + javascriptStringRule
			rule += jsStatementCommentRule(lang, typescript)
		case "go", "golang":
			rule += statementCommentRule(lang, goStatementParents)
		case "c":
			rule += statementCommentRule(lang, cStatementParents)
		case "cc", "c++", "cpp", "cxx":
			rule += statementCommentRule(lang, cStatementParents) + namespaceCloseRule(lang)
		case "lua":
			if s.cfg.Directives() && s.cfg.DocCommentsAllowed() {
				rule += luaDocRule(lang)
			}
		}
	}
	if checkSyntax {
		rule += syntaxRule(group)
	}
	argCount := len(s.sgArgs) - 1 + 4 + len(files)
	if s.Scoped {
		argCount++
	}
	args := make([]string, 0, argCount)
	args = append(args, s.sgArgs[1:]...)
	args = append(args, "scan", "--inline-rules", rule, "--json=compact")
	if s.Scoped {
		args = append(args, "--")
	}
	args = append(args, files...)

	var matches []sgMatch
	res, err := xshell.RunPipe(ctx, func(out io.Reader) error {
		var err error
		matches, err = decodeMatches(out)
		return err
	}, s.sgArgs[0], args...)
	if err := xshell.Check(res, err); err != nil {
		return nil, infraErrf("comment gate: ast-grep extraction failed for %s — refusing to scan blind: %w", lang, err)
	}
	return matches, nil
}

func decodeMatches(out io.Reader) ([]sgMatch, error) {
	dec := json.NewDecoder(out)
	switch open, err := dec.Token(); {
	case err != nil:
		return nil, fmt.Errorf("read ast-grep matches: %w", err)
	case open != json.Delim('['):
		return nil, errors.New("read ast-grep matches: the output is not a list")
	}
	var matches []sgMatch
	malformed := map[string]bool{}
	for dec.More() {
		var match sgMatch
		if err := dec.Decode(&match); err != nil {
			return nil, fmt.Errorf("read ast-grep matches: %w", err)
		}
		if match.Rule == syntaxRuleID {
			if malformed[match.File] {
				continue
			}
			malformed[match.File] = true
			match = sgMatch{File: match.File, Rule: match.Rule}
		}
		matches = append(matches, match)
	}
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("read ast-grep matches: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("read ast-grep matches: the output continues after the list")
	}
	return matches, nil
}

func syntaxRule(group scanGroup) string {
	prefix := "\n---\nid: " + syntaxRuleID + "\nlanguage: " + group.lang + "\n"
	var root, allowedEmpty string
	switch strings.ToLower(group.lang) {
	case "bash":
		root, allowedEmpty = "program", "{kind: heredoc_body}"
	case "javascript", "js", "jsx", "typescript", "ts", "tsx":
		root = "program"
	case "go", "golang":
		root, allowedEmpty = "source_file", "{kind: raw_string_literal_content}"
	case "python", "py":
		root = "module"
	case "c":
		root = "translation_unit"
	case "cc", "c++", "cpp", "cxx":
		root, allowedEmpty = "translation_unit", "{kind: raw_string_content}"
	case "lua":
		root, allowedEmpty = "chunk", "{any: [{kind: string_content}, {kind: comment_content}]}"
	case "yaml", "yml":
		root = "stream"
	default:
		return prefix + "rule: {kind: ERROR}"
	}
	missing := "{regex: '^$'}"
	if allowedEmpty != "" {
		missing = "{regex: '^$', not: " + allowedEmpty + "}"
	}
	if group.ignores {
		return prefix + "rule:\n  any:\n    - kind: ERROR\n    - {kind: " + root + ", has: {stopBy: end, any: [" + missing + "]}}"
	}
	return prefix + "rule:\n  any:\n" +
		"    - kind: ERROR\n      not: {inside: {stopBy: end, any: [{kind: ERROR}, {kind: " + root + "}]}}\n" +
		"    - kind: " + root + "\n      has: {stopBy: end, any: [{kind: ERROR}, " + missing + "]}"
}

func isPythonAST(lang string) bool {
	return strings.EqualFold(lang, "python") || strings.EqualFold(lang, "py")
}

const pythonStatementUtils = `
  single-expression:
    kind: expression_statement
    not: {has: {nthChild: {position: 2, ofRule: {not: {kind: comment}}}}}
  primary-doc-position:
    all:
      - nthChild: {position: 1, ofRule: {not: {kind: comment}}}
      - any:
          - inside: {kind: module}
          - inside:
              kind: block
              inside:
                any: [{kind: function_definition}, {kind: class_definition}]
                field: body
                has: {field: name, pattern: $DECL}
  class-body:
    inside:
      kind: block
      inside: {kind: class_definition, field: body}
  simple-assignment:
    kind: assignment
    not: {has: {field: right, kind: assignment}}
  instance-parameter:
    nthChild: {position: 1, ofRule: {not: {kind: comment}}}
    any:
      - {kind: identifier, pattern: $INSTANCE}
      - {kind: typed_parameter, has: {kind: identifier, pattern: $INSTANCE}}
      - any: [{kind: default_parameter}, {kind: typed_default_parameter}]
        has: {field: name, kind: identifier, pattern: $INSTANCE}
  initializer:
    kind: function_definition
    all:
      - has: {field: name, regex: '^__init__$'}
      - has: {field: parameters, has: {matches: instance-parameter}}
      - inside:
          stopBy: {not: {kind: decorated_definition}}
          kind: block
          inside: {kind: class_definition, field: body}
  attribute-doc-position:
    any:
      - all:
          - any: [{inside: {kind: module}}, {matches: class-body}]
          - follows:
              stopBy: {nthChild: n, not: {kind: comment}}
              kind: expression_statement
              has:
                matches: simple-assignment
                has: {field: left, kind: identifier, pattern: $DECL}
      - all:
          - inside:
              kind: block
              inside: {field: body, matches: initializer}
          - follows:
              stopBy: {nthChild: n, not: {kind: comment}}
              kind: expression_statement
              has:
                matches: simple-assignment
                has:
                  field: left
                  kind: attribute
                  all:
                    - has: {field: object, kind: identifier, pattern: $INSTANCE}
                    - has: {field: attribute, kind: identifier, pattern: $DECL}
  doc-position:
    all:
      - matches: single-expression
      - any: [{matches: primary-doc-position}, {matches: attribute-doc-position}]
  doc-literal:
    kind: string
    has: {kind: string_start, regex: '^[rRuU]?["'']'}
  text-literal:
    any:
      - matches: doc-literal
      - kind: concatenated_string
        pattern: $JOINED
        not:
          has:
            kind: string
            not: {matches: doc-literal}`

const pythonStringRules = "\n---\nid: doc\nlanguage: python\nutils:" + pythonStatementUtils + `
rule:
  all:
    - matches: text-literal
    - inside: {matches: doc-position, stopBy: {not: {kind: parenthesized_expression}}}
` + "\n---\nid: " + bareStringRuleID + "\nlanguage: python\nutils:" + pythonStatementUtils + `
rule:
  all:
    - matches: single-expression
    - not:
        any:
          - matches: primary-doc-position
          - all:
              - matches: attribute-doc-position
              - has: {matches: text-literal, stopBy: {not: {kind: parenthesized_expression}}}
    - has:
        stopBy: {not: {kind: parenthesized_expression}}
        pattern: $LITERAL
        any:
          - {kind: string}
          - {kind: concatenated_string, pattern: $JOINED}
        not: {has: {kind: interpolation, stopBy: end}}
`

const javascriptCommentRule = `
rule:
  kind: comment
  any:
    - all:
        - inside:
            stopBy: end
            kind: arguments
            inside:
              field: arguments
              kind: call_expression
              has: {field: function, kind: import, pattern: $DYNAMIC_IMPORT}
`

const typescriptImportGuard = `        - not:
            inside:
              stopBy: end
              any:
                - {kind: type_annotation}
                - {kind: type_alias_declaration}
                - {kind: type_parameter}
                - {kind: type_arguments}
                - {kind: type_query}
                - {kind: implements_clause}
                - {kind: extends_type_clause}
                - {kind: type_predicate_annotation}
                - {kind: asserts_annotation}
                - nthChild: {position: 2, ofRule: {not: {kind: comment}}}
                  inside: {any: [{kind: as_expression}, {kind: satisfies_expression}]}
`

const javascriptStringRule = `
utils:
  prologue-string:
    kind: expression_statement
    has: {kind: string}
  prologue-body:
    inside:
      kind: statement_block
      inside:
        field: body
        any:
          - {kind: function_declaration}
          - {kind: function_expression}
          - {kind: generator_function_declaration}
          - {kind: generator_function}
          - {kind: method_definition}
          - {kind: arrow_function}
  recognized-directive:
    any:
      - has: {kind: string, regex: '^("use (strict|server|memo|forget|no memo|no forget|cache(: (private|remote))?)"|''use (strict|server|memo|forget|no memo|no forget|cache(: (private|remote))?)'')$'}
      - all:
          - inside: {kind: program}
          - has: {kind: string, regex: '^("use (client|node)"|''use (client|node)'')$'}
      - all:
          - matches: prologue-body
          - has: {kind: string, regex: '^("use asm"|''use asm'')$'}
rule:
  kind: expression_statement
  has:
    stopBy: {not: {kind: parenthesized_expression}}
    pattern: $LITERAL
    any:
      - {kind: string}
      - kind: template_string
        not: {has: {kind: template_substitution}}
  not:
    all:
      - matches: prologue-string
      - any: [{inside: {kind: program}}, {matches: prologue-body}]
      - matches: recognized-directive
      - not:
          follows:
            stopBy: end
            nthChild: n
            not: {any: [{kind: comment}, {kind: hash_bang_line}, {matches: prologue-string}]}
`
