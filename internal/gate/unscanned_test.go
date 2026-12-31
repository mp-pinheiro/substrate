package gate

import "testing"

func TestUnscannedPathsMatch(t *testing.T) {
	paths := newUnscannedPaths([]string{
		"docs/a.md", `notes/\*.txt`, "src/[ab].js", "assets/*", "*.lock", "gen/**/*.go", "one/*.css", "bad/[",
	})
	for name, want := range map[string]bool{
		"docs/a.md":        true,
		"docs/a.mdx":       false,
		"sub/docs/a.md":    false,
		"notes/*.txt":      true,
		"notes/a.txt":      false,
		`notes/\*.txt`:     false,
		"src/a.js":         true,
		"src/[ab].js":      false,
		"src/sub/a.js":     false,
		"assets/deep/x.js": true,
		"deep/yarn.lock":   true,
		"gen/a.go":         true,
		"gen/x/y/a.go":     true,
		"gen/a.ts":         false,
		"one/a.css":        true,
		"one/two/a.css":    false,
		"bad/[":            false,
	} {
		if got := paths.match(name); got != want {
			t.Errorf("match(%q) = %v, want %v", name, got, want)
		}
	}
}
