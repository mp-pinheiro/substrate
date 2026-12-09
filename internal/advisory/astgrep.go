package advisory

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type parseInput struct {
	lang      string
	data      []byte
	functions []function
	err       error
}

type grammar struct {
	ext, named, anonymous, classes, names, branches, alternatives, jumps, logic string
}

var jsGrammar = grammar{
	ext: ".js", named: "function_declaration generator_function_declaration method_definition function_expression generator_function",
	anonymous: "arrow_function", classes: "class_declaration class", names: "identifier property_identifier private_property_identifier",
	branches:     "if_statement for_statement for_in_statement while_statement do_statement switch_statement catch_clause ternary_expression",
	alternatives: "else_clause", jumps: "break_statement continue_statement", logic: "binary_expression",
}

func grammarFor(lang string) (grammar, bool) {
	g := jsGrammar
	switch lang {
	case "javascript":
	case "typescript":
		g.ext = ".ts"
		g.names += " type_identifier"
	case "tsx":
		g.ext = ".tsx"
		g.names += " type_identifier"
	case "bash":
		g = grammar{ext: ".sh", named: "function_definition", names: "word", branches: "if_statement for_statement c_style_for_statement while_statement case_statement", alternatives: "elif_clause else_clause", logic: "list"}
	case "python":
		g = grammar{ext: ".py", named: "function_definition", anonymous: "lambda", classes: "class_definition", names: "identifier", branches: "if_statement for_statement while_statement except_clause match_statement conditional_expression", alternatives: "elif_clause else_clause", logic: "boolean_operator"}
	case "lua":
		g = grammar{ext: ".lua", named: "function_declaration", anonymous: "function_definition", names: "identifier dot_index_expression method_index_expression", branches: "if_statement for_statement while_statement repeat_statement", alternatives: "elseif_statement else_statement", jumps: "goto_statement", logic: "binary_expression"}
	case "cpp":
		g = grammar{ext: ".cpp", named: "function_definition", anonymous: "lambda_expression", classes: "class_specifier struct_specifier", names: "function_declarator type_identifier", branches: "if_statement for_statement for_range_loop while_statement do_statement switch_statement catch_clause conditional_expression", alternatives: "else_clause", jumps: "goto_statement", logic: "binary_expression"}
	default:
		return grammar{}, false
	}
	return g, true
}

func (g grammar) rules(lang string, clones bool) string {
	var rules strings.Builder
	add := func(id, rule string) {
		if rules.Len() != 0 {
			rules.WriteString("---\n")
		}
		fmt.Fprintf(&rules, "id: %s\nlanguage: %s\nseverity: hint\nrule: %s\n", id, lang, rule)
	}
	kind := func(kinds string) string {
		var choices []string
		for _, name := range strings.Fields(kinds) {
			choices = append(choices, "{kind: "+name+"}")
		}
		return "{any: [" + strings.Join(choices, ", ") + "]}"
	}
	for _, row := range []struct{ id, kinds string }{
		{"function", g.named}, {"anonymous", g.anonymous}, {"class", g.classes},
		{"branch", g.branches}, {"alternative", g.alternatives}, {"jump", g.jumps}, {"syntax", "ERROR"},
	} {
		if row.kinds != "" {
			add(row.id, kind(row.kinds))
		}
	}
	for _, field := range []string{"name", "declarator"} {
		if field == "declarator" && lang != "cpp" {
			continue
		}
		for _, k := range strings.Fields(strings.TrimSpace(g.named + " " + g.classes)) {
			add("name-"+k+"-"+field, "{all: ["+kind(g.names)+", {inside: {kind: "+k+", field: "+field+"}}]}")
		}
	}
	if lang == "typescript" || lang == "tsx" || lang == "javascript" {
		add("binding", "{kind: identifier, inside: {kind: variable_declarator, field: name}}")
		add("owner", "{kind: variable_declarator}")
		if clones {
			add("identifier", "{kind: identifier}")
			add("body", "{kind: statement_block, inside: {all: ["+kind(g.named+" "+g.anonymous)+"], field: body}}")
			add("statement", kind("expression_statement lexical_declaration variable_declaration return_statement throw_statement break_statement continue_statement try_statement"))
			unsafe := "regex"
			if lang != "typescript" {
				unsafe += " jsx_element jsx_self_closing_element"
			}
			add("unsafe-tokenization", kind(unsafe))
		}
	}
	for _, op := range []struct{ id, symbol string }{{"and", "&&"}, {"or", "||"}} {
		symbol := op.symbol
		if lang == "lua" || lang == "python" {
			symbol = op.id
		}
		context := "$LEFT " + symbol + " $RIGHT"
		if lang == "lua" {
			context = "return " + context
		}
		add(op.id, fmt.Sprintf(`{pattern: {context: %q, selector: %s, strictness: cst}}`, context, g.logic))
	}
	return rules.String()
}

type span struct {
	Start int
	End   int
}

func (s span) contains(inner span) bool {
	return s.Start <= inner.Start && s.End >= inner.End
}

type sgRange struct {
	Bytes span `json:"byteOffset"`
	Start struct{ Line int }
	End   struct{ Line int }
}

type sgNode struct {
	File, RuleID, Text string
	Range              sgRange
	MetaVariables      struct {
		Multi struct{ Secondary []struct{ Range sgRange } }
	}
}

func parseAll(ctx context.Context, inputs []*parseInput, clones bool) {
	byLang := make(map[string][]*parseInput)
	for _, p := range inputs {
		if p.lang == "go" {
			p.functions, p.err = parseGo(p.data, clones)
		} else {
			byLang[p.lang] = append(byLang[p.lang], p)
		}
	}
	if len(byLang) == 0 {
		return
	}
	bin, pathErr := exec.LookPath("ast-grep")
	if pathErr == nil {
		bin, pathErr = filepath.Abs(bin)
	}
	for lang, jobs := range byLang {
		g, ok := grammarFor(lang)
		var err error
		switch {
		case !ok:
			err = errors.New("unsupported function grammar")
		case pathErr != nil:
			err = pathErr
		default:
			err = g.scan(ctx, bin, lang, jobs, clones)
		}
		if err != nil {
			for _, p := range jobs {
				p.err = err
			}
		}
	}
}

func (g grammar) scan(ctx context.Context, bin, lang string, inputs []*parseInput, clones bool) (err error) {
	dir, err := os.MkdirTemp("", "substrate-advisory-")
	if err != nil {
		return fmt.Errorf("create temporary workspace for %s analysis: %w", lang, err)
	}
	defer func() {
		if cleanupErr := os.RemoveAll(dir); cleanupErr != nil {
			err = errors.Join(err, fmt.Errorf("remove temporary workspace %s: %w", dir, cleanupErr))
		}
	}()
	if err := os.WriteFile(filepath.Join(dir, "sgconfig.yml"), []byte("{}\n"), 0o600); err != nil {
		return fmt.Errorf("write isolated ast-grep configuration: %w", err)
	}
	byName := make(map[string]int, len(inputs))
	for i, p := range inputs {
		name := strconv.Itoa(i) + g.ext
		byName[name] = i
		if err := os.WriteFile(filepath.Join(dir, name), p.data, 0o600); err != nil {
			return fmt.Errorf("stage %s syntax input %s: %w", lang, name, err)
		}
	}
	res, err := xshell.RunInEnv(ctx, dir, []string{"LC_ALL=C"}, bin, "--config", "sgconfig.yml", "scan", "--inline-rules", g.rules(lang, clones), "--no-ignore", "hidden", "--no-ignore", "dot", "--no-ignore", "vcs", "--no-ignore", "global", "--no-ignore", "exclude", "--json=compact", ".")
	if err := xshell.Check(res, err); err != nil {
		return fmt.Errorf("run ast-grep for %s: %w", lang, err)
	}
	var matches []sgNode
	if err := json.Unmarshal(res.Stdout, &matches); err != nil {
		return fmt.Errorf("decode ast-grep matches for %s: %w", lang, err)
	}
	rows := make([][]sgNode, len(inputs))
	for _, node := range matches {
		if i, ok := byName[filepath.Base(node.File)]; ok {
			rows[i] = append(rows[i], node)
		}
	}
	for i, p := range inputs {
		p.functions, p.err = sgFunctions(p.data, rows[i], clones)
	}
	return nil
}

func sgFunctions(data []byte, nodes []sgNode, clones bool) ([]function, error) {
	slices.SortFunc(nodes, func(a, b sgNode) int {
		if n := cmp.Compare(a.Range.Bytes.Start, b.Range.Bytes.Start); n != 0 {
			return n
		}
		if n := cmp.Compare(b.Range.Bytes.End, a.Range.Bytes.End); n != 0 {
			return n
		}
		return cmp.Compare(a.RuleID, b.RuleID)
	})
	names := make(map[span]string)
	for _, n := range nodes {
		if n.RuleID == "syntax" {
			return nil, errors.New("syntax error")
		}
		if strings.HasPrefix(n.RuleID, "name-") && len(n.MetaVariables.Multi.Secondary) > 0 {
			name := n.Text
			if strings.HasPrefix(n.RuleID, "name-function_definition-declarator") {
				name, _, _ = strings.Cut(name, "(")
				name = strings.TrimSpace(name)
			}
			names[n.MetaVariables.Multi.Secondary[0].Range.Bytes] = name
		}
	}
	var out []function
	type owner struct {
		name string
		span span
	}
	var owners []owner
	var variable *sgNode
	var binding string
	for i := range nodes {
		n := &nodes[i]
		p := n.Range.Bytes
		for len(owners) > 0 && !owners[len(owners)-1].span.contains(p) {
			owners = owners[:len(owners)-1]
		}
		var parent string
		if len(owners) > 0 {
			parent = owners[len(owners)-1].name + "."
		}
		switch n.RuleID {
		case "owner":
			variable, binding = n, ""
		case "binding":
			if variable != nil && variable.Range.Bytes.contains(p) {
				binding = n.Text
			}
		case "class":
			name := names[p]
			if name == "" {
				name = "<class>"
			}
			owners = append(owners, owner{parent + name, p})
		case "function", "anonymous":
			name := names[p]
			if name == "" && variable != nil && variable.Range.Bytes.contains(p) {
				name = binding
			}
			if name == "" {
				name = "<anonymous>"
			}
			owners = append(owners, owner{parent + name, p})
			fn := function{Name: parent + name, Start: n.Range.Start.Line + 1, End: n.Range.End.Line + 1,
				Score: sgScore(data, p, nodes[i+1:])}
			if clones {
				fn.Parts = jsParts(data, p, nodes[i+1:])
			}
			out = append(out, fn)
		}
	}
	return out, nil
}

func sgScore(data []byte, body span, nodes []sgNode) int {
	var branches, alternatives []span
	var nested span
	score := 0
	seenLogic := make(map[span]string)
	for _, n := range nodes {
		p := n.Range.Bytes
		if p.Start >= body.End {
			break
		}
		if !body.contains(p) || nested.contains(p) {
			continue
		}
		for len(branches) > 0 && !branches[len(branches)-1].contains(p) {
			branches = branches[:len(branches)-1]
		}
		for len(alternatives) > 0 && !alternatives[len(alternatives)-1].contains(p) {
			alternatives = alternatives[:len(alternatives)-1]
		}
		switch n.RuleID {
		case "function", "anonymous":
			if p != body {
				nested = p
			}
		case "branch":
			if len(alternatives) == 0 || !elseIf(data, alternatives[len(alternatives)-1], p) {
				score += 1 + len(branches)
				branches = append(branches, p)
			}
		case "alternative":
			score++
			alternatives = append(alternatives, p)
		case "and", "or":
			seenLogic[p] = n.RuleID
		case "jump":
			if fields := strings.Fields(strings.TrimSuffix(n.Text, ";")); len(fields) > 1 {
				score++
			}
		}
	}
	for p, op := range seenLogic {
		containing := body
		for outer := range seenLogic {
			if outer != p && outer.contains(p) && containing.contains(outer) {
				containing = outer
			}
		}
		if seenLogic[containing] != op {
			score++
		}
	}
	return score
}

func elseIf(data []byte, alt, branch span) bool {
	return alt.Start < branch.Start && strings.TrimSpace(string(data[alt.Start:branch.Start])) == "else" && strings.HasPrefix(string(data[branch.Start:branch.End]), "if")
}
