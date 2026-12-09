package comments

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func markerFixture(t *testing.T) (*config.LangMap, string) {
	t.Helper()
	lm, err := config.LoadLangMap(filepath.Join("testdata", "langmap.json"))
	if err != nil {
		t.Fatalf("load fixture langmap: %v", err)
	}
	content, err := os.ReadFile(filepath.Join("testdata", "markers.txt"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "markers.yml"), content, 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return lm, root
}

func findingLines(t *testing.T, scoped bool) []int {
	t.Helper()
	lm, root := markerFixture(t)
	scanner := NewScanner(&config.Config{})
	scanner.Scoped = scoped
	findings, err := scanner.ScanFiles(context.Background(), lm, []string{filepath.Join(root, "markers.yml")})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	lines := make([]int, 0, len(findings))
	for _, f := range findings {
		lines = append(lines, f.Line)
	}
	return lines
}

func TestAnyMarkerExemptsOnZeroKit(t *testing.T) {
	if got, want := findingLines(t, false), []int{5}; !slices.Equal(got, want) {
		t.Fatalf("finding lines = %v, want %v", got, want)
	}
}

func TestOtherRuleMarkerDoesNotExemptNarrationOnOneKit(t *testing.T) {
	if got, want := findingLines(t, true), []int{1, 5}; !slices.Equal(got, want) {
		t.Fatalf("finding lines = %v, want %v", got, want)
	}
}

func TestMarkersReportsUnusedCommentMarker(t *testing.T) {
	lm, root := markerFixture(t)
	scanner := NewScanner(&config.Config{})
	scanner.Scoped = true
	report, err := scanner.Markers(context.Background(), lm, root, []string{"markers.yml"}, false)
	if err != nil {
		t.Fatalf("markers: %v", err)
	}
	markers := report.Markers
	type row struct {
		line   int
		kind   string
		unused bool
	}
	want := []row{{1, "direct-install", false}, {2, "direct-install", false}, {3, "comment", false}, {4, "comment", true}}
	if len(markers) != len(want) {
		t.Fatalf("markers = %+v, want %d rows", markers, len(want))
	}
	for i, m := range markers {
		if got := (row{m.Line, m.Kind, m.Unused}); got != want[i] || m.Name != "markers.yml" {
			t.Errorf("marker %d = %+v, want %+v in markers.yml", i, m, want[i])
		}
	}
}
