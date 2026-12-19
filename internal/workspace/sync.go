package workspace

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type syncResult struct {
	Path     string `json:"path"`
	Bookmark string `json:"bookmark"`
	Onto     string `json:"onto"`
	Status   string `json:"status"`
	Output   string `json:"output,omitempty"`
}

func (r repository) sync(ctx context.Context, registryMeta, onto string) (syncResult, error) {
	result := syncResult{Path: r.Root, Status: "blocked"}
	if r.own() {
		return result, errors.New("run workspace sync from a secondary checkout")
	}
	rec, err := r.recorded(registryMeta)
	if err != nil {
		return result, err
	}
	result.Bookmark = rec.Bookmark
	if err := r.requireBranch(ctx, rec.Bookmark); err != nil {
		return result, err
	}
	changes, err := r.LiteralChanges(ctx)
	if err != nil {
		return result, fmt.Errorf("inspect working-copy changes: %w", err)
	}
	if len(changes) != 0 {
		return result, errors.New("workspace has uncommitted changes; checkpoint or preserve them before syncing")
	}
	if err := r.fetch(ctx); err != nil {
		return result, err
	}
	trunk, err := r.trunk(ctx)
	if err != nil {
		return result, err
	}
	if trunk.inferred && rec.Bookmark == trunk.name {
		return result, fmt.Errorf("%s is the repository default branch and cannot be synced as a workspace lane", trunk.name)
	}
	destination := onto
	if onto == "" {
		onto = trunk.name
		destination = trunk.rev
	}
	result.Onto = onto
	rev, err := r.revision(ctx, destination)
	if err != nil {
		return result, err
	}
	bin, err := xshell.EngineBin()
	if err != nil {
		return result, fmt.Errorf("resolve engine for workspace sync: %w", err)
	}
	result.Output, err = r.rebase(ctx, trunk.rev, rev, bin)
	if err != nil {
		return result, err
	}
	env := []string{"REPO_ROOT=" + r.Root, "SUBSTRATE_DIR=" + filepath.Join(r.Root, ".substrate"), "SUBSTRATE_FILE_LIST="}
	resolved, err := xshell.RunInEnv(ctx, r.Root, env, bin, "baseline", "resolve", "--onto", rev)
	result.Output = strings.TrimSpace(result.Output + "\n" + string(resolved.Stdout) + string(resolved.Stderr))
	if err := xshell.ExitErr(resolved, err); err != nil {
		return result, fmt.Errorf("baseline resolution failed: %w", err)
	}
	gated, err := xshell.RunInEnv(ctx, r.Root, env, bin, "gate")
	result.Output = strings.TrimSpace(result.Output + "\n" + string(gated.Stdout) + string(gated.Stderr))
	if err := xshell.ExitErr(gated, err); err != nil {
		return result, fmt.Errorf("gate failed after sync: %w", err)
	}
	result.Status = "green"
	return result, nil
}

func (r repository) fetch(ctx context.Context) error {
	list := []string{"remote"}
	fetch := []string{"fetch", "--all"}
	if r.Kind == vcs.KindJJ {
		list = []string{"--ignore-working-copy", "git", "remote", "list"}
		fetch = []string{"git", "fetch", "--all-remotes"}
	}
	remotes, err := r.run(ctx, list...)
	if err != nil || remotes == "" {
		return err
	}
	_, err = r.run(ctx, fetch...)
	return err
}

func (r repository) rebase(ctx context.Context, trunk, onto, bin string) (string, error) {
	if r.Kind == vcs.KindGit {
		driver := "merge.substrate-baseline.driver='" + strings.ReplaceAll(bin, "'", "'\\''") + "' baseline merge %O %A %B %P"
		res, err := xshell.RunInC(ctx, r.Root, "git", "-c", driver, "rebase", "--merge", "--no-update-refs", "--onto", onto, trunk)
		out := strings.TrimSpace(string(res.Stdout) + string(res.Stderr))
		if err := xshell.ExitErr(res, err); err != nil {
			return out, fmt.Errorf("git rebase: %w", err)
		}
		return out, nil
	}
	selected := fmt.Sprintf("(%s | %s)..@", trunk, onto)
	shared, err := r.countJJ(ctx, fmt.Sprintf("(%s):: & (working_copies() ~ @)", selected))
	if err != nil {
		return "", err
	}
	if shared != 0 {
		return "", errors.New("the chain is shared by another jj workspace; sync that chain separately")
	}
	return r.run(ctx, "rebase", "--revisions="+selected, "--onto", onto)
}
