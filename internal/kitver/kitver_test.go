package kitver

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseMajor(t *testing.T) {
	cases := map[string]int{
		"0.4.7\n":                  0,
		"1.0.0\n":                  1,
		"1.0.0-nightly.20261208\n": 1,
		"12.3.4":                   12,
		"2\n":                      2,
		"1.0.0\n0.4.7\n":           1,
		"":                         0,
		"\n1.0.0\n":                0,
		"v1.0.0":                   0,
		" 1.0.0":                   0,
		"-1.0.0":                   0,
		"1x.0.0":                   0,
		"99999999999999999999.0.0": 0,
	}
	for version, want := range cases {
		if got := ParseMajor(version); got != want {
			t.Errorf("ParseMajor(%q) = %d, want %d", version, got, want)
		}
	}
}

func TestMajorReadsVendoredVersion(t *testing.T) {
	root := t.TempDir()
	if got := Major(root); got != 0 {
		t.Fatalf("Major without a vendored kit = %d, want 0", got)
	}
	if err := os.MkdirAll(filepath.Join(root, ".substrate"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".substrate", "VERSION"), []byte("1.2.3\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := Major(root); got != 1 {
		t.Fatalf("Major = %d, want 1", got)
	}
}
