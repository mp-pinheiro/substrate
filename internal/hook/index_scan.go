package hook

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/gate"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

func dispatchIndexScan(ctx context.Context, e env) (int, bool) {
	root := e.repoRoot
	version, _, err := indexContent(ctx, root, kitVersionPath)
	if err != nil {
		return finishSlopScan(err.Error()+"\n", ""), true
	}
	major := kitver.ParseMajor(string(version))
	if major < 1 {
		repo := &vcs.Repo{Root: root, Kind: vcs.KindGit}
		committed, _ := repo.BaseContent(ctx, kitVersionPath, "")
		major = kitver.ParseMajor(committed)
		if major < 1 {
			return 0, false
		}
	}
	if err := scanIndex(ctx, root, major); err != nil {
		return finishSlopScan(err.Error()+"\n", ""), true
	}
	return 0, true
}

func indexContent(ctx context.Context, root, rel string) ([]byte, bool, error) {
	res, err := xshell.RunInC(ctx, root, "git", "show", ":"+rel)
	if err != nil {
		return nil, false, fmt.Errorf("read index file %s: %w", rel, err)
	}
	if res.Code == 0 {
		return res.Stdout, true, nil
	}
	lookup, lookupErr := xshell.RunInC(ctx, root, "git", "--literal-pathspecs", "ls-files", "-z", "--cached", "--", rel)
	if lookupErr == nil && lookup.Code == 0 && len(lookup.Stdout) == 0 {
		return nil, false, nil
	}
	return nil, false, fmt.Errorf("read index file %s: %w", rel, xshell.Check(res, nil))
}

func scanIndex(ctx context.Context, root string, major int) error {
	configData, found, err := indexContent(ctx, root, "substrate.json")
	if err != nil {
		return err
	}
	if !found {
		return errors.New("comment gate: substrate.json is missing from the index")
	}
	cfg, err := config.ParseConfig("substrate.json", configData)
	if err != nil {
		return fmt.Errorf("comment gate: %w", err)
	}
	res, err := xshell.RunInC(ctx, root, "git", "diff", "--cached", "--raw", "-z", "--no-renames", "--diff-filter=AMT", "--")
	if err := xshell.Check(res, err); err != nil {
		return fmt.Errorf("list changed index files: %w", err)
	}
	var report strings.Builder
	for rest := string(res.Stdout); rest != ""; {
		meta, body, _ := strings.Cut(rest, "\x00")
		rel, remaining, ok := strings.Cut(body, "\x00")
		if !ok {
			return errors.New("invalid Git index diff record")
		}
		rest = remaining
		_, mode, _ := strings.Cut(meta, " ")
		if strings.HasPrefix(mode, "100") && cfg.Protects(rel) {
			fmt.Fprintf(&report, "Staged path %s is in protected_paths. Agents may not commit it. After reviewing it, the user can commit it with git commit --no-verify.\n", rel)
		}
	}
	var reportErr error
	if report.Len() != 0 {
		reportErr = errors.New(strings.TrimSpace(report.String()))
	}
	return errors.Join(reportErr, gate.CheckStagedSlop(ctx, root, major))
}
