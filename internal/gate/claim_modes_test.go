package gate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestClaimModeIsolation(t *testing.T) {
	for _, tc := range []struct {
		version string
		owned   bool
	}{
		{version: "0.4.7"},
		{version: "1.0.0", owned: true},
	} {
		t.Run(tc.version, func(t *testing.T) {
			root := t.TempDir()
			write := func(path, content string) string {
				t.Helper()
				path = filepath.Join(root, path)
				if err := os.WriteFile(path, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
				return path
			}
			vendor := filepath.Join(root, ".substrate")
			if err := os.Mkdir(vendor, 0700); err != nil {
				t.Fatal(err)
			}
			write(".substrate/VERSION", tc.version+"\n")
			cfg := write("substrate.json", `{"budgets":{"max_file_lines":1}}`)
			write("source.yml", "x: 1\ny: 2\n")
			write("prose.md", "# Heading\n\n# Details\n")
			write("exempt.json", "{\n\"x\": 1\n}\n")
			inventoryLines := []string{"exempt.json", "prose.md", "source.yml"}
			inventory := write("inventory", strings.Join(inventoryLines, "\n")+"\n")
			const oldEntries = `".yml":{"mode":"line","profile":"base","markers":["#"]},".json":{"mode":"exempt","profile":"base"}`
			const docsEntry = `,".md":{"mode":"owned","profile":"docs","owner":"publication"}`
			langmap := write(".substrate/langmap.json", `{`+oldEntries+docsEntry+`}`)
			if !tc.owned {
				if _, err := BuildClaims(root, langmap, cfg, inventory, ""); err == nil || !strings.Contains(err.Error(), "kit 1.x") {
					t.Fatalf("old kit accepted owned claim: %v", err)
				}
				if _, err := config.LoadLangMap(langmap); err == nil || !strings.Contains(err.Error(), "kit 1.x") {
					t.Fatalf("old comment resolver accepted owned claim: %v", err)
				}
				write(".substrate/langmap.json", `{`+oldEntries+`}`)
			}
			path, err := BuildClaims(root, langmap, cfg, inventory, "")
			if err != nil {
				t.Fatal(err)
			}
			defer os.Remove(path)
			claims, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := isClaimed(claims, "prose.md"); got != tc.owned {
				t.Fatalf("claimed prose = %t, want %t", got, tc.owned)
			}
			if tc.owned && !strings.Contains(string(claims), `"owner":"publication"`) {
				t.Fatalf("claim lost explicit owner: %s", claims)
			}
			env := map[string]string{"SUBSTRATE_DIR": vendor, "REPO_ROOT": root, "CONFIG": cfg}
			_, _, detail, err := check30Budgets(context.Background(), inventoryLines, claims, env)
			if err != nil || !strings.Contains(detail, "source.yml (2)") || strings.Contains(detail, "prose.md") || strings.Contains(detail, "exempt.json") {
				t.Fatalf("source budget: %q, %v", detail, err)
			}
			_, metrics, _, err := check10Comments(context.Background(), inventoryLines, claims, env)
			if err != nil {
				t.Fatal(err)
			}
			seenSource := false
			for _, metric := range metrics {
				if metric.Name == "comments:prose.md" {
					t.Fatal("prose entered generic comment ratchet")
				}
				seenSource = seenSource || metric.Name == "comments:source.yml"
			}
			if !seenSource {
				t.Fatal("line-mode source did not enter generic comment ratchet")
			}
			for _, malformed := range []string{
				`{".unreferenced":{"mode":"ownd"}}`,
				`{"__shebang__":[{"match":["example"],"entry":{"mode":"ownd"}}]}`,
			} {
				write(".substrate/langmap.json", malformed)
				if _, err := BuildClaims(root, langmap, cfg, inventory, ""); err == nil || !strings.Contains(err.Error(), `invalid claim mode "ownd"`) {
					t.Fatalf("invalid unused claim did not fail closed: %v", err)
				}
				if _, err := config.LoadLangMap(langmap); err == nil || !strings.Contains(err.Error(), `invalid claim mode "ownd"`) {
					t.Fatalf("invalid unused comment claim did not fail closed: %v", err)
				}
			}
		})
	}
}
