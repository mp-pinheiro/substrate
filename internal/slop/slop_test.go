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
	if len(got) != 1 || got[0].Token != "gate:allow-comment" || got[0].Line != 2 || !strings.Contains(got[0].Text, "keeps the fallback path") {
		t.Fatalf("comment markers %+v", got)
	}
	doc := "# Guide\n\nThe tool reads the file.\n"
	markedDoc := doc + "\nThe parser keeps the input order. <!-- gate:allow-prose -->\n"
	got = NewMarkers(scan(t, cfg, lm, "docs/guide.md", markedDoc), scan(t, cfg, lm, "docs/guide.md", doc))
	if len(got) != 1 || got[0].Token != "gate:allow-prose" || got[0].Line != 5 || !strings.HasPrefix(got[0].Text, "The parser keeps") {
		t.Fatalf("prose markers %+v", got)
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
}

func TestBaseConfigRecoversInvalidCommittedPolicy(t *testing.T) {
	cand, _ := fixture(t, `{"comment":{"policy":"directives"}}`)
	for _, committed := range []string{`{`, `{"comment":{"policy":"intent","task_format":"("}}`} {
		got, err := BaseConfig(func(string) ([]byte, bool, error) {
			return []byte(committed), true, nil
		}, cand)
		if err != nil || got.PolicyErr() != nil || !got.Directives() {
			t.Errorf("valid repair of %q: config = %+v, err = %v", committed, got, err)
		}
	}
	broken, _ := fixture(t, `{"comment":{"policy":"directives","task_format":"("}}`)
	got, err := BaseConfig(func(string) ([]byte, bool, error) {
		return []byte(`{"comment":{"policy":"intent"}}`), true, nil
	}, broken)
	if err == nil && got.PolicyErr() == nil {
		t.Error("an invalid candidate must still fail closed")
	}
}

func TestDocProseFindingUsesSourceLine(t *testing.T) {
	cfg, _ := fixture(t, `{}`)
	lm, err := config.ParseLangMap("langmap.json", []byte(`{".js":{"mode":"line","markers":["//"],"block":[["/*","*/"]]}}`), 1)
	if err != nil {
		t.Fatal(err)
	}
	content := "/**\n *\n * The log cites oaicite here.\n */\nfunction start() { return 1 }\n"
	findings := scan(t, cfg, lm, "lib.js", content).Comments.Findings
	if len(findings) != 1 || findings[0].Line != 3 || !strings.HasPrefix(findings[0].Rule, "prose/artifacts:") {
		t.Fatalf("doc prose findings = %v, want artifact on lib.js:3", findings)
	}
}
