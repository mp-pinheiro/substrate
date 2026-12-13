package comments

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func profileScanner(t *testing.T, profile string) (*Scanner, *config.LangMap, string) {
	t.Helper()
	scanner := NewScanner(&config.Config{})
	if len(scanner.sgArgs) == 0 {
		t.Skip("AST parser unavailable")
	}
	scanner.Scoped = true
	data, err := os.ReadFile(filepath.Join("..", "..", "profiles", profile, "profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Claims json.RawMessage `json:"claims"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	path := filepath.Join(root, "langmap.json")
	if err := os.WriteFile(path, manifest.Claims, 0o600); err != nil {
		t.Fatal(err)
	}
	lm, err := config.LoadLangMap(path)
	if err != nil {
		t.Fatal(err)
	}
	return scanner, lm, root
}

func TestCommentWhatVersusWhy(t *testing.T) {
	for _, profile := range []struct {
		name, ext, marker, statement string
	}{
		{"python", ".py", "#", "record = fetch_record()"},
		{"typescript", ".ts", "//", "const record = fetchRecord();"},
	} {
		t.Run(profile.name, func(t *testing.T) {
			scanner, lm, _ := profileScanner(t, profile.name)
			for _, fixture := range []struct {
				label, comment string
				restates       bool
			}{
				{"what", "Fetch the record", true},
				{"why", "Fetch the record because the cache can be stale after login", false},
			} {
				t.Run(fixture.label, func(t *testing.T) {
					source := profile.marker + " " + fixture.comment + "\n" + profile.statement + "\n"
					scan, err := scanner.Scan(context.Background(), lm, "sample"+profile.ext, []byte(source))
					findings := scan.Findings
					if err != nil {
						t.Fatal(err)
					}
					if fixture.restates && (len(findings) != 1 || findings[0].Rule != "restates-code" || findings[0].Line != 1) {
						t.Fatalf("what-comment findings: %v", findings)
					}
					if !fixture.restates && len(findings) != 0 {
						t.Fatalf("why-comment findings: %v", findings)
					}
				})
			}
		})
	}
}

func TestMultilineASTMarkers(t *testing.T) {
	scanner, lm, root := profileScanner(t, "typescript")
	const name = "sample.ts"
	source := strings.Join([]string{
		"/* Fetch the record", " * gate:allow-skip", " */", "const first = fetchRecord();",
		"/* Fetch the record gate:allow-comment", " * The handler uses the fallback key.", " */", "const second = fetchRecord();",
		"/* Records can be stale after login.", " * gate:allow-comment", " */", "const third = fetchRecord();",
		"const text = 'gate:allow-comment';",
	}, "\n") + "\n"
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	findings, err := scanner.ScanFiles(context.Background(), lm, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || findings[0].Line != 1 || findings[0].Rule != "restates-code" {
		t.Fatalf("only the block with a foreign marker should be flagged: %v", findings)
	}
	report, err := scanner.Markers(context.Background(), lm, root, []string{name}, false)
	if err != nil {
		t.Fatal(err)
	}
	want := []Marker{{Name: name, Line: 2, Kind: "skip"}, {Name: name, Line: 5, Kind: "comment"}, {Name: name, Line: 10, Kind: "comment", Unused: true}}
	if len(report.Markers) != len(want) {
		t.Fatalf("markers: %+v, want %+v", report.Markers, want)
	}
	for i := range want {
		if report.Markers[i] != want[i] {
			t.Fatalf("marker: %+v, want %+v", report.Markers[i], want[i])
		}
	}
}

func TestChangedProseBlockFinding(t *testing.T) {
	lm, err := config.LoadLangMap(filepath.Join("testdata", "langmap.json"))
	if err != nil {
		t.Fatal(err)
	}
	scanner := NewScanner(&config.Config{})
	scanner.Scoped = true
	prefix := "name: sample\n" + strings.Join([]string{"# custom layout", "# layered defaults", "# fixed order"}, "\n") + "\n"
	scan := func(body string) FileScan {
		t.Helper()
		result, err := scanner.Scan(context.Background(), lm, "sample.yml", []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	prior := scan(prefix + "# early policy\n")
	moved := scan("\n" + prefix + "# early policy\n")
	replaced := scan(prefix + "# late policy\n")
	if introduced := Introduced(moved, prior); len(introduced) != 0 {
		t.Fatalf("line move introduced findings: %v", introduced)
	}
	if introduced := Introduced(replaced, prior); len(introduced) != 1 || introduced[0].Rule != "prose-block" {
		t.Fatalf("prose replacement introduced %v, want one prose-block finding", introduced)
	}
}
