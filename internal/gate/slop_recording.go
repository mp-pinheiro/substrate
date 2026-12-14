package gate

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
)

type slopReference struct {
	base     Base
	policy   SlopPolicy
	baseline *config.Baseline
}

func (in *slopGateInputs) loadRecordingBases(ctx context.Context, root string) error {
	if in.adoptBaseline && in.baseHasConfig {
		baseline, err := in.baseBaseline(ctx)
		if err != nil {
			return err
		}
		in.adoptBaseline = baseline == nil
	}

	if source := os.Getenv("SUBSTRATE_SLOP_SOURCE_ROOT"); source != "" {
		root = source
	}
	git, err := comparisonGit(ctx, root)
	if err != nil {
		return err
	}
	if os.Getenv("SUBSTRATE_DEPENDENCY_BASE") != "" || os.Getenv("SUBSTRATE_CHECKPOINT_CANDIDATE") == "1" {
		tracking, err := git.localBase(ctx)
		if err != nil {
			return fmt.Errorf("resolve the tracking base for ceiling writes: %w", err)
		}
		if tracking.Tree != "" && tracking.Tree != in.base.Tree && !tracking.localFallback {
			p, err := LoadSlopPolicy(func(rel string) ([]byte, bool, error) {
				return tracking.ReadFile(ctx, rel)
			}, in.ownConfig, in.ownMap, in.kitMajor)
			if err != nil {
				return fmt.Errorf("read the tracking policy for ceiling writes: %w", err)
			}
			if !sameSlopSettings(p.previous, p.priorMap, in.policy.previous, in.policy.priorMap) {
				in.tracking = &slopReference{base: tracking, policy: p}
			}
		}
		return nil
	}
	if in.base.Tree == "" || in.base.localFallback {
		return nil
	}
	parent, err := git.workingParent(ctx)
	if err != nil {
		return fmt.Errorf("resolve the working copy's parent for ceiling writes: %w", err)
	}
	if parent.Tree == "" || parent.Tree == in.base.Tree {
		return nil
	}
	hasPolicy := false
	p, err := LoadSlopPolicy(func(rel string) ([]byte, bool, error) {
		data, found, err := parent.ReadFile(ctx, rel)
		if rel == "substrate.json" {
			hasPolicy = found
		}
		return data, found, err
	}, in.ownConfig, in.ownMap, in.kitMajor)
	if err != nil {
		return fmt.Errorf("read the working copy parent's policy: %w", err)
	}
	ledger, err := readSlopBaseline(ctx, parent)
	if err != nil {
		return err
	}
	in.adoptBaseline = in.adoptBaseline && (!hasPolicy || ledger == nil)
	in.parent = &slopReference{base: parent, policy: p, baseline: ledger}
	return nil
}

func readSlopBaseline(ctx context.Context, base Base) (*config.Baseline, error) {
	data, found, err := base.ReadFile(ctx, "substrate-baseline.json")
	if err != nil || !found {
		return nil, err
	}
	baseline, err := config.ParseBaseline("committed substrate-baseline.json", data)
	if err != nil {
		return nil, fmt.Errorf("read the committed baseline: %w", err)
	}
	return baseline, nil
}

func (g baseGit) workingParent(ctx context.Context) (Base, error) {
	ref := "HEAD"
	if g.jj {
		parents, err := JJWorkingParents(ctx, g.root)
		if err != nil || len(parents) == 0 || strings.Trim(parents[0], "0") == "" {
			return Base{}, err
		}
		ref = parents[0]
	}
	id, err := g.resolve(ctx, ref, "commit")
	if err != nil || id == "" {
		return Base{}, err
	}
	return g.tree(ctx, id, "the working copy's parent")
}

func (in *slopGateInputs) scansTracking(name string) bool {
	return in.tracking != nil && !in.tracking.policy.Config.SlopCheckDisabled(name)
}
