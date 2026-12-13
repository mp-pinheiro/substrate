package slop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func fixture(t *testing.T, body string) (*config.Config, *config.LangMap) {
	t.Helper()
	cfg, err := config.ParseConfig("substrate.json", []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "langmap.json")
	if err := os.WriteFile(path, []byte(`{".sh": {"mode": "line", "markers": ["#"], "profile": "base"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	lm, err := config.LoadLangMap(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, lm
}

func scan(t *testing.T, cfg *config.Config, lm *config.LangMap, rel, content string) Result {
	t.Helper()
	r, err := Scan(context.Background(), NewScanner(cfg), cfg, lm, rel, Classify(cfg, lm, rel, []byte(content)), []byte(content))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestIntroducedJudgesOnlyNewText(t *testing.T) {
	cfg, lm := fixture(t, `{"profiles":["base"],"unscanned":["vendor/**"],"prose":{"include":["docs/**/*.md"]}}`)
	hash := "#"
	base := "echo start\n" + hash + " step 1 load the file\n" + "cat f\n"
	cur := base + hash + " step 2 print the file\n" + "cat g\n"
	if Classify(cfg, lm, "run.sh", []byte(cur)) != KindSource || Classify(cfg, lm, "vendor/run.sh", []byte(cur)) != KindNone {
		t.Fatal("source classification")
	}
	lines := Introduced(scan(t, cfg, lm, "run.sh", cur), scan(t, cfg, lm, "run.sh", base)).Lines()
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "run.sh:4: step-numbering:") {
		t.Fatalf("introduced %q", lines)
	}
	moved := "cat f\n" + hash + " step 1 load the file\n" + "echo start\n"
	if got := Introduced(scan(t, cfg, lm, "run.sh", moved), scan(t, cfg, lm, "run.sh", base)); !got.Empty() {
		t.Fatalf("a moved comment is not new: %q", got.Lines())
	}

	doc := "# Guide\n\nThe tool reads the file.\n"
	cite := doc + "\nThe parser keeps the order :contentReference[oaicite:1]{index=1} of the input.\n"
	if Classify(cfg, lm, "docs/guide.md", []byte(cite)) != KindMarkdown || Classify(cfg, lm, "README.md", []byte(cite)) != KindNone {
		t.Fatal("markdown classification")
	}
	lines = Introduced(scan(t, cfg, lm, "docs/guide.md", cite), scan(t, cfg, lm, "docs/guide.md", doc)).Lines()
	if len(lines) != 1 || !strings.Contains(lines[0], "prose/artifacts") {
		t.Fatalf("prose introduced %q", lines)
	}
}

func TestNewMarkersNameTheLine(t *testing.T) {
	cfg, lm := fixture(t, `{"profiles":["base"],"prose":{"include":["docs/**/*.md"]}}`)
	base := "echo start\n"
	marked := base + "cat g " + "#" + " gate:allow-comment keeps the fallback path\n"
	got := NewMarkers(scan(t, cfg, lm, "run.sh", marked), scan(t, cfg, lm, "run.sh", base))
	if len(got) != 1 || !strings.HasPrefix(got[0], "run.sh:2: ") {
		t.Fatalf("comment markers %q", got)
	}
	doc := "# Guide\n\nThe tool reads the file.\n"
	markedDoc := doc + "\nThe parser keeps the input order. <!-- gate:allow-prose -->\n"
	got = NewMarkers(scan(t, cfg, lm, "docs/guide.md", markedDoc), scan(t, cfg, lm, "docs/guide.md", doc))
	if len(got) != 1 || !strings.HasPrefix(got[0], "docs/guide.md:5: The parser keeps") {
		t.Fatalf("prose markers %q", got)
	}
}

func TestBaseConfigKeepsTheStricterPolicy(t *testing.T) {
	cand, _ := fixture(t, `{"comment":{"policy":"intent"}}`)
	got, err := BaseConfig(func(string) ([]byte, bool, error) {
		return []byte(`{"comment":{"policy":"directives"}}`), true, nil
	}, cand)
	if err != nil || !got.Directives() {
		t.Fatalf("stricter base policy lost: %v", err)
	}
	got, err = BaseConfig(func(string) ([]byte, bool, error) { return nil, false, nil }, cand)
	if err != nil || got != cand {
		t.Fatal("a base without substrate.json keeps the candidate config")
	}
	if _, err := BaseConfig(func(string) ([]byte, bool, error) { return []byte("{"), true, nil }, cand); err == nil {
		t.Fatal("an unparsable base config is an error")
	}
}
