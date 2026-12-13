package gate

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/mp-pinheiro/substrate/internal/comments"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/logx"
	"github.com/mp-pinheiro/substrate/internal/slop"
)

const proseCheck = "11-prose.sh"

type gateBaseKey struct{}

type slopGateInputs struct {
	base          Base
	kitMajor      int
	cfg           *config.Config
	lm            *config.LangMap
	baseline      *config.Baseline
	hasBaseline   bool
	adoptBaseline bool
	acceptAll     bool
	acceptKeys    map[string]bool
	policy        SlopPolicy
	metricRules   [slop.KindMarkdown + 1]map[string]slopMetricRule
	baseCapsOnce  sync.Once
	baseCaps      *config.Baseline
	baseCapsErr   error
	once          sync.Once
	renameOnce    sync.Once
	renames       map[string]string
	renameErr     error
	err           error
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
	data, err := os.ReadFile(paths.LangMapPath)
	if err != nil {
		return fmt.Errorf("load gate inputs: %w", err)
	}
	lm, err := config.ParseLangMap(paths.LangMapPath, data, in.kitMajor)
	if err != nil {
		return fmt.Errorf("load gate inputs: %w", err)
	}
	in.policy, err = LoadSlopPolicy(func(rel string) ([]byte, bool, error) {
		return in.base.ReadFile(ctx, rel)
	}, cand, lm, in.kitMajor)
	if err != nil {
		return fmt.Errorf("load gate inputs: %w", err)
	}
	in.cfg, in.lm = in.policy.Config, in.policy.LangMap
	if in.policy.Warning != nil {
		logx.Err().Warnf("%v", in.policy.Warning)
	}
	in.baseline, err = config.LoadBaseline(paths.BaselinePath)
	if err != nil {
		return fmt.Errorf("load gate inputs: %w", err)
	}
	_, statErr := os.Stat(paths.BaselinePath)
	in.hasBaseline = statErr == nil
	return nil
}

type SlopPolicy struct {
	Config   *config.Config
	LangMap  *config.LangMap
	Warning  error
	previous *config.Config
	priorMap *config.LangMap
}

func LoadSlopPolicy(read func(string) ([]byte, bool, error), cand *config.Config, lm *config.LangMap, major int) (SlopPolicy, error) {
	p := SlopPolicy{Config: cand, LangMap: lm}
	if err := cand.PolicyErr(); err != nil {
		return p, fmt.Errorf("substrate.json: %w", err)
	}
	data, present, err := read("substrate.json")
	if err != nil {
		return p, err
	}
	if present {
		p.previous, err = config.ParseConfig("substrate.json", data)
		if err == nil {
			err = p.previous.PolicyErr()
		}
		if err != nil {
			p.Config = cand.WithInvalidBase(err)
			p.Warning, p.previous = p.Config.BasePolicyErr(), nil
			return p, nil
		}
	}
	data, present, err = read(".substrate/langmap.json")
	if err != nil {
		return p, err
	}
	if present {
		p.priorMap, err = config.ParseLangMap(".substrate/langmap.json", data, major)
		if err != nil {
			p.Warning = fmt.Errorf("committed .substrate/langmap.json is invalid: %w; using the candidate configuration", err)
			p.previous = nil
			return p, nil
		}
	}
	p.Config = config.Stricter(p.previous, cand)
	p.LangMap = config.StricterLangMap(p.priorMap, lm)
	return p, nil
}

func (p SlopPolicy) BeforeFile(ctx context.Context, base Base, rel, source string, kind slop.Kind) (string, []byte, bool, error) {
	if source == "" || source == rel {
		data, present, err := base.ReadFile(ctx, rel)
		return rel, data, present, err
	}
	data, present, err := base.ReadFile(ctx, source)
	if err != nil || !present || !p.ScansRenameSource(source, kind, data) {
		return rel, nil, false, err
	}
	return source, data, true, nil
}

func (p SlopPolicy) ScansRenameSource(rel string, kind slop.Kind, data []byte) bool {
	if p.previous == nil || p.priorMap == nil || slop.Classify(p.previous, p.priorMap, rel, data) != kind {
		return false
	}
	if kind != slop.KindSource {
		return true
	}
	var first string
	if bytes.HasPrefix(data, []byte("#!")) {
		line, _, _ := bytes.Cut(data, []byte{'\n'})
		first = string(line)
	}
	entry, ok := p.previous.ScopedEntryForSource(p.priorMap, rel, first)
	return ok && config.IsSourceMode(entry.Mode, true)
}

func (in *slopGateInputs) slopAllowance(ctx context.Context, key string, fromRename bool) (int, bool, error) {
	baseline := in.baseline
	_, present := baseline.Metrics[key]
	if fromRename && !present {
		in.baseCapsOnce.Do(func() {
			data, found, err := in.base.ReadFile(ctx, "substrate-baseline.json")
			if err == nil && found {
				in.baseCaps, err = config.ParseBaseline("committed substrate-baseline.json", data)
			}
			in.baseCapsErr = err
		})
		if in.baseCapsErr != nil {
			return 0, false, in.baseCapsErr
		}
		if in.baseCaps != nil {
			baseline = in.baseCaps
			_, present = baseline.Metrics[key]
		}
	}
	allowance, err := baseline.Allowance(key)
	if err != nil {
		return 0, false, fmt.Errorf("read grandfathered allowance: %w", err)
	}
	return allowance, present, nil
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
		in = &slopGateInputs{base: base, kitMajor: kitver.Major(root)}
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
	var rules map[string]slopMetricRule
	for _, rel := range files {
		if !couldScanSlopClaim(cfg, lm, rel, kind) {
			continue
		}
		content, present, err := ReadWorktreeFile(root, rel)
		if err != nil {
			return 2, nil, err.Error(), nil
		}
		if !present {
			continue
		}
		if slop.Classify(cfg, lm, rel, content) != kind {
			continue
		}
		current, err := slop.Scan(ctx, scanner, cfg, lm, rel, kind, content)
		if err != nil {
			return 2, nil, err.Error(), nil
		}
		in.renameOnce.Do(func() {
			includeUntracked := os.Getenv("SUBSTRATE_CHECKPOINT_CANDIDATE") == "1" || os.Getenv("SUBSTRATE_FILE_LIST") != ""
			in.renames, in.renameErr = base.WorktreeRenames(ctx, includeUntracked)
		})
		if in.renameErr != nil {
			return 2, nil, in.renameErr.Error(), nil
		}
		count := blockCount(current)
		source := rel
		var before []byte
		var presentBefore bool
		if renamed := in.renames[rel]; count != 0 || renamed != "" {
			source, before, presentBefore, err = in.policy.BeforeFile(ctx, base, rel, renamed, kind)
			if err != nil {
				return 2, nil, err.Error(), nil
			}
		}
		key := prefix + rel
		baselineKey := prefix + source
		followed := source != rel
		allowance, hasAllowance, err := in.slopAllowance(ctx, baselineKey, followed)
		if err != nil {
			return 2, nil, err.Error(), nil
		}
		adopting := in.adoptBaseline && base.Tree != "" && !hasAllowance
		if adopting || followed {
			if rules == nil {
				rules = make(map[string]slopMetricRule)
			}
			rule := slopMetricRule{adopting: adopting, allowance: allowance, hasAllowance: hasAllowance}
			if followed {
				rule.source = baselineKey
			}
			rules[key] = rule
		}
		if base.Tree == "" {
			if in.hasBaseline && count > allowance && !in.acceptAll && !in.acceptKeys[key] {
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
			}
		} else if count != 0 {
			var introduced slop.Introduction
			if !presentBefore || !bytes.Equal(content, before) {
				var prior slop.Result
				if presentBefore {
					prior, err = slop.Scan(ctx, scanner, cfg, lm, source, kind, before)
					if err != nil {
						return 2, nil, err.Error(), nil
					}
				}
				introduced = slop.Introduced(current, prior)
				findings = append(findings, introduced.Lines()...)
			}
			clamp := !adopting && (!base.localFallback || in.adoptBaseline)
			if n := len(introduced.Comments) + len(introduced.Prose); clamp && count > allowance && n < count-allowance {
				count = allowance + n
			}
		}
		metrics = append(metrics, MetricRecord{Name: key, RawValue: strconv.AppendInt(nil, int64(count), 10), Dir: "lo"})
	}
	in.metricRules[kind] = rules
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
