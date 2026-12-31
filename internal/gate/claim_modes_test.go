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
	t.Setenv("GITHUB_EVENT_NAME", "")
	t.Setenv("GITHUB_EVENT_PATH", "")
	for _, tc := range []struct {
		version string
		strict  bool
	}{
		{version: "0.4.7"},
		{version: "1.0.0", strict: true},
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
			write("prose.md", "# now we check the result\n\n# Details\n")
			write("exempt.json", "{\n\"x\": 1\n}\n")
			inventoryLines := []string{"exempt.json", "prose.md", "source.yml"}
			inventory := write("inventory", strings.Join(inventoryLines, "\n")+"\n")
			const oldEntries = `".yml":{"mode":"line","profile":"base","markers":["#"]},".json":{"mode":"exempt","profile":"base"}`
			const docsEntry = `,".md":{"mode":"owned","profile":"docs","owner":"publication","markers":["#"]}`
			langmap := write(".substrate/langmap.json", `{`+oldEntries+docsEntry+`}`)
			path, err := BuildClaims(root, langmap, cfg, inventory, "")
			if err != nil {
				t.Fatal(err)
			}
			defer os.Remove(path)
			claims, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !claimedPaths(claims)["prose.md"] {
				t.Fatal("Markdown claim missing from the table")
			}
			if !strings.Contains(string(claims), `"owner":"publication"`) {
				t.Fatalf("claim lost explicit owner: %s", claims)
			}
			lm, err := config.LoadLangMap(langmap)
			if err != nil {
				t.Fatal(err)
			}
			if entry, ok := lm.EntryForExt(".md"); !ok || tc.strict && entry.Owner != "publication" {
				t.Fatalf("resolved Markdown claim = %+v (present %t)", entry, ok)
			}
			env := map[string]string{"SUBSTRATE_DIR": vendor, "REPO_ROOT": root, "CONFIG": cfg}
			_, _, detail, err := check30Budgets(context.Background(), inventoryLines, claims, env)
			if err != nil || !strings.Contains(detail, "source.yml (2)") || strings.Contains(detail, "prose.md (3)") == tc.strict || strings.Contains(detail, "exempt.json") {
				t.Fatalf("source budget: %q, %v", detail, err)
			}
			_, metrics, _, err := check10Comments(context.Background(), inventoryLines, claims, env)
			if err != nil {
				t.Fatal(err)
			}
			seenSource, seenProse := false, false
			for _, metric := range metrics {
				if metric.Name == "comments:prose.md" {
					seenProse = true
					if string(metric.RawValue) != "1" {
						t.Fatalf("legacy-mode comment finding count = %s, want 1", metric.RawValue)
					}
				}
				seenSource = seenSource || metric.Name == "comments:source.yml"
			}
			if seenProse == tc.strict {
				t.Fatalf("Markdown scanned = %t for kit %s", seenProse, tc.version)
			}
			if !seenSource {
				t.Fatal("line-mode source did not enter generic comment ratchet")
			}
			for _, malformed := range []string{
				`{".unreferenced":{"mode":"ownd"}}`,
				`{"__shebang__":[{"match":["example"],"entry":{"mode":"ownd"}}]}`,
			} {
				write(".substrate/langmap.json", malformed)
				table, gateErr := BuildClaims(root, langmap, cfg, inventory, "")
				if table != "" {
					os.Remove(table)
				}
				_, resolverErr := config.LoadLangMap(langmap)
				for _, err := range []error{gateErr, resolverErr} {
					if tc.strict && (err == nil || !strings.Contains(err.Error(), `invalid claim mode "ownd"`)) || !tc.strict && err != nil {
						t.Fatalf("unused claim in %s, kit %s: %v", malformed, tc.version, err)
					}
				}
			}
			for _, malformed := range []string{`{".unused":42}`, `{"__shebang__":[{"match":["example"],"entry":false}]}`, `{"__shebang__":"invalid"}`} {
				write(".substrate/langmap.json", malformed)
				table, err := BuildClaims(root, langmap, cfg, inventory, "")
				if table != "" {
					os.Remove(table)
				}
				if (err != nil) != tc.strict {
					t.Fatalf("malformed gate entry in %s, kit %s: %v", malformed, tc.version, err)
				}
				if _, err := config.LoadLangMap(langmap); err == nil {
					t.Fatalf("comment resolver accepted malformed entry: %s", malformed)
				}
			}
		})
	}
}
