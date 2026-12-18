package comments

import (
	"context"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestScanPairRestoresInvalidSourceBytes(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "typescript")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	const name = "two-versions.ts"
	const prior = qgSlash + " Preserve opaque byte \xff."
	const newLine = qgSlash + " Treat opaque byte \xfe as a label."
	before := "export const name = 'á';\n" + prior + "\n"
	after := "\n" + before + newLine + "\n"
	base, current, err := scanner.ScanPair(context.Background(), lm, name, []byte(before), []byte(after), nil)
	if err != nil || base.Malformed || current.Malformed {
		t.Fatalf("could not scan the two versions: %v; malformed before=%t after=%t", err, base.Malformed, current.Malformed)
	}
	if len(base.Findings) != 1 || base.Findings[0].Text != prior {
		t.Fatalf("the preimage did not retain its original bytes: %v", base.Findings)
	}
	findings := Introduced(current, base)
	if len(findings) != 1 || findings[0].Name != name || findings[0].Line != 4 || findings[0].Text != newLine {
		t.Fatalf("wanted the new finding at its original path, line and bytes: %v", findings)
	}
}
