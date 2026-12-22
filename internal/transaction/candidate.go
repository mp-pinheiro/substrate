package transaction

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/gate"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

// Candidate builds an isolated tree from a base revision plus owned path
// overlays, seeds a git repo in it, and runs the gate inside it.
type Candidate struct {
	Dir                string
	Archive            string
	dependencyBase     string
	dependencyRevision string
	sourceRoot         string
	ownedPaths         []string
}

// NewCandidate creates a candidate tree from the base revision with the given
// owned file paths overlaid from the worktree root.
func NewCandidate(ctx context.Context, repo *vcs.Repo, base string, ownedPaths []string) (*Candidate, error) {
	dir, err := os.MkdirTemp("", "substrate-candidate-*")
	if err != nil {
		return nil, fmt.Errorf("candidate: mktemp: %w", err)
	}

	c := &Candidate{Dir: dir, sourceRoot: repo.Root, ownedPaths: ownedPaths}

	if err := c.buildFromRevision(ctx, repo, base, ownedPaths); err != nil {
		c.Cleanup()
		return nil, err
	}
	if _, err := ProvisionCandidateDependencies(repo.Root, dir); err != nil {
		c.Cleanup()
		return nil, fmt.Errorf("candidate: %w", err)
	}
	return c, nil
}

func (c *Candidate) buildFromRevision(ctx context.Context, repo *vcs.Repo, base string, ownedPaths []string) error {
	major := kitver.Major(repo.Root)
	if major < 1 {
		version, err := xshell.RunInC(ctx, repo.Root, "git", "show", base+":.substrate/VERSION")
		if err == nil && version.Code == 0 {
			major = kitver.ParseMajor(string(version.Stdout))
		}
	}
	if major >= 1 {
		key, err := CheckoutCandidateParent(ctx, repo.Root, c.Dir, base)
		if err != nil {
			return err
		}
		c.dependencyBase, c.dependencyRevision = key, base
	} else if err := c.archiveBase(ctx, repo.Root, base); err != nil {
		return err
	}

	// Overlay owned files from worktree into candidate.
	if err := c.overlayOwnedPaths(repo.Root, ownedPaths); err != nil {
		return err
	}

	if err := c.stage(ctx); err != nil {
		return err
	}

	versionPath := filepath.Join(c.Dir, ".substrate", "VERSION")
	if _, err := os.Stat(versionPath); err != nil {
		return fmt.Errorf("candidate: revision %s does not carry the vendored substrate runtime", base)
	}

	return nil
}

func (c *Candidate) archiveBase(ctx context.Context, root, base string) error {
	archive, err := os.CreateTemp("", "substrate-archive-*")
	if err != nil {
		return fmt.Errorf("candidate: create archive temp: %w", err)
	}
	c.Archive = archive.Name()
	_ = archive.Close()
	if err := xshell.Check(xshell.RunIn(ctx, root, "git", "archive", "--format=tar", "--output="+c.Archive, base)); err != nil {
		return fmt.Errorf("candidate: git archive %s: %w", base, err)
	}
	if err := xshell.Check(xshell.Run(ctx, "tar", "-xf", c.Archive, "-C", c.Dir)); err != nil {
		return fmt.Errorf("candidate: tar extract: %w", err)
	}
	if err := xshell.Check(xshell.RunIn(ctx, c.Dir, "git", "init", "-q", "--initial-branch=main")); err != nil {
		return fmt.Errorf("candidate: git init: %w", err)
	}
	return nil
}

func CheckoutCandidateParent(ctx context.Context, root, dir, base string) (string, error) {
	objects, err := xshell.RunInC(ctx, root, "git", "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err := xshell.Check(objects, err); err != nil {
		return "", fmt.Errorf("candidate: locate Git object directory: %w", err)
	}
	format, err := xshell.RunInC(ctx, root, "git", "rev-parse", "--show-object-format")
	if err := xshell.Check(format, err); err != nil {
		return "", fmt.Errorf("candidate: resolve Git object format: %w", err)
	}
	if err := xshell.Check(xshell.RunIn(ctx, dir, "git", "init", "-q", "--initial-branch=main", "--object-format="+strings.TrimSpace(string(format.Stdout)))); err != nil {
		return "", fmt.Errorf("candidate: git init: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "objects", "info", "alternates"), objects.Stdout, 0600); err != nil {
		return "", fmt.Errorf("candidate: link the source's Git objects: %w", err)
	}
	parent, err := gate.BaseAtRevision(ctx, dir, base)
	if err != nil {
		return "", fmt.Errorf("candidate: resolve the parent tree: %w", err)
	}
	if err := xshell.Check(xshell.RunIn(ctx, dir, "git", "read-tree", parent.Tree)); err != nil {
		return "", fmt.Errorf("candidate: read the parent tree: %w", err)
	}
	if err := xshell.Check(xshell.RunInEnv(ctx, dir, []string{"GIT_LFS_SKIP_SMUDGE=1"}, "git", "checkout-index", "--all", "--force")); err != nil {
		return "", fmt.Errorf("candidate: check out the parent tree: %w", err)
	}
	return parent.ComparisonKey(), nil
}

func (c *Candidate) overlayOwnedPaths(worktreeRoot string, paths []string) error {
	for _, p := range paths {
		src := filepath.Join(worktreeRoot, p)
		dst := filepath.Join(c.Dir, p)

		info, err := os.Lstat(src)
		if err != nil {
			if os.IsNotExist(err) {
				_ = os.RemoveAll(dst)
				continue
			}
			return fmt.Errorf("candidate: stat %s: %w", p, err)
		}

		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return fmt.Errorf("candidate: mkdir %s: %w", filepath.Dir(p), err)
		}

		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(src)
			if err != nil {
				return fmt.Errorf("candidate: readlink %s: %w", p, err)
			}
			_ = os.Remove(dst)
			if err := os.Symlink(link, dst); err != nil {
				return fmt.Errorf("candidate: symlink %s: %w", p, err)
			}
		} else {
			data, err := os.ReadFile(src)
			if err != nil {
				return fmt.Errorf("candidate: read %s: %w", p, err)
			}
			if err := os.WriteFile(dst, data, info.Mode().Perm()); err != nil {
				return fmt.Errorf("candidate: write %s: %w", p, err)
			}
		}
	}
	return nil
}

func (c *Candidate) stage(ctx context.Context) error {
	if err := xshell.Check(xshell.RunIn(ctx, c.Dir, "git", "add", "-f", "-A")); err != nil {
		return fmt.Errorf("candidate: git add: %w", err)
	}
	return nil
}

func checkpointDependencyEnv(ctx context.Context, repo *vcs.Repo, owned []string, comparisonTree *string) (_ []string, resultErr error) {
	if kitver.Major(repo.Root) < 1 {
		return nil, nil
	}
	baseID, err := checkpointRevision(ctx, repo)
	if err != nil {
		return nil, err
	}
	baseEnv := []string{
		"SUBSTRATE_CHECKPOINT_CANDIDATE=1",
		"SUBSTRATE_DEPENDENCY_BASE=",
		"SUBSTRATE_DEPENDENCY_TREE=",
		"GITHUB_EVENT_NAME=",
		"GITHUB_EVENT_PATH=",
		"SUBSTRATE_MAINTENANCE_CANDIDATE=",
		"SUBSTRATE_SLOP_SOURCE_ROOT=",
		"SUBSTRATE_FILE_LIST=",
		"SUBSTRATE_CHECKPOINT_PATHS=" + strings.Join(owned, "\n"),
	}
	if baseID != "" {
		base, err := gate.BaseAtRevision(ctx, repo.Root, baseID)
		if err != nil {
			return nil, fmt.Errorf("resolve checkpoint base tree: %w", err)
		}
		*comparisonTree = base.ComparisonKey()
		baseEnv[1] += baseID
	}
	if repo.Kind != vcs.KindGit {
		return baseEnv, nil
	}
	var paths []string
	hasManifest := false
	for _, path := range owned {
		switch filepath.Base(path) {
		case "package.json", "pyproject.toml":
			hasManifest = true
			paths = append(paths, path)
		case "bun.lock", "package-lock.json", "npm-shrinkwrap.json", "uv.lock":
			paths = append(paths, path)
		}
	}
	if !hasManifest || baseID == "" {
		return baseEnv, nil
	}
	temp, err := os.MkdirTemp("", "substrate-dependency-index-*")
	if err != nil {
		return nil, fmt.Errorf("create private dependency index directory: %w", err)
	}
	defer func() {
		if err := os.RemoveAll(temp); err != nil && resultErr == nil {
			resultErr = fmt.Errorf("remove private dependency index: %w", err)
		}
	}()
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(temp, "index")}
	gitIndex := func(args ...string) (xshell.Result, error) {
		return xshell.RunInEnv(ctx, repo.Root, env, "git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "--literal-pathspecs"}, args...)...)
	}
	if err := xshell.Check(gitIndex("read-tree", baseID)); err != nil {
		return nil, fmt.Errorf("seed private dependency index: %w", err)
	}
	if err := xshell.Check(gitIndex(append([]string{"add", "--"}, paths...)...)); err != nil {
		return nil, fmt.Errorf("project owned manifests and lockfiles: %w", err)
	}
	tree, err := gitIndex("write-tree")
	if err := xshell.Check(tree, err); err != nil {
		return nil, fmt.Errorf("write dependency comparison tree: %w", err)
	}
	baseEnv[2] += strings.TrimSpace(string(tree.Stdout))
	return baseEnv, nil
}

// RunGate runs the gate in the candidate tree with the given flags.
func (c *Candidate) RunGate(ctx context.Context, args ...string) (string, error) {
	env := []string{"SUBSTRATE_FILE_LIST="}
	if c.dependencyBase != "" {
		env = append(env, "SUBSTRATE_DEPENDENCY_BASE="+c.dependencyRevision, "SUBSTRATE_DEPENDENCY_TREE=",
			"GITHUB_EVENT_NAME=", "GITHUB_EVENT_PATH=", "SUBSTRATE_MAINTENANCE_CANDIDATE=", "SUBSTRATE_SLOP_SOURCE_ROOT="+c.sourceRoot,
			"SUBSTRATE_CHECKPOINT_PATHS="+strings.Join(c.ownedPaths, "\n"))
	}
	bin, err := xshell.EngineBin()
	if err != nil {
		return "", fmt.Errorf("candidate gate: %w", err)
	}
	res, err := xshell.RunInEnv(ctx, c.Dir, env, bin, append([]string{"gate"}, args...)...)
	if err != nil {
		return string(res.Stdout) + string(res.Stderr), fmt.Errorf("candidate gate: %w", err)
	}
	if res.Code != 0 {
		return string(res.Stdout) + string(res.Stderr), fmt.Errorf("candidate gate failed with code %d", res.Code)
	}
	return string(res.Stdout), nil
}

// CopyBaseline copies the candidate's substrate-baseline.json back to worktreeRoot
// if it differs, preserving the original file's mode.
func (c *Candidate) CopyBaseline(worktreeRoot string) (bool, error) {
	candidateBaseline := filepath.Join(c.Dir, "substrate-baseline.json")
	worktreeBaseline := filepath.Join(worktreeRoot, "substrate-baseline.json")

	candData, err := os.ReadFile(candidateBaseline)
	if err != nil {
		return false, fmt.Errorf("candidate: read baseline: %w", err)
	}

	wtData, err := os.ReadFile(worktreeBaseline)
	if err != nil {
		return false, fmt.Errorf("candidate: read worktree baseline: %w", err)
	}

	if string(candData) == string(wtData) {
		return false, nil
	}

	// Preserve original mode.
	info, err := os.Stat(worktreeBaseline)
	if err != nil {
		return false, fmt.Errorf("candidate: stat worktree baseline: %w", err)
	}
	if err := os.WriteFile(worktreeBaseline, candData, info.Mode().Perm()); err != nil {
		return false, fmt.Errorf("candidate: write baseline: %w", err)
	}
	return true, nil
}

// Cleanup removes temporary files and directories.
func (c *Candidate) Cleanup() {
	if c.Archive != "" {
		_ = os.Remove(c.Archive)
	}
	if c.Dir != "" {
		_ = os.RemoveAll(c.Dir)
	}
}
