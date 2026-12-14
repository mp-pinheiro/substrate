package gate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type Base struct {
	Tree              string
	Description       string
	git               baseGit
	revision          string
	localFallback     bool
	candidateRevision string
}

func (b Base) ComparisonKey() string {
	key := b.Tree
	if b.revision != "" {
		key += ":" + b.revision
	}
	if b.localFallback {
		return "local-head:" + key
	}
	return key
}

type baseGit struct {
	root string
	dir  string
	jj   bool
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
	if res.Code == 1 {
		return "", nil
	}
	if err := xshell.Check(res, nil); err != nil {
		return "", fmt.Errorf("resolve %s: %w", ref, err)
	}
	return strings.TrimSpace(string(res.Stdout)), nil
}

func (g baseGit) ancestor(ctx context.Context, ancestor, commit string) (bool, error) {
	res, err := g.run(ctx, "merge-base", "--is-ancestor", ancestor, commit)
	if err != nil {
		return false, err
	}
	if res.Code == 1 {
		return false, nil
	}
	if err := xshell.Check(res, nil); err != nil {
		return false, fmt.Errorf("check whether %s is an ancestor of %s: %w", ancestor, commit, err)
	}
	return true, nil
}

func (g baseGit) tree(ctx context.Context, ref, description string) (Base, error) {
	tree, err := g.resolve(ctx, ref, "tree")
	if err != nil {
		return Base{}, err
	}
	if tree == "" {
		return Base{}, fmt.Errorf("revision %q is not available", ref)
	}
	return Base{Tree: tree, Description: description, git: g, revision: ref}, nil
}

func (g baseGit) comparisonAtRef(ctx context.Context, ref string) (Base, error) {
	id, err := g.resolve(ctx, ref, "commit")
	if err != nil {
		return Base{}, err
	}
	if id != "" {
		return g.tree(ctx, id, "the parent revision")
	}
	base, err := g.tree(ctx, ref, "the parent revision")
	base.revision = ""
	return base, err
}

func (b Base) ReadFile(ctx context.Context, rel string) ([]byte, bool, error) {
	if b.Tree == "" {
		return nil, false, nil
	}
	lookup, err := b.git.run(ctx, "--literal-pathspecs", "ls-tree", "-z", "--full-tree", b.Tree, "--", rel)
	if err := xshell.Check(lookup, err); err != nil {
		return nil, false, fmt.Errorf("read %q from %s: %w", rel, b.Description, err)
	}
	header, _, _ := strings.Cut(string(lookup.Stdout), "\t")
	mode, object, _ := strings.Cut(header, " blob ")
	if mode != "100644" && mode != "100755" {
		return nil, false, nil
	}
	res, err := b.git.run(ctx, "cat-file", "blob", object)
	if err := xshell.Check(res, err); err != nil {
		return nil, false, fmt.Errorf("read %q from %s: %w", rel, b.Description, err)
	}
	return res.Stdout, true, nil
}

func ReadWorktreeFile(root, rel string) ([]byte, bool, error) {
	file, directory := strings.CutSuffix(rel, "/")
	if !filepath.IsLocal(file) || filepath.Clean(file) != file {
		return nil, false, fmt.Errorf("not a repository-relative file: %q", rel)
	}
	if directory {
		return nil, false, nil
	}
	path := root
	for rest := rel; rest != ""; {
		name, tail, nested := strings.Cut(rest, "/")
		path = filepath.Join(path, name)
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, fmt.Errorf("inspect %s: %w", path, err)
		}
		if nested && !info.IsDir() || !nested && !info.Mode().IsRegular() {
			return nil, false, nil
		}
		rest = tail
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false, fmt.Errorf("read %s: %w", path, err)
	}
	return data, true, nil
}

func (b Base) WorktreeRenames(ctx context.Context, includeUntracked bool) (map[string]string, error) {
	if b.Tree == "" {
		return nil, nil
	}
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--find-renames", "--diff-filter=DR", "--name-status", "-z", b.Tree}
	if b.git.jj {
		res, err := xshell.RunInC(ctx, b.git.root, "jj", "log", "-r", "@", "--no-graph", "-T", "commit_id")
		if err := xshell.Check(res, err); err != nil {
			return nil, fmt.Errorf("resolve Jujutsu working-copy tree: %w", err)
		}
		args = append(args, strings.TrimSpace(string(res.Stdout)))
	}
	args = append(args, "--")
	res, err := b.git.run(ctx, args...)
	if err := xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("find renames from %s: %w", b.Description, err)
	}
	renames, deleted, err := decodeRenames(res.Stdout)
	if err != nil || !deleted || !includeUntracked || b.git.jj {
		return renames, err
	}
	untracked, err := b.git.run(ctx, "ls-files", "--others", "--exclude-standard", "-z")
	if err := xshell.Check(untracked, err); err != nil {
		return nil, fmt.Errorf("list untracked rename destinations: %w", err)
	}
	if len(untracked.Stdout) == 0 {
		return renames, nil
	}
	return b.git.unstagedRenames(ctx, untracked.Stdout, args)
}

func (b Base) treeRenames(ctx context.Context, candidate Base) (map[string]string, error) {
	if b.Tree == "" {
		return nil, nil
	}
	res, err := b.git.run(ctx, "diff", "--no-ext-diff", "--no-textconv", "--find-renames", "--diff-filter=R", "--name-status", "-z", b.Tree, candidate.Tree, "--")
	if err := xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("find renames from %s: %w", b.Description, err)
	}
	renames, _, err := decodeRenames(res.Stdout)
	return renames, err
}

func decodeRenames(data []byte) (map[string]string, bool, error) {
	var renames map[string]string
	deleted := false
	for rest := string(data); rest != ""; {
		status, body, _ := strings.Cut(rest, "\x00")
		source, tail, ok := strings.Cut(body, "\x00")
		if !ok {
			return nil, false, errors.New("invalid Git comparison record")
		}
		if status == "D" {
			deleted = true
			rest = tail
			continue
		}
		target, tail, ok := strings.Cut(tail, "\x00")
		if !ok || !strings.HasPrefix(status, "R") {
			return nil, false, errors.New("invalid Git rename record")
		}
		if renames == nil {
			renames = make(map[string]string)
		}
		renames[target] = source
		rest = tail
	}
	return renames, deleted, nil
}

func (g baseGit) unstagedRenames(ctx context.Context, untracked []byte, args []string) (map[string]string, error) {
	index, err := g.run(ctx, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err := xshell.Check(index, err); err != nil {
		return nil, fmt.Errorf("locate the Git index for rename detection: %w", err)
	}
	dir, err := os.MkdirTemp("", "substrate-renames-*")
	if err != nil {
		return nil, fmt.Errorf("create a rename detection directory: %w", err)
	}
	defer os.RemoveAll(dir)
	private := filepath.Join(dir, "index")
	if err := copyRenameIndex(strings.TrimSuffix(string(index.Stdout), "\n"), private); err != nil {
		return nil, fmt.Errorf("copy the Git index for rename detection: %w", err)
	}
	fileList := filepath.Join(dir, "paths")
	if err := os.WriteFile(fileList, untracked, 0600); err != nil {
		return nil, fmt.Errorf("write the untracked rename destinations: %w", err)
	}
	env := []string{"GIT_INDEX_FILE=" + private}
	res, err := xshell.RunInEnv(ctx, g.root, env, "git", "--literal-pathspecs", "add", "--intent-to-add", "--pathspec-from-file="+fileList, "--pathspec-file-nul")
	if err := xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("prepare untracked rename destinations: %w", err)
	}
	res, err = xshell.RunInEnv(ctx, g.root, env, "git", args...)
	if err := xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("find unstaged renames: %w", err)
	}
	renames, _, err := decodeRenames(res.Stdout)
	return renames, err
}

func copyRenameIndex(source, target string) error {
	in, err := os.Open(source)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open the Git index: %w", err)
	}
	defer in.Close()
	out, err := os.Create(target)
	if err != nil {
		return fmt.Errorf("create a private Git index: %w", err)
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func GitHeadBase(ctx context.Context, repoRoot string) (Base, error) {
	git := baseGit{root: repoRoot}
	commit, err := git.resolve(ctx, "HEAD", "commit")
	if err != nil || commit == "" {
		return Base{}, err
	}
	return git.tree(ctx, commit, "the parent revision")
}

func ResolveBase(ctx context.Context, repoRoot string) (Base, error) {
	git, err := comparisonGit(ctx, repoRoot)
	if err != nil {
		return Base{}, fmt.Errorf("slop comparison base: %w", err)
	}
	if ref := os.Getenv("SUBSTRATE_DEPENDENCY_BASE"); ref != "" {
		base, err := git.comparisonAtRef(ctx, ref)
		if err != nil {
			return Base{}, fmt.Errorf("slop comparison base from SUBSTRATE_DEPENDENCY_BASE: %w", err)
		}
		return base, nil
	}
	if os.Getenv("SUBSTRATE_CHECKPOINT_CANDIDATE") == "1" {
		return Base{}, nil
	}
	name, path := os.Getenv("GITHUB_EVENT_NAME"), os.Getenv("GITHUB_EVENT_PATH")
	if name == "push" || name == "pull_request" || name == "pull_request_target" {
		if path == "" {
			return Base{}, fmt.Errorf("slop comparison base for CI %s: missing CI event path", name)
		}
		base, err := git.eventBase(ctx, name, path)
		if err != nil {
			return base, fmt.Errorf("slop comparison base for CI %s: %w; fetch the base and its history (set actions/checkout fetch-depth: 0)", name, err)
		}
		return base, nil
	}
	base, err := git.localBase(ctx)
	if err != nil {
		return Base{}, fmt.Errorf("slop comparison base: %w", err)
	}
	return base, nil
}

func BaseAtRevision(ctx context.Context, root, ref string) (Base, error) {
	git, err := comparisonGit(ctx, root)
	if err != nil {
		return Base{}, err
	}
	return git.comparisonAtRef(ctx, ref)
}

func JJWorkingParents(ctx context.Context, root string) ([]string, error) {
	res, err := xshell.RunInC(ctx, root, "jj", "log", "-r", "@", "--no-graph", "-T", `parents.map(|parent| parent.commit_id()).join("\n")`)
	if err := xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("resolve Jujutsu working-copy parents: %w", err)
	}
	return strings.Fields(string(res.Stdout)), nil
}

func comparisonGit(ctx context.Context, root string) (baseGit, error) {
	_, jjErr := os.Stat(filepath.Join(root, ".jj"))
	g := baseGit{root: root, jj: !errors.Is(jjErr, fs.ErrNotExist)}
	if !g.jj {
		return g, nil
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); !errors.Is(err, fs.ErrNotExist) {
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
	if !g.jj {
		if _, err := os.Lstat(filepath.Join(g.root, ".git")); errors.Is(err, fs.ErrNotExist) {
			return Base{}, nil
		} else if err != nil {
			return Base{}, fmt.Errorf("inspect the Git directory: %w", err)
		}
	}
	tip := "HEAD"
	if g.dir != "" {
		parents, err := JJWorkingParents(ctx, g.root)
		if err != nil || len(parents) == 0 {
			return Base{}, err
		}
		tip = parents[0]
	}
	if strings.Trim(tip, "0") == "" {
		return Base{}, nil
	}
	head, err := g.resolve(ctx, tip, "commit")
	if err != nil || head == "" {
		return Base{}, err
	}
	if g.dir != "" {
		remote, bookmark, err := g.jjOrigin(ctx)
		if err != nil {
			return Base{}, err
		}
		if remote != "" {
			return g.mergeBase(ctx, head, remote, "origin/"+bookmark)
		}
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
	base, err := g.tree(ctx, head, "the parent revision")
	base.localFallback = true
	return base, err
}

func (g baseGit) jjOrigin(ctx context.Context) (string, string, error) {
	const revset = `coalesce(trunk() & remote_bookmarks(remote="origin"), present(main@origin), present(master@origin))`
	const template = `commit_id ++ "\0" ++ remote_bookmarks.filter(|b| b.remote() == "origin").map(|b| b.name()).join(", ") ++ "\n"`
	res, err := xshell.RunInC(ctx, g.root, "jj", "log", "--ignore-working-copy", "--no-graph", "-r", revset, "-T", template)
	if err := xshell.Check(res, err); err != nil {
		return "", "", fmt.Errorf("resolve the Jujutsu origin bookmark: %w", err)
	}
	out := strings.TrimSuffix(string(res.Stdout), "\n")
	if out == "" {
		return "", "", nil
	}
	id, name, ok := strings.Cut(out, "\x00")
	if !ok || strings.ContainsAny(name, "\x00\n") || !eventSHA(id) {
		return "", "", errors.New("cannot resolve a single Jujutsu origin bookmark")
	}
	return id, name, nil
}

type baseEvent struct {
	After      string `json:"after"`
	Before     string `json:"before"`
	Ref        string `json:"ref"`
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
	ref := "HEAD"
	if name == "push" && event.After != "" {
		if !eventSHA(event.After) || strings.Trim(event.After, "0") == "" {
			return Base{}, errors.New("push event is missing a valid after SHA")
		}
		ref = event.After
	}
	head, err := g.resolve(ctx, ref, "commit")
	if err != nil {
		return Base{}, err
	}
	if head == "" {
		return Base{}, fmt.Errorf("CI candidate revision %s is not available", ref)
	}
	var base Base
	if name == "push" {
		base, err = g.pushBase(ctx, head, event)
	} else {
		base, err = g.pullRequestBase(ctx, head, event)
	}
	base.candidateRevision, base.git = head, g
	return base, err
}

func (g baseGit) pullRequestBase(ctx context.Context, head string, event baseEvent) (Base, error) {
	parents, err := g.parents(ctx, head)
	if err != nil {
		return Base{}, err
	}
	if len(parents) > 1 && strings.EqualFold(parents[1], event.PullRequest.Head.SHA) {
		if _, err := g.mergeBase(ctx, parents[1], parents[0], "the pull request target"); err != nil {
			return Base{}, err
		}
		return g.tree(ctx, parents[0], "the pull request's first parent "+shortRevision(parents[0]))
	}
	target := event.PullRequest.Base.SHA
	if !eventSHA(target) {
		return Base{}, errors.New("pull request event is missing a valid base SHA")
	}
	return g.mergeBase(ctx, head, target, "the pull request target")
}

func (g baseGit) pushBase(ctx context.Context, head string, event baseEvent) (Base, error) {
	if !eventSHA(event.Before) {
		return Base{}, errors.New("push event is missing a valid before SHA")
	}
	rewritten := strings.Trim(event.Before, "0") != ""
	if rewritten {
		before, err := g.resolve(ctx, event.Before, "commit")
		if err != nil {
			return Base{}, err
		}
		if before != "" {
			kept, err := g.ancestor(ctx, before, head)
			if err != nil {
				return Base{}, err
			}
			if kept {
				return g.tree(ctx, before, "the push's previous tip "+shortRevision(before))
			}
		}
		shallow, err := g.run(ctx, "rev-parse", "--is-shallow-repository")
		if err := xshell.Check(shallow, err); err != nil {
			return Base{}, fmt.Errorf("check whether the CI checkout is shallow: %w", err)
		}
		if strings.TrimSpace(string(shallow.Stdout)) == "true" {
			return Base{}, fmt.Errorf("the push's previous tip %s is unavailable or not a known ancestor in a shallow checkout", shortRevision(event.Before))
		}
	}
	if event.Ref == "" {
		return Base{}, errors.New("push event is missing ref")
	}
	if event.Repository.DefaultBranch == "" {
		return Base{}, errors.New("push event is missing repository.default_branch")
	}
	if event.Ref == "refs/heads/"+event.Repository.DefaultBranch {
		if !rewritten {
			return Base{}, nil
		}
		return Base{}, fmt.Errorf("the rewritten push to the default branch %s has no comparable previous tip (%s)", event.Ref, shortRevision(event.Before))
	}
	ref := "refs/remotes/origin/" + event.Repository.DefaultBranch
	return g.mergeBase(ctx, head, ref, strings.TrimPrefix(ref, "refs/remotes/"))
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
