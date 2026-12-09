package advisory

import (
	"context"
	"os/exec"
	"testing"
)

func TestProfileFunctions(t *testing.T) {
	if _, err := exec.LookPath("ast-grep"); err != nil {
		t.Skip("ast-grep is not installed")
	}
	for _, test := range []struct{ lang, name, code string }{
		{"go", "helper", "package p\nfunc helper() { if a { if b { work() } } }"},
		{"typescript", "helper", "const helper = (x: boolean) => { if (x) { if (y) work(); } };"},
		{"tsx", "helper", "function helper() { if (x) { if (y) return <div/>; } }"},
		{"javascript", "Helper.run", "class Helper { run() { if (x) { if (y) work(); } } }"},
		{"python", "Helper.run", "class Helper:\n def run(self):\n  if x:\n   if y: work()\n"},
		{"bash", "helper", "helper() { if a; then if b; then work; fi; fi; }\n"},
		{"cpp", "Helper::run", "int Helper::run() { if (x) { if (y) return work(); } return 0; }"},
		{"lua", "Helper:run", "function Helper:run() if x then if y then work() end end end"},
	} {
		t.Run(test.lang, func(t *testing.T) {
			p := &parseInput{lang: test.lang, data: []byte(test.code)}
			parseAll(context.Background(), []*parseInput{p}, false)
			if p.err != nil {
				t.Fatal(p.err)
			}
			if len(p.functions) != 1 || p.functions[0].Name != test.name || p.functions[0].Score != 3 {
				t.Fatalf("expected nested branches in %s to score 3: %+v", test.name, p.functions)
			}
		})
	}
}

func TestTypeScriptCloneWithInsertedStatement(t *testing.T) {
	if _, err := exec.LookPath("ast-grep"); err != nil {
		t.Skip("ast-grep is not installed")
	}
	p := &parseInput{lang: "typescript", data: []byte(`
function compute(raw: number) {
 const value = clean(raw, 1);
 const adjusted = combine(value, 2);
 const threshold = validate(adjusted, 3);
 return publish(threshold, true);
}
function copied(raw: number) {
 const incoming = clean(raw, 1);
 const transformed = combine(incoming, 2);
 inspect(transformed);
 const limit = validate(transformed, 3);
 return publish(limit, true);
}
function looksRelated(raw: number) {
 const response = prepare(raw, 1);
 const slower = recalculate(response, 2);
 const maximum = revoke(slower, 3);
 return discard(maximum, true);
}
`)}
	parseAll(context.Background(), []*parseInput{p}, true)
	if p.err != nil {
		t.Fatal(p.err)
	}
	var functions []cloneFunction
	for _, fn := range p.functions {
		functions = append(functions, cloneFunction{source{lang: p.lang}, fn})
	}
	pairs := nearPairs(functions)
	if len(pairs) != 1 || functions[pairs[0].left].Name != "compute" || functions[pairs[0].right].Name != "copied" {
		t.Fatalf("expected only the copied helper, got %+v (functions %v)", pairs, p.functions)
	}
}

func TestGoCloneResolvesLocalAndOuterNames(t *testing.T) {
	functions, err := parseGo([]byte(`package fixture
import "example.invalid/external"

func first(raw int) string {
	const initial = 1
	value := external.Clean(raw, initial)
	adjusted := combine(value, 2)
	threshold := validate(adjusted, 3)
	return publish(threshold, true)
}
func edited(input int) string {
	const starting = 1
	incoming := external.Clean(input, starting)
	transformed := combine(incoming, 2)
	inspect(transformed)
	limit := validate(transformed, 3)
	return publish(limit, true)
}
func lookalike(input int) string {
	const starting = 1
	incoming := external.Prepare(input, starting)
	transformed := recoverValue(incoming, 2)
	limit := remove(transformed, 3)
	return revoke(limit, true)
}
`), true)
	if err != nil {
		t.Fatal(err)
	}
	clones := make([]cloneFunction, 0, len(functions))
	for _, fn := range functions {
		clones = append(clones, cloneFunction{source{lang: "go"}, fn})
	}
	pairs := nearPairs(clones)
	if len(pairs) != 1 || clones[pairs[0].left].Name != "first" || clones[pairs[0].right].Name != "edited" {
		t.Fatalf("expected only the locally renamed pair, got %+v", pairs)
	}
}

func TestGoRecursionUsesBinding(t *testing.T) {
	functions, err := parseGo([]byte(`package fixture
func recursive(n int) int {
	if n == 0 { return n }
	return recursive(n - 1)
}
func outer(n int) int {
	outer := func(n int) int { return n }
	return outer(n - 1)
}
type tree struct{}
func (x tree) descend(n int) int {
	if n == 0 { return n }
	return x.descend(n - 1)
}
`), false)
	if err != nil {
		t.Fatal(err)
	}
	scores := make(map[string]int, len(functions))
	for _, fn := range functions {
		scores[fn.Name] = fn.Score
	}
	if len(scores) != 3 || scores["recursive"] != 2 || scores["outer"] != 0 || scores["tree.descend"] != 2 {
		t.Fatalf("incorrect recursion complexity: %v", scores)
	}
}
