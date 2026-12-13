package gate

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/mp-pinheiro/substrate/internal/comments"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/slop"
)

const proseCheck = "11-prose.sh"

type gateBaseKey struct{}

type slopGateInputs struct {
	base        Base
	cfg         *config.Config
	lm          *config.LangMap
	baseline    *config.Baseline
	hasBaseline bool
	once        sync.Once
	err         error
}

func (in *slopGateInputs) load(ctx context.Context, subDir string) error {
	in.once.Do(func() { in.err = in.read(ctx, subDir) })
	return in.err
}

func (in *slopGateInputs) read(ctx context.Context, subDir string) error {
	paths, err := config.DiscoverFromSubstrateDir(subDir)
	if err != nil {
		return fmt.Errorf("load gate inputs: %w", err)
	}
	cand, err := config.LoadConfig(paths.ConfigPath)
	if err != nil {
		return fmt.Errorf("load gate inputs: %w", err)
	}
	in.cfg, err = slop.BaseConfig(func(rel string) ([]byte, bool, error) {
		return in.base.ReadFile(ctx, rel)
	}, cand)
	if err != nil {
		return fmt.Errorf("load gate inputs: %w", err)
	}
	if err := in.cfg.PolicyErr(); err != nil {
		return fmt.Errorf("load gate inputs: substrate.json: %w", err)
	}
	in.lm, err = config.LoadLangMap(paths.LangMapPath)
	if err != nil {
		return fmt.Errorf("load gate inputs: %w", err)
	}
	in.baseline, err = config.LoadBaseline(paths.BaselinePath)
	if err != nil {
		return fmt.Errorf("load gate inputs: %w", err)
	}
	_, statErr := os.Stat(paths.BaselinePath)
	in.hasBaseline = statErr == nil
	return nil
}

func check11Prose(ctx context.Context, inventory []string, _ []byte, env map[string]string) (int, []MetricRecord, string, error) {
	return checkScopedSlop(ctx, inventory, slop.KindMarkdown, env)
}

func checkScopedSlop(ctx context.Context, files []string, kind slop.Kind, env map[string]string) (int, []MetricRecord, string, error) {
	root := env["REPO_ROOT"]
	in, resolved := ctx.Value(gateBaseKey{}).(*slopGateInputs)
	if !resolved {
		base, err := ResolveBase(ctx, root)
		if err != nil {
			return 2, nil, err.Error(), nil
		}
		in = &slopGateInputs{base: base}
	}
	if err := in.load(ctx, env["SUBSTRATE_DIR"]); err != nil {
		return 2, nil, err.Error(), nil
	}
	cfg, lm, base := in.cfg, in.lm, in.base
	if len(files) == 0 || kind == slop.KindMarkdown && len(cfg.ProseInclude()) == 0 {
		return 0, nil, "", nil
	}
	var scanner *comments.Scanner
	label, remedy := "prose", "rewrite the new findings (compared with %s) in plain language."
	if kind == slop.KindSource {
		scanner = slop.NewScanner(cfg)
		label, remedy = "comment", "remove the new findings (compared with %s) or move the fact into names or structure."
	}
	prefix := "prose:"
	if kind == slop.KindSource {
		prefix = "comments:"
	}
	var findings []string
	var metrics []MetricRecord
	for _, rel := range files {
		if kind == slop.KindMarkdown && !cfg.ProseGoverns(rel) || kind == slop.KindSource && cfg.Unscans(rel) {
			continue
		}
		content, err := os.ReadFile(filepath.Join(root, rel))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return 2, nil, err.Error(), nil
		}
		if slop.Classify(cfg, lm, rel, content) != kind {
			continue
		}
		current, err := slop.Scan(ctx, scanner, cfg, lm, rel, kind, content)
		if err != nil {
			return 2, nil, err.Error(), nil
		}
		count := blockCount(current)
		key := prefix + rel
		allowance, err := in.baseline.Allowance(key)
		if err != nil {
			return 2, nil, err.Error(), nil
		}
		metrics = append(metrics, MetricRecord{Name: key, RawValue: strconv.AppendInt(nil, int64(count), 10), Dir: "lo"})
		if count == 0 {
			continue
		}
		if in.hasBaseline && count > allowance {
			for _, f := range current.Comments.Findings {
				if f.Mode == config.ModeBlock {
					findings = append(findings, f.String())
				}
			}
			for _, f := range current.Prose.Findings {
				if f.Mode == config.ModeBlock {
					findings = append(findings, f.String())
				}
			}
			continue
		}
		if base.Tree == "" {
			continue
		}
		before, present, err := base.ReadFile(ctx, rel)
		if err != nil {
			return 2, nil, err.Error(), nil
		}
		if present && bytes.Equal(content, before) {
			continue
		}
		var prior slop.Result
		if present {
			prior, err = slop.Scan(ctx, scanner, cfg, lm, rel, kind, before)
			if err != nil {
				return 2, nil, err.Error(), nil
			}
		}
		findings = append(findings, slop.Introduced(current, prior).Lines()...)
	}
	if len(findings) == 0 {
		return 0, metrics, "", nil
	}
	sort.Strings(findings)
	comparison := base.Description
	if comparison == "" {
		comparison = "the grandfathered allowance"
	}
	findings = append(findings, label+" gate: "+fmt.Sprintf(remedy, comparison))
	return 1, metrics, strings.Join(findings, "\n"), nil
}

func blockCount(scan slop.Result) int {
	var count int
	for _, f := range scan.Comments.Findings {
		if f.Mode == config.ModeBlock {
			count++
		}
	}
	for _, f := range scan.Prose.Findings {
		if f.Mode == config.ModeBlock {
			count++
		}
	}
	return count
}
