package policy

import (
	"strings"
	"testing"
)

func programs(list *shList) []string {
	var out []string
	for _, p := range list.pipelines {
		for _, c := range p.cmds {
			switch {
			case c.group != nil:
				out = append(out, "("+strings.Join(programs(c.group), " ")+")")
			case c.loopVar != "":
				out = append(out, "for:"+c.loopVar)
			case len(c.words) > 0:
				out = append(out, c.words[0].literalText())
			case len(c.assigns) > 0:
				out = append(out, c.assigns[0].name+"=")
			}
		}
	}
	return out
}

func TestParseShellStructure(t *testing.T) {
	cases := map[string]string{
		"a; b && c || d | e":                                                    "a b c d e",
		"FOO=1 BAR=2 cmd arg":                                                   "cmd",
		"x=1; y=$(date)":                                                        "x= y=",
		"( cd d && make ) > out.log 2>&1":                                       "(cd make)",
		"{ a; b; } | c":                                                         "(a b) c",
		"if a; then b; elif c; then d; else e; fi":                              "a b c d e",
		"while read -r f; do rm \"$f\"; done < <(find . -type f)":               "read rm",
		"for f in a b; do echo \"$f\"; done":                                    "for:f echo",
		"for ((i=0; i<3; i++)); do echo $i; done":                               "echo",
		"case \"$x\" in a|b) one ;; .env.!(example)) two ;; *) three ;; esac":   ": (one) (two) (three)",
		"f() { a; }; f":                                                         "(a) f",
		"function g { b; }\ng":                                                  "(b) g",
		"[[ -f x && $a == b ]] && echo ok":                                      "[[ echo",
		"arr=(a b c); args+=(-H \"$h\"); run \"${arr[@]}\"":                     "arr= args= run",
		"cat <<'EOF' > out\n$(rm x) `rm y`\nEOF\necho done":                     "cat echo",
		"cat <<-EOF\n\tbody\n\tEOF\necho done":                                  "cat echo",
		"echo \"a $(b \"c\" 'd') e\" 'f g' h\\ i":                               "echo",
		"a # comment ; b\nc":                                                    "a c",
		"echo \"$(cat <<'EOF'\nIt isn't loading: (\nEOF\n)\"":                   "echo",
		"echo \"$(echo ok # It's a comment with a \" and )\n)\"":                "echo",
		"echo \"$(cat <<-ONE <<'TWO'\n\tit's first\n\tONE\nsecond: (\nTWO\n)\"": "echo",
		"cmd 2>&1 >/dev/null </dev/null &>>log":                                 "cmd",
		"diff <(a) <(b)":                                                        "diff",
		"echo $((1 + 2)) ${x:-y} $1 $@ $'a\\nb'":                                "echo",
		"a \\\n  b":                                                             "a",
		"! grep -q x f":                                                         "grep",
		"time sleep 1":                                                          "sleep",
	}
	for src, want := range cases {
		list, ok := parseShell(src)
		if !ok {
			t.Errorf("parseShell(%q) failed", src)
			continue
		}
		if got := strings.Join(programs(list), " "); got != want {
			t.Errorf("parseShell(%q) programs = %q, want %q", src, got, want)
		}
	}
}

func TestParseShellRejectsUnbalancedInput(t *testing.T) {
	for _, src := range []string{"echo 'open", `echo "open`, "echo $(open", "echo `open", "a )", "( a", "{ a;", "case x in a) b", "cat >", "[[ a"} {
		if _, ok := parseShell(src); ok {
			t.Errorf("parseShell(%q) succeeded, want a parse failure", src)
		}
	}
}

func TestParseShellHeredocBodies(t *testing.T) {
	list, ok := parseShell("python3 - <<'PY' | tee log\nimport os\nPY\ncat <<EOF\nvalue $(date)\nEOF\n")
	if !ok {
		t.Fatal("parse failed")
	}
	first := list.pipelines[0].cmds[0].redirects[0]
	if first.body != "import os\n" || !first.literal {
		t.Errorf("quoted heredoc body = %q literal=%v", first.body, first.literal)
	}
	second := list.pipelines[1].cmds[0].redirects[0]
	if second.body != "value $(date)\n" || second.literal {
		t.Errorf("unquoted heredoc body = %q literal=%v", second.body, second.literal)
	}
}

func TestBraceExpand(t *testing.T) {
	cases := map[string]string{
		"a{b,c}d":                         "abd acd",
		"{x,y}{1,2}":                      "x1 x2 y1 y2",
		"plain":                           "plain",
		"{}":                              "{}",
		"{single}":                        "{single}",
		"pre{a,{b,c}}":                    "prea preb prec",
		"substrate-{baseline,other}.json": "substrate-baseline.json substrate-other.json",
	}
	for src, want := range cases {
		got := braceExpand(src)
		gotSet, wantSet := map[string]bool{}, map[string]bool{}
		for _, g := range got {
			gotSet[g] = true
		}
		for _, w := range strings.Fields(want) {
			wantSet[w] = true
		}
		if len(gotSet) != len(wantSet) {
			t.Errorf("braceExpand(%q) = %v, want %q", src, got, want)
			continue
		}
		for w := range wantSet {
			if !gotSet[w] {
				t.Errorf("braceExpand(%q) = %v, want %q", src, got, want)
			}
		}
	}
}
