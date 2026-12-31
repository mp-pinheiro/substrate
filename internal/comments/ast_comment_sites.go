package comments

import (
	"slices"
	"strings"
)

const (
	statementCommentRuleID = "statement-comment"
	dynamicImportRuleID    = "dynamic-import"
	luaDocRuleID           = "lua-doc"
	namespaceRuleID        = "namespace-close"
)

func statementCommentRule(lang, parents string) string {
	return "\n---\nid: " + statementCommentRuleID + "\nlanguage: " + lang + `
rule:
  all:
    - {kind: comment, regex: '^/\*\*'}
    - not: {not: {inside: {any: ` + astKindAlternatives(parents) + "}}}\n"
}

func astKindAlternatives(kinds string) string {
	return "[{kind: " + strings.ReplaceAll(kinds, "|", "}, {kind: ") + "}]"
}

const jsStatementParents = `statement_block|switch_body|switch_case|switch_default`
const cStatementParents = `compound_statement|case_statement`
const goStatementParents = `block|expression_switch_statement|type_switch_statement|select_statement|expression_case|type_case|communication_case|default_case`

const jsLocalDeclarations = `lexical_declaration|variable_declaration|function_declaration|generator_function_declaration|class_declaration`
const tsLocalDeclarations = `|function_signature|abstract_class_declaration|type_alias_declaration|interface_declaration|enum_declaration`

func jsStatementCommentRule(lang string, typescript bool) string {
	rule := statementCommentRule(lang, jsStatementParents) + "    - not:\n        any:\n"
	declarations := jsLocalDeclarations
	if typescript {
		declarations += tsLocalDeclarations
		rule += `          - inside:
              kind: statement_block
              inside:
                any: [{kind: internal_module}, {kind: module}, {kind: ambient_declaration}]
`
	}
	return rule + `          - precedes:
              stopBy: {not: {any: [{kind: comment, regex: '` + jsDocGapDirectiveRE + `'}, {regex: '^:$', not: {kind: ERROR}}]}}
              any:
                - any: ` + astKindAlternatives(declarations) + `
                - kind: expression_statement
                  has:
                    stopBy: {not: {kind: parenthesized_expression}}
                    kind: assignment_expression
                    has:
                      field: left
                      any: [{kind: member_expression}, {kind: subscript_expression}]
                - kind: return_statement
                  has:
                    stopBy: {not: {kind: parenthesized_expression}}
                    any: [{kind: function_expression}, {kind: generator_function}, {kind: arrow_function}, {kind: class}]
`
}

var jsDocGapDirectiveRE = func() string {
	controls := [...]string{eslintLine.String(), jsControl.String(), jsSourceMap.String(), istanbulPragma.String(), commonControl.String()}
	for i, pattern := range controls {
		body := strings.TrimPrefix(pattern, "^")
		if text, anchored := strings.CutSuffix(body, "$"); anchored {
			body = text + `\s*$`
		}
		controls[i] = body
	}
	rawRegion := strings.TrimSuffix(region.String(), "$") + `\s*$`
	pattern := `^//\s*(?:` + strings.Join(controls[:], "|") + `)|` + rawRegion
	return strings.ReplaceAll(pattern, "'", "''")
}()

func dynamicImportRule(lang string, typescript bool) string {
	rule := "\n---\nid: " + dynamicImportRuleID + "\nlanguage: " + lang + `
rule:
  kind: call_expression
  all:
    - has: {field: function, kind: import}
    - has: {field: arguments, pattern: $ARGUMENTS}
`
	if typescript {
		rule += `    - not: {matches: asserted-type}
    - not:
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
            - {matches: asserted-type}
utils:
  asserted-type:
    all:
      - inside: {any: [{kind: as_expression}, {kind: satisfies_expression}]}
      - nthChild: {position: 2, ofRule: {not: {kind: comment}}}
`
	}
	return rule
}

func markDynamicImports(tokens []sourceToken, imports []sgOffsets) {
	slices.SortFunc(imports, func(a, b sgOffsets) int { return a.Start - b.Start })
	end := 0
	for i := range tokens {
		for len(imports) > 0 && imports[0].Start < tokens[i].first {
			end = max(end, imports[0].End)
			imports = imports[1:]
		}
		tokens[i].dynamicImport = tokens[i].first < end
	}
}

func luaDocRule(lang string) string {
	return "\n---\nid: " + luaDocRuleID + "\nlanguage: " + lang + `
rule:
  all:
    - {kind: comment, regex: '^---([^-]|$)'}
    - not:
        not:
          inside: {kind: chunk}
          precedes: {any: [{kind: function_declaration}, {kind: variable_declaration}, {kind: assignment_statement}]}
`
}

func markLuaDocLines(source string, parts []sourceComment, tokens []sourceToken, code []string) {
	reachesDeclaration := false
	for i := len(parts) - 1; i >= 0; i-- {
		part := &parts[i]
		body, isDoc := strings.CutPrefix(part.lines[0].raw, "---")
		isDoc = isDoc && !strings.HasPrefix(body, "-")
		reachesNext := i+1 < len(parts) && !hasNonSpace(source[tokens[i].last:tokens[i+1].first])
		reachesDeclaration = isDoc && (tokens[i].luaDoc || reachesDeclaration && reachesNext)
		if !reachesDeclaration || len(part.lines) != 1 || part.start >= len(code) || hasNonSpace(code[part.start-1]) {
			continue
		}
		nextIsDoc := i+1 < len(parts) && parts[i+1].start == part.start+1 && parts[i+1].doc
		if hasNonSpace(code[part.start]) || nextIsDoc {
			part.doc = true
			part.lines[0].body = strings.TrimSpace(body)
		}
	}
}

func namespaceCloseRule(lang string) string {
	return "\n---\nid: " + namespaceRuleID + "\nlanguage: " + lang + `
rule:
  kind: comment
  regex: '\bnamespace\b'
  follows:
    stopBy: {not: {regex: '^;$'}}
    kind: namespace_definition
    any:
      - has: {field: name, pattern: $NAMESPACE}
      - not: {has: {field: name, nthChild: n}}
`
}
