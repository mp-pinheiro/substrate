package gate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnclaimedSourceChecksSelectedCodeowners(t *testing.T) {
	const active = ".github/CODEOWNERS"
	const fallback = "CODEOWNERS"
	const owners = "* maintainer@example.test\n"
	for _, tc := range []struct {
		name, version, enabled, content string
		wantRC                          int
		want                            string
		includeFallback                 bool
	}{
		{name: "selected policy", version: "1.0.0", enabled: "true", content: owners},
		{name: "lower priority still unclaimed", version: "1.0.0", enabled: "true", content: owners, includeFallback: true, wantRC: 1, want: "CODEOWNERS:"},
		{name: "missing policy", version: "1.0.0", enabled: "true", wantRC: 2, want: "missing CODEOWNERS"},
		{name: "invalid policy", version: "1.0.0", enabled: "true", content: "* @team/org\n", wantRC: 2, want: "no literal maintainer email owners"},
		{name: "opted out", version: "1.0.0", enabled: "false", content: owners, wantRC: 1, want: active + ":"},
		{name: "legacy kit", version: "0.4.7", enabled: "true", content: owners, wantRC: 1, want: active + ":"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			write := func(name, value string) string {
				t.Helper()
				path := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(value), 0644); err != nil {
					t.Fatal(err)
				}
				return path
			}
			write(".substrate/VERSION", tc.version+"\n")
			env := map[string]string{
				"REPO_ROOT": root,
				"CONFIG":    write("substrate.json", `{"codeowners_authors":`+tc.enabled+`}`),
				"LANGMAP":   write(".substrate/langmap.json", `{}`),
			}
			var inventory []string
			if tc.content != "" {
				write(active, tc.content)
				inventory = append(inventory, active)
			}
			if tc.includeFallback {
				write(fallback, owners)
				inventory = append(inventory, fallback)
			}
			rc, _, out, err := check05Unclaimed(context.Background(), inventory, nil, env)
			if rc != tc.wantRC {
				t.Fatalf("exit = %d, want %d: %s %v", rc, tc.wantRC, out, err)
			}
			if tc.wantRC == 2 {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("expected %q in author policy error: %v", tc.want, err)
				}
			} else if err != nil || !strings.HasPrefix(out, tc.want) {
				t.Fatalf("unexpected finding: %q %v", out, err)
			}
		})
	}
}
