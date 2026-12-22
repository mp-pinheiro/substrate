package gate

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/comments"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/slop"
)

const slopCeilingHelp = "Findings on unchanged text are recorded by substrate checkpoint or substrate baseline. Run substrate baseline before committing a configuration change that makes unchanged text count. An unrecorded switch or other count increase needs substrate baseline --accept-regression --reason <text>; introduced findings must be fixed."

type priorSlopFile struct {
	path, oid string
	data      []byte
	present   bool
	opaque    bool
}

func (in *slopGateInputs) priorSlop(ctx context.Context, rel, rename string, kind slop.Kind, content []byte) (priorSlopFile, error) {
	path := rel
	if rename != "" {
		path = rename
	}
	file, err := in.readPriorSlop(ctx, in.base, path, content)
	if err != nil {
		return file, err
	}
	if rename != "" && (!file.present || !in.policy.ScansRenameSource(rename, kind, file.data)) {
		return priorSlopFile{path: rel}, nil
	}
	return file, nil
}

func (in *slopGateInputs) readPriorSlop(ctx context.Context, base Base, path string, content []byte) (priorSlopFile, error) {
	data, found, err := base.ReadFile(ctx, path)
	file := priorSlopFile{path: path, data: data, present: found}
	if err != nil {
		return file, err
	}
	if ptr := parseLFSPointer(data); ptr.oid != "" {
		file.oid, file.opaque = ptr.oid, true
		if ptr.matches(content) {
			file.data, file.opaque = content, false
		} else if materialized, ok := in.localLFS(ctx, ptr); ok {
			file.data, file.opaque = materialized, false
		}
	}
	return file, nil
}

func (in *slopGateInputs) baseMetCeiling(ctx context.Context, kind slop.Kind, check, prefix, rel string, data []byte, before priorSlopFile, judgedCount int) (bool, error) {
	if !in.trustBase && before.present {
		if !in.samePolicies {
			judgedCount = -1
		}
		ok, err := fitsSlopCeiling(ctx, kind, check, prefix, before, in.policy, in.baseBaseline, judgedCount)
		if err != nil || !ok {
			return false, err
		}
	}
	if in.parent == nil {
		return true, nil
	}
	head := in.parent
	file, err := in.readPriorSlop(ctx, head.base, rel, data)
	if err != nil {
		return false, err
	}
	if !file.present && before.path != rel {
		file, err = in.readPriorSlop(ctx, head.base, before.path, data)
		if err != nil {
			return false, err
		}
	}
	return fitsSlopCeiling(ctx, kind, check, prefix, file, head.policy,
		func(context.Context) (*config.Baseline, error) { return head.baseline, nil }, -1)
}

func fitsSlopCeiling(ctx context.Context, kind slop.Kind, check, prefix string, file priorSlopFile, policy SlopPolicy,
	baseline func(context.Context) (*config.Baseline, error), count int,
) (bool, error) {
	if !file.present {
		return true, nil
	}
	cfg, lm := policy.previous, policy.priorMap
	if cfg == nil || file.opaque {
		return false, nil
	}
	if cfg.SlopCheckDisabled(check) || slop.Classify(cfg, lm, file.path, file.data) != kind {
		return true, nil
	}
	ledger, err := baseline(ctx)
	if err != nil {
		return false, err
	}
	key := prefix + file.path
	ceiling, err := ledger.Allowance(key)
	if err != nil {
		return false, fmt.Errorf("read the base ceiling for %s: %w", key, err)
	}
	if count < 0 {
		var scanner *comments.Scanner
		if kind == slop.KindSource {
			scanner = slop.NewScanner(cfg)
		}
		prior, err := slop.Scan(ctx, scanner, cfg, lm, file.path, kind, file.data)
		if err != nil {
			return false, fmt.Errorf("scan the base version of %s: %w", file.path, err)
		}
		count = blockCount(prior)
	}
	return count <= ceiling, nil
}

func (in *slopGateInputs) scanSlopFiles(ctx context.Context, root string, files []string, kind slop.Kind, collectMetrics bool) (int, []MetricRecord, string, error) {
	cfg, lm, base := in.cfg, in.lm, in.base
	strict := in.candidate.Tree != ""
	var blobs slopBlobs
	if strict {
		files = in.snapshot.paths
		defer blobs.close()
	} else {
		in.lfsChangesOnce.Do(func() { in.lfsChangesErr = in.readLocalLFSChanges(ctx, root, files) })
		if err := in.lfsChangesErr; err != nil {
			return 2, nil, err.Error(), nil
		}
		sort.Strings(files)
	}
	var excess, pathsBlocked []string
	if len(files) == 0 {
		return 0, nil, "", nil
	}
	var scanner, ownScanner, trackingScanner *comments.Scanner
	check, label, prefix, remedy := proseCheck, "prose", "prose:", "rewrite the new findings (compared with %s) in plain language."
	if kind == slop.KindSource {
		check, label, prefix = commentsCheck, "comment", "comments:"
		remedy = "remove the new findings (compared with %s) or move the fact into names or structure."
	}
	judgeEnabled := !cfg.SlopCheckDisabled(check)
	inspectOwn := !in.samePolicies && in.policy.previous != nil && !in.ownConfig.SlopCheckDisabled(check)
	inspectTracking := in.scansTracking(check)
	var trackConfig *config.Config
	var trackMap *config.LangMap
	if inspectTracking {
		trackConfig, trackMap = in.tracking.policy.Config, in.tracking.policy.LangMap
	}
	var findings []string
	var metrics []MetricRecord
	var rules map[string]slopMetricRule
	claims := func(rel string) (bool, bool, bool) {
		return judgeEnabled && couldScanSlopClaim(cfg, lm, rel, kind),
			inspectOwn && couldScanSlopClaim(in.ownConfig, in.ownMap, rel, kind),
			inspectTracking && couldScanSlopClaim(trackConfig, trackMap, rel, kind)
	}
	wanted := func(rel string) bool {
		judge, own, track := claims(rel)
		return judge || own || track
	}
	read := func(rel string) ([]byte, bool, error) {
		if !strict {
			return ReadWorktreeFile(root, rel)
		}
		data, err := blobs.read(ctx, in.candidate.git, in.snapshot.objects[rel])
		if err != nil {
			return nil, false, fmt.Errorf("read %q from %s: %w", rel, in.candidate.Description, err)
		}
		return data, true, nil
	}
	var batch slopBatch
	for i, rel := range files {
		if i%slopBatchFiles == 0 {
			batch = readSlopBatch(files[i:min(i+slopBatchFiles, len(files))], wanted, read)
			if kind == slop.KindSource && judgeEnabled {
				batch.prime(ctx, &scanner, cfg, lm)
			}
			if kind == slop.KindSource && inspectOwn {
				batch.prime(ctx, &ownScanner, in.ownConfig, in.ownMap)
			}
		}
		mayJudge, mayOwn, mayTrack := claims(rel)
		if !mayJudge && !mayOwn && !mayTrack {
			continue
		}
		source := batch[rel]
		data, err := source.data, source.err
		if err != nil {
			return 2, nil, err.Error(), nil
		}
		if !source.found {
			continue
		}
		in.renameOnce.Do(func() {
			if strict {
				in.renames, in.renameErr = base.treeRenames(ctx, in.candidate)
			} else {
				untracked := os.Getenv("SUBSTRATE_CHECKPOINT_CANDIDATE") == "1" || os.Getenv("SUBSTRATE_FILE_LIST") != ""
				in.renames, in.renameErr = base.WorktreeRenames(ctx, untracked)
			}
		})
		if in.renameErr != nil {
			return 2, nil, in.renameErr.Error(), nil
		}
		rename := in.renames[rel]
		ptr := parseLFSPointer(data)
		usesLFS := strict && ptr.oid != ""
		if !strict {
			usesLFS, err = in.willCommitLFSPointer(ctx, rel, data)
			if err != nil {
				return 2, nil, err.Error(), nil
			}
		}
		var before priorSlopFile
		if usesLFS || ptr.oid != "" || rename != "" || mayJudge && base.Tree != "" && canInheritSlopClaim(cfg, lm, rel, data) {
			before, err = in.priorSlop(ctx, rel, rename, kind, data)
			if err != nil {
				return 2, nil, err.Error(), nil
			}
		}
		opaque := ptr.oid != ""
		if opaque && !strict {
			if ptr.oid == before.oid && !before.opaque {
				data, opaque = before.data, false
			} else if materialized, found := in.localLFS(ctx, ptr); found {
				data, opaque = materialized, false
			}
		}
		var claimBase []byte
		if before.path == rel && !before.opaque {
			claimBase = before.data
		}
		judge := mayJudge && slop.ClassifyWithBase(cfg, lm, rel, data, claimBase) == kind
		own := mayOwn && slop.Classify(in.ownConfig, in.ownMap, rel, data) == kind
		if usesLFS && before.oid == "" && (judge || own || mayJudge && before.present && slop.Classify(cfg, lm, before.path, before.data) == kind) &&
			(in.policy.previous == nil || !in.policy.previous.Unscans(rel)) {
			pathsBlocked = append(pathsBlocked, fmt.Sprintf("%s: a scanned file cannot become a Git LFS pointer unless its path is already in the committed unscanned list", rel))
			continue
		}
		if !judge && !own && !mayTrack && !(opaque && mayJudge && hasSlopCeiling(in.baseline, prefix+rel)) {
			continue
		}
		var current slop.Result
		var count, ownCount int
		if !opaque && judge {
			current, err = scanSlopVersion(ctx, &scanner, cfg, lm, rel, kind, data, claimBase)
			if err != nil {
				return 2, nil, err.Error(), nil
			}
			count = blockCount(current)
		}
		if !opaque && own {
			result, err := scanSlopVersion(ctx, &ownScanner, in.ownConfig, in.ownMap, rel, kind, data, nil)
			if err != nil {
				return 2, nil, err.Error(), nil
			}
			ownCount = blockCount(result)
		}
		goal := max(count, ownCount)
		if before.path == "" {
			before.path = rel
			if base.Tree != "" && goal != 0 {
				before, err = in.priorSlop(ctx, rel, "", kind, data)
				if err != nil {
					return 2, nil, err.Error(), nil
				}
			}
		}
		key := prefix + rel
		allowance, hasAllowance, moveSource, err := in.slopAllowance(ctx, key, prefix+before.path)
		if err != nil {
			return 2, nil, err.Error(), nil
		}
		if !opaque && mayTrack && allowance > goal {
			floor, err := in.trackingCount(ctx, &trackingScanner, rel, kind, data)
			if err != nil {
				return 2, nil, err.Error(), nil
			}
			goal = max(goal, min(allowance, floor))
		}
		rule := slopMetricRule{source: moveSource, allowance: allowance, hasAllowance: hasAllowance}
		if opaque {
			rule.preserve = !strict && hasAllowance
		} else {
			if judge && collectMetrics {
				metrics = append(metrics, MetricRecord{Name: key, RawValue: strconv.AppendInt(nil, int64(count), 10), Dir: "lo"})
			}
			if (strict && goal > allowance) || (!in.writeBaseline && ownCount > allowance) {
				excess = append(excess, fmt.Sprintf("%s: %d (best %d)", key, goal, allowance))
			}
			if in.writeBaseline && goal > count {
				rule.writeCount = goal
				rule.preserve = !judge && !own && hasAllowance
			}
			rule.adopting = in.adoptBaseline && !hasAllowance
			if base.Tree == "" {
				if count > allowance && (in.hasBaseline || strict) && !rule.adopting && !in.acceptAll && !in.acceptKeys[key] {
					findings = appendSlopBlocks(findings, current)
				}
			} else if goal != 0 && before.opaque {
				pathsBlocked = append(pathsBlocked, fmt.Sprintf("%s: its previous version is a Git LFS object that is not available here, so new findings cannot be told apart from recorded ones; fetch the LFS objects (actions/checkout with lfs: true)", rel))
			} else if goal != 0 {
				var introduced slop.Introduction
				var beforeCount int
				if before.present && bytes.Equal(data, before.data) {
					beforeCount = count
					if before.path != rel {
						beforeCount = -1
					}
				} else if count != 0 {
					var prior slop.Result
					if before.present {
						prior, err = scanSlopVersion(ctx, &scanner, cfg, lm, before.path, kind, before.data, nil)
						if err != nil {
							return 2, nil, err.Error(), nil
						}
						beforeCount = blockCount(prior)
					}
					introduced = slop.Introduced(current, prior)
					findings = append(findings, introduced.Lines()...)
				}
				if !strict && goal > allowance && !rule.adopting && introduced.Empty() {
					rule.recordable, err = in.baseMetCeiling(ctx, kind, check, prefix, rel, data, before, beforeCount)
					if err != nil {
						return 2, nil, err.Error(), nil
					}
				}
			}
		}
		if rule.source != "" || rule.adopting || rule.recordable || rule.writeCount != 0 || rule.preserve {
			if rules == nil {
				rules = make(map[string]slopMetricRule)
			}
			rules[key] = rule
		}
	}
	in.metricRules[kind] = rules
	if len(findings)+len(pathsBlocked)+len(excess) == 0 {
		return 0, metrics, "", nil
	}
	if len(findings) != 0 {
		comparison := base.Description
		if comparison == "" {
			comparison = "the grandfathered allowance"
		}
		findings = append(findings, label+" gate: "+fmt.Sprintf(remedy, comparison))
	}
	if len(excess) != 0 {
		excess = append(excess, slopCeilingHelp)
	}
	return 1, metrics, strings.Join(append(append(findings, pathsBlocked...), excess...), "\n"), nil
}

func (in *slopGateInputs) trackingCount(ctx context.Context, scanner **comments.Scanner, name string, kind slop.Kind, data []byte) (int, error) {
	view := in.tracking
	cfg, lm := view.policy.Config, view.policy.LangMap
	var before []byte
	if canInheritSlopClaim(cfg, lm, name, data) {
		old, err := in.readPriorSlop(ctx, view.base, name, data)
		if err != nil {
			return 0, err
		}
		if !old.opaque {
			before = old.data
		}
	}
	if slop.ClassifyWithBase(cfg, lm, name, data, before) != kind {
		return 0, nil
	}
	result, err := scanSlopVersion(ctx, scanner, cfg, lm, name, kind, data, before)
	if err != nil {
		return 0, err
	}
	return blockCount(result), nil
}

func canInheritSlopClaim(cfg *config.Config, lm *config.LangMap, name string, data []byte) bool {
	return cfg.MayScanSource(lm, name) && slop.Classify(cfg, lm, name, data) != slop.KindSource
}

func scanSlopVersion(ctx context.Context, scanner **comments.Scanner, cfg *config.Config, lm *config.LangMap,
	path string, kind slop.Kind, data, before []byte,
) (slop.Result, error) {
	if kind == slop.KindSource && *scanner == nil {
		*scanner = slop.NewScanner(cfg)
	}
	result, err := slop.ScanWithBase(ctx, *scanner, cfg, lm, path, kind, data, before)
	if err != nil {
		return result, fmt.Errorf("scan %s: %w", path, err)
	}
	return result, nil
}

func appendSlopBlocks(lines []string, result slop.Result) []string {
	for _, f := range result.Comments.Findings {
		if f.Mode == config.ModeBlock {
			lines = append(lines, f.String())
		}
	}
	for _, f := range result.Prose.Findings {
		if f.Mode == config.ModeBlock {
			lines = append(lines, f.String())
		}
	}
	return lines
}
