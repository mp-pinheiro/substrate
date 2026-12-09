package verifier

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestVerifierPolicySuppressions(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{
		Profiles: []string{"typescript"},
		Scopes:   map[string]config.Scope{"restricted/": {Profiles: []string{"python"}}},
	}
	policy, err := Load(filepath.Join("..", "..", "profiles"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	path := "example.test.mts"
	code := `it.only("approved", () => {}); // gate:allow-skip` + "\n" +
		`void "gate:allow-skip";` + "\n" +
		`test("ordinary", () => {}); /* gate:allow-skip */` + "\n" +
		`it.skip("unapproved", () => {});`
	if err := os.WriteFile(filepath.Join(root, path), []byte(code), 0644); err != nil {
		t.Fatal(err)
	}
	paths := []string{path, "restricted/ignored.test.mts", "not-a-test.ts"}
	locations, err := policy.Scan(root, paths)
	if want := []Location{{path, 1, "it.only", true}, {path, 4, "it.skip", false}}; err != nil || !slices.Equal(locations, want) {
		t.Fatalf("locations: %v (%v), want %v", locations, err, want)
	}
	suppressions, err := policy.Suppressions(root, paths)
	if want := []Location{{path, 1, allowSkipMarker, true}, {path, 3, allowSkipMarker, false}}; err != nil || !slices.Equal(suppressions, want) {
		t.Fatalf("suppressions: %v (%v), want %v", suppressions, err, want)
	}
}
