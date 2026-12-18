package gate

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDataValidityAcceptsToolDefinedJSONC(t *testing.T) {
	const commented = "{\n  /* note */ \"files\": [\"a.ts\",],\n  // trailing\n  \"compilerOptions\": {\"strict\": true,},\n}\n"
	for _, tc := range []struct {
		name, path, content string
		wantRC              int
	}{
		{name: "tsconfig comments and trailing commas", path: "tsconfig.json", content: commented},
		{name: "nested tsconfig variant", path: "app/tsconfig.build.json", content: commented},
		{name: "jsconfig", path: "jsconfig.json", content: commented},
		{name: "vscode settings", path: ".vscode/settings.json", content: commented},
		{name: "devcontainer", path: ".devcontainer/devcontainer.json", content: commented},
		{name: "comment markers inside strings", path: "tsconfig.json", content: `{"a": "http://x/*y*/", "b": "q\"//,}"}`},
		{name: "hyphenated tsconfig name", path: "tsconfig-build.json", content: commented},
		{name: "byte order mark", path: "tsconfig.json", content: "\xEF\xBB\xBF// c\r\n{\"compilerOptions\": {},}"},
		{name: "plain json stays strict", path: "package.json", content: commented, wantRC: 1},
		{name: "leading comma in object", path: "tsconfig.json", content: `{,}`, wantRC: 1},
		{name: "leading comma in array", path: "tsconfig.json", content: `{"files": [,]}`, wantRC: 1},
		{name: "comma after colon", path: "tsconfig.json", content: `{"a":,}`, wantRC: 1},
		{name: "unterminated block comment", path: "tsconfig.json", content: "{\"a\": 1 /* open", wantRC: 1},
		{name: "unterminated string", path: "tsconfig.json", content: "{\"a\": \"open}", wantRC: 1},
		{name: "comma without value", path: "tsconfig.json", content: `{"a": [1,,]}`, wantRC: 1},
		{name: "invalid jsonc body", path: "tsconfig.json", content: "{\"a\": 1 // ok\n \"b\": 2}", wantRC: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			full := filepath.Join(root, tc.path)
			if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(tc.content), 0644); err != nil {
				t.Fatal(err)
			}
			env := map[string]string{"REPO_ROOT": root, "CONFIG": filepath.Join(root, "substrate.json")}
			rc, _, out, err := check40DataValidity(context.Background(), []string{tc.path}, nil, env)
			if err != nil || rc != tc.wantRC {
				t.Fatalf("exit = %d, want %d: %q %v", rc, tc.wantRC, out, err)
			}
		})
	}
}
