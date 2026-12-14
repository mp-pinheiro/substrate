package hook

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/comments"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/gate"
	"github.com/mp-pinheiro/substrate/internal/slop"
)

type slopChecks struct {
	comments bool
	prose    bool
}

func enabledSlopChecks(cfg *config.Config) slopChecks {
	return slopChecks{
		comments: !cfg.SlopCheckDisabled("10-comments.sh"),
		prose:    !cfg.SlopCheckDisabled("11-prose.sh"),
	}
}

func (c slopChecks) runs(kind slop.Kind) bool {
	return kind == slop.KindSource && c.comments || kind == slop.KindMarkdown && c.prose
}

func needsPriorSourceClaim(cfg *config.Config, lm *config.LangMap, rel string, data []byte) bool {
	if cfg.Unscans(rel) || !cfg.MayScanSource(lm, rel) {
		return false
	}
	entry, ok := cfg.ScopedEntryForChange(lm, rel, data, nil)
	return !ok || !config.IsSourceMode(entry.Mode, true)
}

type scopedSlopScan struct {
	gate.SlopPolicy
	checks   slopChecks
	baseline *config.Baseline
	scanner  *comments.Scanner
	base     gate.Base
}

func newScopedSlopScan(ctx context.Context, cand *config.Config, lm *config.LangMap, baseline *config.Baseline, base gate.Base, major int) (*scopedSlopScan, error) {
	p, err := gate.LoadSlopPolicy(func(rel string) ([]byte, bool, error) {
		return base.ReadFile(ctx, rel)
	}, cand, lm, major)
	if err != nil {
		return nil, fmt.Errorf("comment gate: %w", err)
	}
	scan := &scopedSlopScan{SlopPolicy: p, checks: enabledSlopChecks(p.Config), baseline: baseline, base: base}
	if scan.checks.comments {
		scan.scanner = slop.NewScanner(p.Config)
	}
	return scan, nil
}

func (s *scopedSlopScan) check(ctx context.Context, report *strings.Builder, warnings *markerWarnings, rel, source string, data []byte) bool {
	priorPath := rel
	var before []byte
	var found bool
	var err error
	loaded := s.base.Tree != "" && source == rel && needsPriorSourceClaim(s.Config, s.LangMap, rel, data)
	if loaded {
		before, found, err = s.base.ReadFile(ctx, rel)
		if err != nil {
			report.WriteString(renderInfraFailureEntry(err))
			return false
		}
	}
	kind := slop.ClassifyWithBase(s.Config, s.LangMap, rel, data, before)
	if !s.checks.runs(kind) {
		return true
	}
	current, err := slop.ScanWithBase(ctx, s.scanner, s.Config, s.LangMap, rel, kind, data, before)
	if err != nil {
		report.WriteString(renderInfraFailureEntry(err))
		return false
	}
	label, metric := "comment", "comments:"
	if kind == slop.KindMarkdown {
		label, metric = "prose", "prose:"
	}
	generated := current.Generated.Line != 0
	hasMarkers := len(current.Comments.Markers)+len(current.Prose.Markers) != 0
	markers := warnings != nil && (generated || hasMarkers)
	var prior slop.Result
	if s.base.Tree != "" {
		hasBlocks := false
		for _, f := range current.Comments.Findings {
			hasBlocks = hasBlocks || f.Mode == config.ModeBlock
		}
		for _, f := range current.Prose.Findings {
			hasBlocks = hasBlocks || f.Mode == config.ModeBlock
		}
		if !hasBlocks && !markers {
			return true
		}
		if !loaded {
			priorPath, before, found, err = s.BeforeFile(ctx, s.base, rel, source, kind)
			if err != nil {
				report.WriteString(renderInfraFailureEntry(err))
				return false
			}
		}
		if found {
			if bytes.Equal(data, before) {
				return true
			}
			if generated && !hasMarkers {
				prior.Generated.Line, _ = comments.GeneratedHeader(priorPath, before)
			} else {
				prior, err = slop.Scan(ctx, s.scanner, s.Config, s.LangMap, priorPath, kind, before)
				if err != nil {
					report.WriteString(renderInfraFailureEntry(err))
					return false
				}
			}
		}
	}
	cacheable := true
	if markers {
		fresh := slop.NewMarkers(current, prior)
		if header, ok := slop.NewGeneratedHeader(current, prior); ok {
			fresh = append(fresh, header)
		}
		warnings.emit(rel, fresh)
		cacheable = len(fresh) == 0
	}
	if s.base.Tree == "" {
		allowance, err := s.baseline.Allowance(metric + source)
		if err != nil {
			fmt.Fprintln(report, err)
			return false
		}
		count := 0
		for _, f := range current.Comments.Findings {
			if f.Mode == config.ModeBlock {
				count++
			}
		}
		for _, f := range current.Prose.Findings {
			if f.Mode == config.ModeBlock {
				count++
			}
		}
		if count <= allowance {
			return cacheable
		}
		for _, f := range current.Comments.Findings {
			if f.Mode == config.ModeBlock {
				fmt.Fprintln(report, f.String())
			}
		}
		for _, f := range current.Prose.Findings {
			if f.Mode == config.ModeBlock {
				fmt.Fprintln(report, f.String())
			}
		}
		fmt.Fprintf(report, "%s ratchet: %s has %d finding(s), grandfathered allowance is %d.\n", label, rel, count, allowance)
		return false
	}
	introduced := slop.Introduced(current, prior)
	if introduced.Empty() {
		return cacheable
	}
	for _, line := range introduced.Lines() {
		fmt.Fprintln(report, line)
	}
	if kind == slop.KindMarkdown {
		report.WriteString("prose gate: rewrite the new findings (compared with the committed version) in plain language.\n")
	} else {
		report.WriteString("comment gate: remove the new findings (compared with the committed version) or move the fact into names or structure.\n")
	}
	return false
}
