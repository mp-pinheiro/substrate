package maintenance

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/transaction"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/workspace"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

func OverlayWorktree(ctx context.Context, candidateDir string, dirtyPaths []string, manifest []string, base string, checkpoint bool, profiles []string, phase string) error {
	sourceRoot, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("overlay worktree: getwd: %w", err)
	}
	sourceRoot, err = filepath.EvalSymlinks(sourceRoot)
	if err != nil {
		return fmt.Errorf("overlay worktree: resolve source: %w", err)
	}

	kitRoot, err := resolveKitRoot()
	if err != nil {
		return fmt.Errorf("overlay worktree: kit root: %w", err)
	}
	kitRoot, err = filepath.EvalSymlinks(kitRoot)
	if err != nil {
		return fmt.Errorf("overlay worktree: resolve kit: %w", err)
	}

	if phase == "kit" && sourceRoot != kitRoot {
		return nil
	}

	for _, path := range dirtyPaths {
		switch phase {
		case "kit":
			if PathInManifest(path, manifest) {
				continue
			}
		case "seed":
			if !PathInManifest(path, manifest) {
				continue
			}
		default:
			return fmt.Errorf("overlay worktree: unknown phase %q", phase)
		}

		if err := validatePath(path); err != nil {
			return fmt.Errorf("overlay worktree: %w", err)
		}

		info, err := os.Lstat(path)
		if err != nil {
			if os.IsNotExist(err) {
				target := filepath.Join(candidateDir, path)
				_ = os.RemoveAll(target)
				continue
			}
			return fmt.Errorf("overlay worktree: stat %s: %w", path, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			continue
		}

		target := filepath.Join(candidateDir, path)
		if err := os.RemoveAll(target); err != nil {
			return fmt.Errorf("overlay worktree: remove %s: %w", path, err)
		}

		srcPath := filepath.Join(sourceRoot, path)
		if _, err := os.Stat(srcPath); err == nil {
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return fmt.Errorf("overlay worktree: mkdir %s: %w", filepath.Dir(path), err)
			}
			if err := xshell.Check(xshell.Run(ctx, "cp", "-a", srcPath, target)); err != nil {
				return fmt.Errorf("overlay worktree: cp %s: %w", path, err)
			}
		}
	}

	return nil
}

const dependencyBaseRef = "refs/substrate/dependency-base"

func PrepareCandidate(ctx context.Context, candidateDir, base, archive string, dirtyPaths, manifest []string, checkpoint bool, profiles []string) error {
	if err := os.MkdirAll(candidateDir, 0755); err != nil {
		return fmt.Errorf("prepare candidate: mkdir: %w", err)
	}

	comparison := ""
	if base != "" {
		res, err := xshell.Run(ctx, "git", "cat-file", "-e", base+"^{commit}")
		if err == nil && res.Code == 0 {
			if useVersionedParent(ctx, base) {
				root, err := os.Getwd()
				if err != nil {
					return fmt.Errorf("prepare candidate: get source root: %w", err)
				}
				if _, err := transaction.CheckoutCandidateParent(ctx, root, candidateDir, base); err != nil {
					return fmt.Errorf("prepare candidate: %w", err)
				}
				comparison = base
				if err := PreserveModes(candidateDir); err != nil {
					return fmt.Errorf("prepare candidate: %w", err)
				}
			} else {
				if err := xshell.Check(xshell.Run(ctx, "git", "archive", "--format=tar", "--output="+archive, base)); err != nil {
					return fmt.Errorf("prepare candidate: git archive %s: %w", base, err)
				}
				if err := xshell.Check(xshell.Run(ctx, "tar", "-xf", archive, "-C", candidateDir)); err != nil {
					return fmt.Errorf("prepare candidate: tar extract: %w", err)
				}
				if err := PreserveModes(candidateDir); err != nil {
					return fmt.Errorf("prepare candidate: %w", err)
				}
			}
		}
	}

	if comparison == "" {
		if err := xshell.Check(xshell.RunIn(ctx, candidateDir, "git", "init", "-q", "--initial-branch=main")); err != nil {
			return fmt.Errorf("prepare candidate: git init: %w", err)
		}
		if err := xshell.Check(xshell.RunIn(ctx, candidateDir, "git", "add", "-f", "-A")); err != nil {
			return fmt.Errorf("prepare candidate: stage dependency comparison tree: %w", err)
		}
		tree, err := xshell.RunIn(ctx, candidateDir, "git", "write-tree")
		if err := xshell.Check(tree, err); err != nil {
			return fmt.Errorf("prepare candidate: snapshot dependency comparison tree: %w", err)
		}
		comparison = strings.TrimSpace(string(tree.Stdout))
	}
	if err := xshell.Check(xshell.RunIn(ctx, candidateDir, "git", "update-ref", dependencyBaseRef, comparison)); err != nil {
		return fmt.Errorf("prepare candidate: retain dependency comparison tree: %w", err)
	}

	if err := OverlayWorktree(ctx, candidateDir, dirtyPaths, manifest, base, checkpoint, profiles, "kit"); err != nil {
		return fmt.Errorf("prepare candidate: %w", err)
	}

	gitSteps := []struct {
		args []string
	}{
		{[]string{"-C", candidateDir, "config", "user.name", "substrate-maintenance"}},
		{[]string{"-C", candidateDir, "config", "user.email", "substrate@localhost"}},
		{[]string{"-C", candidateDir, "add", "-f", "-A"}},
		{[]string{"-C", candidateDir, "commit", "-q", "--allow-empty", "-m", "chore: seed maintenance candidate"}},
		{[]string{"-C", candidateDir, "update-ref", "refs/remotes/substrate/maintenance-base", "HEAD"}},
	}
	for _, s := range gitSteps {
		if err := xshell.Check(xshell.Run(ctx, "git", s.args...)); err != nil {
			return fmt.Errorf("prepare candidate: git %s: %w", s.args[2], err)
		}
	}

	if err := OverlayWorktree(ctx, candidateDir, dirtyPaths, manifest, base, checkpoint, profiles, "seed"); err != nil {
		return fmt.Errorf("prepare candidate: %w", err)
	}

	return nil
}

func useVersionedParent(ctx context.Context, base string) bool {
	if revisionKitMajor(ctx, "", base) >= 1 {
		return true
	}
	kitRoot, err := resolveKitRoot()
	if err != nil {
		return false
	}
	data, err := os.ReadFile(filepath.Join(kitRoot, "VERSION"))
	return err == nil && kitver.ParseMajor(string(data)) >= 1
}

func revisionKitMajor(ctx context.Context, root, ref string) int {
	version, err := xshell.RunInC(ctx, root, "git", "show", ref+":.substrate/VERSION")
	if err != nil || version.Code != 0 {
		return 0
	}
	return kitver.ParseMajor(string(version.Stdout))
}

func RenderCandidate(ctx context.Context, candidateDir, renderHome, output string, c *Context) error {
	profilesCSV := strings.Join(c.Profiles, ",")

	var forceFlag []string
	if c.Force {
		forceFlag = []string{"--force"}
	}

	sourceRoot, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("render candidate: getwd: %w", err)
	}
	sourceRoot, err = filepath.EvalSymlinks(sourceRoot)
	if err != nil {
		return fmt.Errorf("render candidate: resolve source: %w", err)
	}

	kitRoot, err := resolveKitRoot()
	if err != nil {
		return fmt.Errorf("render candidate: kit root: %w", err)
	}
	kitRoot, err = filepath.EvalSymlinks(kitRoot)
	if err != nil {
		return fmt.Errorf("render candidate: resolve kit: %w", err)
	}

	var worktreeFlag []string
	if c.FromWorktree || sourceRoot == kitRoot {
		worktreeFlag = []string{"--from-worktree"}
	}

	substrateBin := filepath.Join(kitRoot, "bin", "substrate")

	var args []string
	if c.Operation == OpUpdate {
		args = append([]string{"__maintenance-render", "update", "--apply"}, forceFlag...)
		args = append(args, worktreeFlag...)
	} else {
		args = append([]string{"__maintenance-render", c.Operation, "--profile", profilesCSV, "--vcs", c.VCS}, forceFlag...)
		args = append(args, worktreeFlag...)
	}

	var defaultBranch string
	if c.Operation == OpInit || c.Operation == OpBootstrap {
		version, err := readKitVersion()
		if err != nil {
			return fmt.Errorf("render candidate: %w", err)
		}
		if kitver.ParseMajor(version) >= 1 {
			if defaultBranch, err = installerDefaultBranch(ctx, sourceRoot); err != nil {
				return fmt.Errorf("render candidate: %w", err)
			}
		}
	}
	renderEnv := []string{
		"HOME=" + renderHome,
		"SUBSTRATE_NO_USER_HARNESS=1",
		"SUBSTRATE_MAINTENANCE_RENDER=1",
		"SUBSTRATE_RENDER_VCS=" + c.VCS,
		"SUBSTRATE_RENDER_DEFAULT_BRANCH=" + defaultBranch,
	}
	res, runErr := xshell.RunInEnv(ctx, candidateDir, renderEnv, substrateBin, args...)
	combined := append(res.Stdout, res.Stderr...)
	if writeErr := os.WriteFile(output, combined, 0644); writeErr != nil {
		return fmt.Errorf("render candidate: write output: %w", writeErr)
	}
	if err := xshell.ExitErr(res, runErr); err != nil {
		return fmt.Errorf("render candidate: renderer: %w", err)
	}

	return nil
}

func installerDefaultBranch(ctx context.Context, root string) (string, error) {
	repo, err := vcs.Detect(root)
	if err != nil {
		return "", fmt.Errorf("detect repository: %w", err)
	}
	name, err := workspace.DefaultBranch(ctx, repo)
	if err != nil {
		return "", fmt.Errorf("resolve default branch: %w", err)
	}
	return name, nil
}

func GateCandidate(ctx context.Context, candidateDir, output, callerHome string, c *Context) (resultErr error) {
	major := kitver.Major(candidateDir)
	if c.Checkpoint && major >= 1 {
		if err := transaction.CheckMessage(candidateDir, c.Message); err != nil {
			return fmt.Errorf("checkpoint %w", err)
		}
	}
	if err := xshell.Check(xshell.Run(ctx, "git", "-C", candidateDir, "add", "-f", "-A")); err != nil {
		return fmt.Errorf("gate candidate: git add: %w", err)
	}
	sourceRoot, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("gate candidate: get source root: %w", err)
	}
	dependencyLinks, err := transaction.ProvisionCandidateDependencies(sourceRoot, candidateDir)
	if err != nil {
		return fmt.Errorf("gate candidate: provision dependencies: %w", err)
	}
	defer func() {
		if cleanupErr := transaction.CleanupCandidateDependencies(dependencyLinks); cleanupErr != nil && resultErr == nil {
			resultErr = fmt.Errorf("gate candidate: cleanup dependencies: %w", cleanupErr)
		}
	}()

	var acceptFlags []string
	if c.AcceptRegression != "" {
		acceptFlags = []string{"--accept-regression=" + c.AcceptRegression, "--reason=" + c.AcceptReason}
	}

	bin, err := xshell.EngineBin()
	if err != nil {
		return fmt.Errorf("gate candidate: %w", err)
	}
	baselinePath := filepath.Join(candidateDir, "substrate-baseline.json")

	gateEnv := []string{
		"HOME=" + callerHome,
		"SUBSTRATE_DEPENDENCY_BASE=" + dependencyBaseRef,
	}
	if major >= 1 || revisionKitMajor(ctx, candidateDir, dependencyBaseRef) >= 1 {
		gateEnv = append(gateEnv, "SUBSTRATE_MAINTENANCE_CANDIDATE=1", "SUBSTRATE_SLOP_SOURCE_ROOT="+sourceRoot,
			"SUBSTRATE_DEPENDENCY_TREE=", "SUBSTRATE_FILE_LIST=", "SUBSTRATE_CHECKPOINT_PATHS=", "GITHUB_EVENT_NAME=", "GITHUB_EVENT_PATH=")
	}
	runGate := func(args ...string) ([]byte, error) {
		res, err := xshell.RunInEnv(ctx, candidateDir, gateEnv, bin, append([]string{"gate"}, args...)...)
		combined := append(res.Stdout, res.Stderr...)
		if err = xshell.ExitErr(res, err); err != nil {
			return combined, fmt.Errorf("gate: %w", err)
		}
		return combined, nil
	}

	var combined []byte
	_, baselineErr := os.Stat(baselinePath)
	noBaseline := os.IsNotExist(baselineErr)

	if noBaseline {
		if c.AcceptBaseline {
			args := append([]string{"--update-baseline"}, acceptFlags...)
			out, err := runGate(args...)
			combined = append(combined, out...)
			if err != nil {
				_ = os.WriteFile(output, combined, 0644)
				return fmt.Errorf("gate candidate: update baseline: %w", err)
			}
		} else if c.Checkpoint {
			fmt.Fprintf(os.Stderr, "maintenance blocked: initial debt requires --accept-baseline\n")
			return fmt.Errorf("gate candidate: initial debt requires --accept-baseline")
		}
	} else if c.AcceptBaseline && major >= 1 {
		out, err := runGate("--update-baseline")
		combined = append(combined, out...)
		if err != nil {
			_ = os.WriteFile(output, combined, 0644)
			return fmt.Errorf("gate candidate: adopt verifier baseline: %w", err)
		}
	}

	if c.Checkpoint {
		_, baseErr := os.Stat(baselinePath)
		if baseErr == nil {
			tightenArgs := append([]string{"--tighten"}, acceptFlags...)
			out, err := runGate(tightenArgs...)
			combined = append(combined, out...)
			if err != nil {
				_ = os.WriteFile(output, combined, 0644)
				return fmt.Errorf("gate candidate: tighten: %w", err)
			}

			out, err = runGate()
			combined = append(combined, out...)
			if err != nil {
				_ = os.WriteFile(output, combined, 0644)
				return fmt.Errorf("gate candidate: gate: %w", err)
			}
		}
	} else if !noBaseline || c.AcceptBaseline {
		out, err := runGate(acceptFlags...)
		combined = append(combined, out...)
		if err != nil {
			_ = os.WriteFile(output, combined, 0644)
			return fmt.Errorf("gate candidate: gate: %w", err)
		}
	}

	if writeErr := os.WriteFile(output, combined, 0644); writeErr != nil {
		return fmt.Errorf("gate candidate: write output: %w", writeErr)
	}
	return nil
}

func CandidateChanges(ctx context.Context, candidateDir string, manifest []string) ([]string, []string, error) {
	if err := xshell.Check(xshell.Run(ctx, "git", "-C", candidateDir, "add", "-A")); err != nil {
		return nil, nil, fmt.Errorf("candidate changes: git add: %w", err)
	}
	managed := []string{"--literal-pathspecs", "-C", candidateDir, "add", "-f", "--"}
	flags := len(managed)
	for _, unit := range manifest {
		if _, err := os.Lstat(filepath.Join(candidateDir, unit)); unit != "" && err == nil {
			managed = append(managed, unit)
		}
	}
	if len(managed) > flags {
		if err := xshell.Check(xshell.Run(ctx, "git", managed...)); err != nil {
			return nil, nil, fmt.Errorf("candidate changes: git add managed paths: %w", err)
		}
	}

	diffRes, diffErr := xshell.RunC(ctx, "git", "-C", candidateDir, "diff", "--cached", "--name-only", "-z", "--no-renames", "HEAD")
	if err := xshell.Check(diffRes, diffErr); err != nil {
		return nil, nil, fmt.Errorf("candidate changes: git diff: %w", err)
	}

	parts := bytes.Split(bytes.TrimRight(diffRes.Stdout, "\x00"), []byte("\x00"))
	var changedPaths []string
	var changedLines []string

	for _, p := range parts {
		path := string(p)
		if path == "" {
			continue
		}
		if err := validatePath(path); err != nil {
			return nil, nil, fmt.Errorf("candidate changes: %w", err)
		}
		if !PathInManifest(path, manifest) {
			fmt.Fprintf(os.Stderr, "maintenance renderer wrote outside its manifest: %s\n", path)
			return nil, nil, fmt.Errorf("candidate changes: path outside manifest: %s", path)
		}
		changedPaths = append(changedPaths, path)
		changedLines = append(changedLines, path)
	}

	sort.Strings(changedLines)
	unique := changedLines[:0]
	for i, line := range changedLines {
		if i == 0 || line != changedLines[i-1] {
			unique = append(unique, line)
		}
	}
	changedLines = unique

	return changedPaths, changedLines, nil
}

func ChangedUnits(manifest []string, changedLines []string) []string {
	var units []string
	for _, unit := range manifest {
		for _, path := range changedLines {
			if path == unit || strings.HasPrefix(path, unit+"/") {
				units = append(units, unit)
				break
			}
		}
	}
	return units
}
