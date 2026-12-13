package comments_test

import (
	"context"
	"os/exec"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/slop"
)

func TestAllowedDocCommentsStillRunBlockingPacks(t *testing.T) {
	if _, err := exec.LookPath("ast-grep"); err != nil {
		if _, err := exec.LookPath("bunx"); err != nil {
			t.Skip("AST parser unavailable")
		}
	}
	cfg, err := config.ParseConfig("substrate.json", []byte(`{"comment":{"policy":"directives","doc_comments":"allowed"}}`))
	if err != nil {
		t.Fatal(err)
	}
	lm, err := config.ParseLangMap("langmap.json", []byte(`{".ts":{"mode":"ast","ast_lang":"typescript","markers":["//"],"block":[["/*","*/"]]}}`), 1)
	if err != nil {
		t.Fatal(err)
	}
	scanner := slop.NewScanner(cfg)
	scan := func(source string) slop.Result {
		t.Helper()
		got, err := slop.Scan(context.Background(), scanner, cfg, lm, "file.ts", slop.KindSource, []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	const before = "/**\n * Stable ordering is significant.\n"
	const after = " */\nconst value = 1;\n"
	base := scan(before + after)
	current := scan(before + " * See oaicite for the layout.\n" + after)
	got := slop.Introduced(current, base).Comments
	if len(got) != 1 || got[0].Line != 3 || got[0].Rule != "prose/artifacts: chat-citation" || got[0].Mode != config.ModeBlock {
		t.Errorf("expected a blocking artifact in the allowed doc comment, got %v", got)
	}
}
