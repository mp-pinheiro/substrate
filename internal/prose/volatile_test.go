package prose

import (
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestVolatileBoundaries(t *testing.T) {
	cfg := strictConfig()
	clean := []string{
		"Install version 1.2.3 of the tool.",
		"The cluster uses x86-64 nodes in us-east-1.",
		"The 1st entry and the 2nd entry match.",
		"Read https://example.com/src/main.go:12 for the source.",
		"Set `timeoutMs: 5000` in the settings.",
		"The checksum is `sha256:4b8f0c2d9e1a7b3c5d6e8f0a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6e7f8a9b0c`.",
		"The request carries the id 550e8400-e29b-41d4-a716-446655440000.",
		"| Setting | Default |\n| - | - |\n| `timeout` | 5000 ms |\n| `budget` | 17 checks |",
	}
	for _, text := range clean {
		if found := scan(text, cfg).Findings; len(found) != 0 {
			t.Errorf("%q: unexpected findings %v", text, found)
		}
	}
	table := scan("| Setting | Source |\n| - | - |\n| `timeout` | `core/audit.sh:212` |", cfg).Findings
	if !hasFinding(table, "volatile", "line-reference") || table[0].Text != "core/audit.sh:212" {
		t.Errorf("table code span reference: %v", table)
	}
}

func TestDocumentPacksSkipOtherContexts(t *testing.T) {
	cfg := strictConfig()
	for _, ctx := range []Context{CommitMessage, DocComment} {
		text := "perf(gate): cut the warm run to 5.7s\n\nThe gate currently runs 17 checks, see core/audit.sh:212 and 0c609f243954."
		if found := CheckText("", text, ctx, cfg); len(found) != 0 {
			t.Errorf("context %d: unexpected findings %v", ctx, found)
		}
	}
}

func TestDocumentPacksAreAdvisoryByDefault(t *testing.T) {
	found := scan("The gate currently runs 17 checks in 5.7s, see core/audit.sh:212 at 0c609f243954.", &config.Config{}).Findings
	if len(found) == 0 {
		t.Fatal("no findings")
	}
	for _, f := range found {
		if f.Mode != config.ModeAdvisory {
			t.Errorf("default mode for %s/%s is %v", f.Pack, f.Rule, f.Mode)
		}
	}
	blocked := scan("The gate runs 17 checks.", &config.Config{Prose: config.ProsePolicy{Block: []string{"volatile"}}}).Findings
	if len(blocked) != 1 || blocked[0].Mode != config.ModeBlock {
		t.Errorf("prose.block did not block the volatile pack: %v", blocked)
	}
}
