package comments

import "strings"

const (
	statementCommentRuleID = "statement-comment"
	luaDocRuleID           = "lua-doc"
	namespaceRuleID        = "namespace-close"
)

func statementCommentRule(lang, parents string) string {
	return "\n---\nid: " + statementCommentRuleID + "\nlanguage: " + lang + `
rule:
  kind: comment
  regex: '^/\*\*'
  inside:
    any: ` + astKindAlternatives(parents) + "\n"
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
	rule := statementCommentRule(lang, jsStatementParents) + "  not:\n    any:\n"
	declarations := jsLocalDeclarations
	if typescript {
		declarations += tsLocalDeclarations
		rule += `      - inside:
          kind: statement_block
          inside:
            any: [{kind: internal_module}, {kind: module}, {kind: ambient_declaration}]
`
	}
	return rule + `      - precedes:
          stopBy:
            nthChild: n
            not: {kind: comment, regex: '` + jsDocGapDirectiveRE + `'}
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

func luaDocRule(lang string) string {
	return "\n---\nid: " + luaDocRuleID + "\nlanguage: " + lang + `
rule:
  kind: comment
  regex: '^---([^-]|$)'
  inside: {kind: chunk}
  precedes:
    stopBy: {nthChild: n, not: {all: [{kind: comment}, {regex: '^---([^-]|$)'}]}}
    any: [{kind: function_declaration}, {kind: variable_declaration}, {kind: assignment_statement}]
`
}

func markLuaDocLines(parts []sourceComment, tokens []sourceToken, code []string) {
	for i := len(parts) - 1; i >= 0; i-- {
		part := &parts[i]
		if !tokens[i].luaDoc || len(part.lines) != 1 || part.start >= len(code) || hasNonSpace(code[part.start-1]) {
			continue
		}
		nextIsDoc := i+1 < len(parts) && parts[i+1].start == part.start+1 && parts[i+1].doc
		if hasNonSpace(code[part.start]) || nextIsDoc {
			part.doc = true
			part.lines[0].body = strings.TrimSpace(strings.TrimPrefix(part.lines[0].raw, "---"))
		}
	}
}

func namespaceCloseRule(lang string) string {
	return "\n---\nid: " + namespaceRuleID + "\nlanguage: " + lang + `
rule:
  kind: comment
  regex: '\bnamespace\b'
  follows:
    stopBy: {nthChild: n, not: {regex: '^;$'}}
    kind: namespace_definition
    any:
      - has: {field: name, pattern: $NAMESPACE}
      - not: {has: {field: name, nthChild: n}}
`
}
