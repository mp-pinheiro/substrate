package gate

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"sync"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/logx"
	"github.com/mp-pinheiro/substrate/internal/slop"
)

const proseCheck = "11-prose.sh"

type gateBaseKey struct{}

type slopGateInputs struct {
	base           Base
	candidate      Base
	snapshot       slopTree
	kitMajor       int
	cfg            *config.Config
	lm             *config.LangMap
	baseline       *config.Baseline
	hasBaseline    bool
	ownConfig      *config.Config
	ownMap         *config.LangMap
	samePolicies   bool
	baseHasConfig  bool
	trustBase      bool
	writeBaseline  bool
	adoptBaseline  bool
	acceptAll      bool
	acceptKeys     map[string]bool
	policy         SlopPolicy
	metricRules    [slop.KindMarkdown + 1]map[string]slopMetricRule
	baseCapsOnce   sync.Once
	baseCaps       *config.Baseline
	baseCapsErr    error
	parent         *slopReference
	tracking       *slopReference
	once           sync.Once
	renameOnce     sync.Once
	lfsChangesOnce sync.Once
	lfsChangesErr  error
	lfsHead        Base
	lfsPaths       map[string]lfsPathState
	renames        map[string]string
	renameErr      error
	lfsOnce        sync.Once
	lfsDirs        []string
	err            error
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
	read := func(path, rel string) ([]byte, bool, error) {
		if in.candidate.Tree != "" {
			return in.candidate.ReadFile(ctx, rel)
		}
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, fmt.Errorf("read %s: %w", rel, err)
		}
		return data, true, nil
	}
	configData, present, err := read(paths.ConfigPath, "substrate.json")
	if err != nil {
		return fmt.Errorf("load gate inputs: %w", err)
	}
	if !present {
		return fmt.Errorf("load gate inputs: substrate.json is missing")
	}
	cand, err := config.ParseConfig(paths.ConfigPath, configData)
	if err != nil {
		return fmt.Errorf("load gate inputs: %w", err)
	}
	langData, present, err := read(paths.LangMapPath, ".substrate/langmap.json")
	if err != nil {
		return fmt.Errorf("load gate inputs: %w", err)
	}
	if !present {
		return fmt.Errorf("load gate inputs: .substrate/langmap.json is missing")
	}
	lm, err := config.ParseLangMap(paths.LangMapPath, langData, in.kitMajor)
	if err != nil {
		return fmt.Errorf("load gate inputs: %w", err)
	}
	in.ownConfig, in.ownMap = cand, lm
	in.policy, err = LoadSlopPolicy(func(rel string) ([]byte, bool, error) {
		before, found, err := in.base.ReadFile(ctx, rel)
		if rel == "substrate.json" {
			in.baseHasConfig = found
		}
		return before, found, err
	}, cand, lm, in.kitMajor)
	if err != nil {
		return fmt.Errorf("load gate inputs: %w", err)
	}
	in.samePolicies = sameSlopSettings(in.policy.previous, in.policy.priorMap, cand, lm)
	in.cfg, in.lm = in.policy.Config, in.policy.LangMap
	if in.policy.Warning != nil {
		logx.Err().Warnf("%v", in.policy.Warning)
	}
	data, present, err := read(paths.BaselinePath, "substrate-baseline.json")
	if err != nil {
		return fmt.Errorf("load gate inputs: %w", err)
	}
	in.hasBaseline = present
	if present {
		in.baseline, err = config.ParseBaseline(paths.BaselinePath, data)
		if err != nil {
			return fmt.Errorf("load gate inputs: %w", err)
		}
	}
	if in.writeBaseline {
		if err := in.loadRecordingBases(ctx, paths.RepoRoot); err != nil {
			return err
		}
	}
	if in.candidate.Tree != "" {
		in.snapshot, err = readSlopTree(ctx, in.candidate)
	}
	return err
}

func sameSlopSettings(left *config.Config, leftMap *config.LangMap, right *config.Config, rightMap *config.LangMap) bool {
	if !reflect.DeepEqual(leftMap, rightMap) {
		return false
	}
	if left == nil || right == nil {
		return left == right
	}
	return left.PolicyName() == right.PolicyName() &&
		left.DocCommentsAllowed() == right.DocCommentsAllowed() &&
		sameSlopValues(left.Comment.Block, right.Comment.Block) &&
		sameSlopValues(left.CommentTags, right.CommentTags) &&
		sameSlopValues(left.Comment.TaskFormats, right.Comment.TaskFormats) &&
		left.Prose.Preset == right.Prose.Preset &&
		sameSlopValues(left.Prose.Block, right.Prose.Block) &&
		slices.Equal(left.Prose.Placeholders, right.Prose.Placeholders) &&
		sameSlopValues(left.ProseInclude(), right.ProseInclude()) &&
		sameSlopValues(left.Unscanned, right.Unscanned) &&
		maps.EqualFunc(left.Scopes, right.Scopes, func(a, b config.Scope) bool {
			return sameSlopValues(a.Profiles, b.Profiles)
		}) &&
		left.SlopCheckDisabled(commentsCheck) == right.SlopCheckDisabled(commentsCheck) &&
		left.SlopCheckDisabled(proseCheck) == right.SlopCheckDisabled(proseCheck)
}

func sameSlopValues(a, b []string) bool {
	if slices.Equal(a, b) {
		return true
	}
	for _, v := range a {
		if !slices.Contains(b, v) {
			return false
		}
	}
	for _, v := range b {
		if !slices.Contains(a, v) {
			return false
		}
	}
	return true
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
	if !present {
		return p, nil
	}
	p.previous, err = config.ParseConfig("substrate.json", data)
	if err == nil {
		err = p.previous.PolicyErr()
	}
	if err != nil {
		p.Config = cand.WithInvalidBase(err)
		p.Warning, p.previous = p.Config.BasePolicyErr(), nil
		return p, nil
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

func (in *slopGateInputs) baseBaseline(ctx context.Context) (*config.Baseline, error) {
	in.baseCapsOnce.Do(func() { in.baseCaps, in.baseCapsErr = readSlopBaseline(ctx, in.base) })
	return in.baseCaps, in.baseCapsErr
}

func (in *slopGateInputs) slopAllowance(ctx context.Context, key, source string) (int, bool, string, error) {
	baseline := in.baseline
	if in.candidate.Tree != "" || source == "" || source == key ||
		(!hasSlopCeiling(baseline, source) && hasSlopCeiling(baseline, key)) {
		source = ""
	} else {
		key = source
		if !hasSlopCeiling(baseline, key) {
			var err error
			baseline, err = in.baseBaseline(ctx)
			if err != nil {
				return 0, false, "", err
			}
		}
	}
	allowance, err := baseline.Allowance(key)
	if err != nil {
		return 0, false, "", fmt.Errorf("read grandfathered allowance: %w", err)
	}
	return allowance, hasSlopCeiling(baseline, key), source, nil
}

func hasSlopCeiling(b *config.Baseline, key string) bool {
	return b != nil && b.Metrics[key] != nil
}

func check11Prose(ctx context.Context, inventory []string, _ []byte, env map[string]string) (int, []MetricRecord, string, error) {
	return checkScopedSlop(ctx, inventory, slop.KindMarkdown, env)
}

func checkScopedSlop(ctx context.Context, files []string, kind slop.Kind, env map[string]string) (int, []MetricRecord, string, error) {
	root := env["REPO_ROOT"]
	in, resolved := ctx.Value(gateBaseKey{}).(*slopGateInputs)
	if !resolved {
		var err error
		in, err = resolveSlopGateInputs(ctx, root, kitver.Major(root))
		if err != nil {
			return 2, nil, err.Error(), nil
		}
		if in == nil {
			return 0, nil, "", nil
		}
	}
	if err := in.load(ctx, env["SUBSTRATE_DIR"]); err != nil {
		return 2, nil, err.Error(), nil
	}
	return in.scanSlopFiles(ctx, root, files, kind, true)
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
