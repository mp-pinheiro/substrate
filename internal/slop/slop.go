package slop

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/comments"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/prose"
)

type Kind int

const (
	KindNone Kind = iota
	KindSource
	KindMarkdown
)

type Result struct {
	Kind      Kind
	Name      string
	Comments  comments.FileScan
	Prose     prose.FileScan
	Generated Marker
	lines     []string
}

type Introduction struct {
	Comments []comments.Finding
	Prose    []prose.Finding
}

func Classify(cfg *config.Config, lm *config.LangMap, rel string, content []byte) Kind {
	return ClassifyWithBase(cfg, lm, rel, content, nil)
}

func ClassifyWithBase(cfg *config.Config, lm *config.LangMap, rel string, content, before []byte) Kind {
	if cfg.Unscans(rel) {
		return KindNone
	}
	if entry, ok := cfg.ScopedEntryForChange(lm, rel, content, before); ok && (entry.Mode == "exempt" || config.IsSourceMode(entry.Mode, true)) {
		return KindSource
	}
	if cfg.ProseGoverns(rel) {
		return KindMarkdown
	}
	return KindNone
}

func NewScanner(cfg *config.Config) *comments.Scanner {
	s := comments.NewScanner(cfg)
	s.Scoped = true
	s.DocCheck = func(doc comments.DocSpan) []comments.Finding {
		var out []comments.Finding
		for _, f := range prose.CheckText("", doc.Text, prose.DocComment, cfg) {
			out = append(out, comments.Finding{
				Line: doc.TextLine + max(f.Line, 1) - 1,
				Rule: "prose/" + f.Pack + ": " + f.Rule,
				Text: f.Text,
				Mode: f.Mode,
			})
		}
		return out
	}
	return s
}

func Scan(ctx context.Context, s *comments.Scanner, cfg *config.Config, lm *config.LangMap, rel string, kind Kind, content []byte) (Result, error) {
	return ScanWithBase(ctx, s, cfg, lm, rel, kind, content, nil)
}

func ScanWithBase(ctx context.Context, s *comments.Scanner, cfg *config.Config, lm *config.LangMap, rel string, kind Kind, content, before []byte) (Result, error) {
	r := Result{Kind: kind, Name: rel}
	switch kind {
	case KindSource:
		fs, err := s.ScanWithBase(ctx, lm, rel, content, before)
		if err != nil {
			return r, fmt.Errorf("scan %s: %w", rel, err)
		}
		return sourceResult(fs, content), nil
	case KindMarkdown:
		r.Prose = prose.ScanMarkdown(rel, content, cfg)
		r.lines = strings.Split(string(content), "\n")
	}
	return r, nil
}

func ScanSourcePair(ctx context.Context, s *comments.Scanner, lm *config.LangMap, name string, before, after, claimBase []byte) (Result, Result, error) {
	base, current, err := s.ScanPair(ctx, lm, name, before, after, claimBase)
	if err != nil {
		r := Result{Kind: KindSource, Name: name}
		return r, r, fmt.Errorf("scan %s: %w", name, err)
	}
	return sourceResult(base, before), sourceResult(current, after), nil
}

func sourceResult(fs comments.FileScan, content []byte) Result {
	r := Result{Kind: KindSource, Name: fs.Name, Comments: fs}
	if line := fs.GeneratedLine; line != 0 {
		r.Generated = generatedMarker(content, line)
	}
	return r
}

func Introduced(current, base Result) Introduction {
	return Introduction{
		Comments: comments.Introduced(current.Comments, base.Comments),
		Prose:    prose.Introduced(current.Prose, base.Prose),
	}
}

func (i Introduction) Empty() bool {
	return len(i.Comments) == 0 && len(i.Prose) == 0
}

func (i Introduction) Lines() []string {
	type diagnostic struct {
		path string
		line int
		text string
	}
	n := len(i.Comments) + len(i.Prose)
	if n == 0 {
		return []string{}
	}
	if n == 1 {
		if len(i.Comments) == 1 {
			return []string{i.Comments[0].String()}
		}
		return []string{i.Prose[0].String()}
	}
	rows := make([]diagnostic, 0, n)
	for _, f := range i.Comments {
		rows = append(rows, diagnostic{f.Name, f.Line, f.String()})
	}
	for _, f := range i.Prose {
		rows = append(rows, diagnostic{f.Name, f.Line, f.String()})
	}
	slices.SortFunc(rows, func(a, b diagnostic) int {
		if byPath := cmp.Compare(a.path, b.path); byPath != 0 {
			return byPath
		}
		if byLine := cmp.Compare(a.line, b.line); byLine != 0 {
			return byLine
		}
		return cmp.Compare(a.text, b.text)
	})
	out := make([]string, n)
	for i, row := range rows {
		out[i] = row.text
	}
	return out
}

type Marker struct {
	Token string
	Line  int
	Text  string
}

func NewMarkers(current, base Result) []Marker {
	var out []Marker
	for _, m := range comments.NewMarkers(current.Comments, base.Comments) {
		out = append(out, Marker{Token: m.Kind, Line: m.Line, Text: strings.TrimSpace(m.Text)})
	}
	for _, line := range prose.NewMarkers(current.Prose, base.Prose) {
		text := ""
		if line >= 1 && line <= len(current.lines) {
			text = strings.TrimSpace(current.lines[line-1])
		}
		out = append(out, Marker{Token: "gate:allow-prose", Line: line, Text: text})
	}
	return out
}

func NewGeneratedHeader(current, base Result) (Marker, bool) {
	if current.Generated.Line == 0 || base.Generated.Line != 0 {
		return Marker{}, false
	}
	return current.Generated, true
}

func generatedMarker(content []byte, line int) Marker {
	for n := 1; n < line; n++ {
		_, content, _ = bytes.Cut(content, []byte{'\n'})
	}
	text, _, _ := bytes.Cut(content, []byte{'\n'})
	return Marker{Token: "generated-file header", Line: line, Text: string(bytes.TrimSpace(text))}
}

func BaseConfig(read func(rel string) ([]byte, bool, error), cand *config.Config) (*config.Config, error) {
	data, ok, err := read("substrate.json")
	if err != nil {
		return nil, fmt.Errorf("read base substrate.json: %w", err)
	}
	if !ok {
		return cand, nil
	}
	base, err := config.ParseConfig("substrate.json", data)
	if err != nil {
		return cand.WithInvalidBase(err), nil
	}
	return config.Stricter(base, cand), nil
}
