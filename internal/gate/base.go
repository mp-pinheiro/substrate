package gate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type Base struct {
	Tree        string
	Description string
	git         baseGit
}

type baseGit struct {
	root string
	dir  string
}

func (g baseGit) run(ctx context.Context, args ...string) (xshell.Result, error) {
	if g.dir != "" {
		args = append([]string{"--git-dir=" + g.dir}, args...)
	}
	res, err := xshell.RunInC(ctx, g.root, "git", args...)
	if err != nil {
		return res, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return res, nil
}

func (g baseGit) resolve(ctx context.Context, ref, kind string) (string, error) {
	res, err := g.run(ctx, "rev-parse", "--quiet", "--verify", "--end-of-options", ref+"^{"+kind+"}")
	if err != nil {
		return "", err
	}
	if res.Code != 0 {
		return "", nil
	}
	return strings.TrimSpace(string(res.Stdout)), nil
}

func (g baseGit) ancestor(ctx context.Context, ancestor, commit string) (bool, error) {
	res, err := g.run(ctx, "merge-base", "--is-ancestor", ancestor, commit)
	if err != nil {
		return false, err
	}
	return res.Code == 0, nil
}

func (g baseGit) tree(ctx context.Context, ref, description string) (Base, error) {
	tree, err := g.resolve(ctx, ref, "tree")
	if err != nil {
		return Base{}, err
	}
	if tree == "" {
		return Base{}, fmt.Errorf("revision %q is not available", ref)
	}
	return Base{Tree: tree, Description: description, git: g}, nil
}

func (b Base) ReadFile(ctx context.Context, rel string) ([]byte, bool, error) {
	if b.Tree == "" {
		return nil, false, nil
	}
	res, err := b.git.run(ctx, "show", b.Tree+":"+rel)
	if err != nil {
		return nil, false, err
	}
	if res.Code == 0 {
		return res.Stdout, true, nil
	}
	lookup, lookupErr := b.git.run(ctx, "--literal-pathspecs", "ls-tree", "-z", "--full-tree", b.Tree, "--", rel)
	if lookupErr == nil && lookup.Code == 0 && len(lookup.Stdout) == 0 {
		return nil, false, nil
	}
	return nil, false, fmt.Errorf("read %q from %s: %w", rel, b.Description, xshell.Check(res, nil))
}

func GitHeadBase(ctx context.Context, repoRoot string) (Base, error) {
	git := baseGit{root: repoRoot}
	tree, err := git.resolve(ctx, "HEAD", "tree")
	if err != nil || tree == "" {
		return Base{}, err
	}
	return Base{Tree: tree, Description: "the parent revision", git: git}, nil
}

func ResolveBase(ctx context.Context, repoRoot string) (Base, error) {
	git, err := comparisonGit(ctx, repoRoot)
	if err != nil {
		return Base{}, fmt.Errorf("slop comparison base: %w", err)
	}
	if ref := os.Getenv("SUBSTRATE_DEPENDENCY_BASE"); ref != "" {
		base, err := git.tree(ctx, ref, "the parent revision")
		if err != nil {
			return Base{}, fmt.Errorf("slop comparison base from SUBSTRATE_DEPENDENCY_BASE: %w", err)
		}
		return base, nil
	}
	name, path := os.Getenv("GITHUB_EVENT_NAME"), os.Getenv("GITHUB_EVENT_PATH")
	if path != "" && (name == "push" || name == "pull_request" || name == "pull_request_target") {
		base, err := git.eventBase(ctx, name, path)
		if err != nil {
			return Base{}, fmt.Errorf("slop comparison base for CI %s: %w; fetch the base and its history (set actions/checkout fetch-depth: 0)", name, err)
		}
		return base, nil
	}
	base, err := git.localBase(ctx)
	if err != nil {
		return Base{}, fmt.Errorf("slop comparison base: %w", err)
	}
	return base, nil
}

func ResolveBaseTree(ctx context.Context, root, ref string) (string, error) {
	git, err := comparisonGit(ctx, root)
	if err != nil {
		return "", err
	}
	base, err := git.tree(ctx, ref, "the parent revision")
	return base.Tree, err
}

func JJWorkingParents(ctx context.Context, root string) ([]string, error) {
	res, err := xshell.RunInC(ctx, root, "jj", "log", "-r", "@", "--no-graph", "-T", `parents.map(|parent| parent.commit_id()).join("\n")`)
	if err := xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("resolve Jujutsu working-copy parents: %w", err)
	}
	return strings.Fields(string(res.Stdout)), nil
}

func comparisonGit(ctx context.Context, root string) (baseGit, error) {
	g := baseGit{root: root}
	if _, err := os.Stat(filepath.Join(root, ".git")); !errors.Is(err, fs.ErrNotExist) {
		return g, nil
	}
	if _, err := os.Stat(filepath.Join(root, ".jj")); errors.Is(err, fs.ErrNotExist) {
		return g, nil
	}
	res, err := xshell.RunInC(ctx, root, "jj", "git", "root")
	if err := xshell.Check(res, err); err != nil {
		return g, fmt.Errorf("locate the Jujutsu Git store: %w", err)
	}
	g.dir = strings.TrimRight(string(res.Stdout), "\r\n")
	return g, nil
}

func (g baseGit) parents(ctx context.Context, commit string) ([]string, error) {
	res, err := g.run(ctx, "cat-file", "commit", commit)
	if err := xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("read parents of %s: %w", shortRevision(commit), err)
	}
	header, _, _ := strings.Cut(string(res.Stdout), "\n\n")
	var parents []string
	for _, line := range strings.Split(header, "\n") {
		if parent, ok := strings.CutPrefix(line, "parent "); ok {
			parents = append(parents, parent)
		}
	}
	return parents, nil
}

func (g baseGit) mergeBase(ctx context.Context, head, ref, description string) (Base, error) {
	res, err := g.run(ctx, "merge-base", head, ref)
	if err := xshell.Check(res, err); err != nil {
		return Base{}, fmt.Errorf("cannot find a common ancestor with %s: %w", description, err)
	}
	id := strings.TrimSpace(string(res.Stdout))
	return g.tree(ctx, id, description+" at "+shortRevision(id))
}

func (g baseGit) localBase(ctx context.Context) (Base, error) {
	tip := "HEAD"
	if g.dir != "" {
		parents, err := JJWorkingParents(ctx, g.root)
		if err != nil || len(parents) == 0 {
			return Base{}, err
		}
		tip = parents[0]
	}
	head, err := g.resolve(ctx, tip, "commit")
	if err != nil || head == "" {
		return Base{}, err
	}
	for _, ref := range []string{"refs/remotes/origin/HEAD", "refs/remotes/origin/main", "refs/remotes/origin/master", "@{upstream}"} {
		remote, err := g.resolve(ctx, ref, "commit")
		if err != nil {
			return Base{}, err
		}
		if remote != "" {
			return g.mergeBase(ctx, head, remote, strings.TrimPrefix(ref, "refs/remotes/"))
		}
	}
	return g.tree(ctx, head, "the parent revision")
}

type baseEvent struct {
	Before     string `json:"before"`
	Repository struct {
		DefaultBranch string `json:"default_branch"`
	} `json:"repository"`
	PullRequest struct {
		Base, Head struct {
			SHA string `json:"sha"`
		}
	} `json:"pull_request"`
}

func (g baseGit) eventBase(ctx context.Context, name, path string) (Base, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Base{}, fmt.Errorf("read CI event: %w", err)
	}
	var event baseEvent
	if err := json.Unmarshal(data, &event); err != nil {
		return Base{}, fmt.Errorf("parse CI event: %w", err)
	}
	head, err := g.resolve(ctx, "HEAD", "commit")
	if err != nil {
		return Base{}, err
	}
	if head == "" {
		return Base{}, errors.New("HEAD is not available")
	}
	parents, err := g.parents(ctx, head)
	if err != nil || len(parents) == 0 {
		return Base{}, err
	}
	if name == "push" {
		if !eventSHA(event.Before) {
			return Base{}, errors.New("push event is missing a valid before SHA")
		}
		if strings.Trim(event.Before, "0") != "" {
			kept, err := g.ancestor(ctx, event.Before, head)
			if err != nil {
				return Base{}, err
			}
			if kept {
				return g.tree(ctx, event.Before, "the push's previous tip "+shortRevision(event.Before))
			}
		}
		if event.Repository.DefaultBranch == "" {
			return Base{}, errors.New("push event is missing repository.default_branch")
		}
		ref := "refs/remotes/origin/" + event.Repository.DefaultBranch
		return g.mergeBase(ctx, head, ref, strings.TrimPrefix(ref, "refs/remotes/"))
	}
	if len(parents) > 1 && strings.EqualFold(parents[1], event.PullRequest.Head.SHA) {
		return g.tree(ctx, parents[0], "the pull request's first parent "+shortRevision(parents[0]))
	}
	target := event.PullRequest.Base.SHA
	if !eventSHA(target) {
		return Base{}, errors.New("pull request event is missing a valid base SHA")
	}
	return g.mergeBase(ctx, head, target, "the pull request target")
}

func eventSHA(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	return strings.Trim(id, "0123456789abcdefABCDEF") == ""
}

func shortRevision(id string) string {
	return id[:min(len(id), 7)]
}
