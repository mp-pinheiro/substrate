package slop

import (
	"bytes"
	"context"
	"fmt"
	"sort"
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
	Kind     Kind
	Name     string
	Comments comments.FileScan
	Prose    prose.FileScan
	lines    []string
}

type Introduction struct {
	Comments []comments.Finding
	Prose    []prose.Finding
}

func Classify(cfg *config.Config, lm *config.LangMap, rel string, content []byte) Kind {
	if cfg.Unscans(rel) {
		return KindNone
	}
	var first string
	if bytes.HasPrefix(content, []byte("#!")) {
		line, _, _ := bytes.Cut(content, []byte{'\n'})
		first = string(line)
	}
	if entry, ok := cfg.ScopedEntryForSource(lm, rel, first); ok && (entry.Mode == "exempt" || config.IsSourceMode(entry.Mode, true)) {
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
	r := Result{Kind: kind, Name: rel}
	switch kind {
	case KindSource:
		fs, err := s.Scan(ctx, lm, rel, content)
		if err != nil {
			return r, fmt.Errorf("scan %s: %w", rel, err)
		}
		r.Comments = fs
	case KindMarkdown:
		r.Prose = prose.ScanMarkdown(rel, content, cfg)
		r.lines = strings.Split(string(content), "\n")
	}
	return r, nil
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
	out := make([]string, 0, len(i.Comments)+len(i.Prose))
	for _, f := range i.Comments {
		out = append(out, f.String())
	}
	for _, f := range i.Prose {
		out = append(out, f.String())
	}
	sort.Strings(out)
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
