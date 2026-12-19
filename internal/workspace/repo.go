package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unicode"

	"github.com/mp-pinheiro/substrate/internal/checkout"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

const versionError = "workspace commands require a 1.x kit"

var minimumWorkspaceJJ = [3]int{0, 47, 1}

type repository struct {
	*vcs.Repo
	meta string
}

type jjWorkspaceLayout struct {
	gitDir    string
	colocated bool
}

func open(ctx context.Context, dir string) (repository, error) {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return repository{}, fmt.Errorf("resolve checkout path: %w", err)
	}
	for root := checkout.Canonical(absolute); ; root = filepath.Dir(root) {
		for _, marker := range []string{".jj", ".git"} {
			if _, err := os.Lstat(filepath.Join(root, marker)); err == nil {
				repo, err := vcs.Detect(root)
				if err != nil {
					return repository{}, fmt.Errorf("detect checkout type: %w", err)
				}
				meta, err := repo.MetadataDir(ctx)
				if err != nil {
					return repository{}, fmt.Errorf("resolve checkout metadata: %w", err)
				}
				return repository{repo, checkout.Canonical(meta)}, nil
			} else if !errors.Is(err, os.ErrNotExist) {
				return repository{}, fmt.Errorf("inspect checkout root: %w", err)
			}
		}
		if filepath.Dir(root) == root {
			return repository{}, fmt.Errorf("no git or jj checkout at %s", dir)
		}
	}
}

func (r repository) own() bool {
	return checkout.OwnsMetadata(r.meta, r.Root)
}

func (r repository) sameCheckout(ctx context.Context, root string) (repository, error) {
	target, same, err := r.openSame(ctx, root)
	if err != nil {
		return target, err
	}
	if !same {
		return target, fmt.Errorf("%s is not a checkout of this repository", root)
	}
	return target, target.requireJJOnPath()
}

func (r repository) openSame(ctx context.Context, root string) (repository, bool, error) {
	target, err := open(ctx, root)
	if err != nil {
		return target, false, err
	}
	sameRepository := target.meta == r.meta
	if target.Root == root && target.Kind == vcs.KindJJ && r.Kind == vcs.KindJJ {
		store, err := vcs.JJMetadataDir(r.Root)
		if err != nil {
			return target, false, fmt.Errorf("resolve the jj store of %s: %w", r.Root, err)
		}
		targetStore, err := vcs.JJMetadataDir(target.Root)
		if err != nil {
			return target, false, fmt.Errorf("resolve the jj store of %s: %w", target.Root, err)
		}
		sameRepository = store == targetStore || checkout.Canonical(store) == checkout.Canonical(targetStore)
	}
	return target, sameRepository && target.Root == root, nil
}

func (r repository) primary(ctx context.Context) (repository, error) {
	if r.own() {
		return r, nil
	}
	parent := filepath.Dir(r.meta)
	if !hasCheckoutMarker(parent) {
		return r, nil
	}
	target, same, err := r.openSame(ctx, parent)
	if err != nil {
		return target, err
	}
	if !same {
		return r, nil
	}
	return target, target.requireJJOnPath()
}

func hasCheckoutMarker(dir string) bool {
	for _, marker := range [...]string{".jj", ".git"} {
		if _, err := os.Lstat(filepath.Join(dir, marker)); err == nil {
			return true
		}
	}
	return false
}

func (r repository) run(ctx context.Context, args ...string) (string, error) {
	res, err := xshell.RunInC(ctx, r.Root, string(r.Kind), args...)
	if err := xshell.Check(res, err); err != nil {
		return "", fmt.Errorf("%s %s: %w", r.Kind, args[0], err)
	}
	return strings.TrimRight(string(res.Stdout), "\n"), nil
}

var errNoTrunk = errors.New("no local main or master to use as trunk")

type trunkTarget struct {
	name     string
	rev      string
	inferred bool
}

func DefaultBranch(ctx context.Context, repo *vcs.Repo) (string, error) {
	name, _, err := repository{Repo: repo}.trunkName(ctx)
	if errors.Is(err, errNoTrunk) {
		return "main", nil
	}
	return name, err
}

func (r repository) localBranches(ctx context.Context, names ...string) (string, error) {
	if r.Kind == vcs.KindJJ {
		return r.run(ctx, "--ignore-working-copy", "bookmark", "list", "-T", `if(!remote && present, name ++ "\n")`)
	}
	refs := make([]string, len(names))
	for i, name := range names {
		refs[i] = "refs/heads/" + name
	}
	return r.run(ctx, append([]string{"for-each-ref", "--format=%(refname:lstrip=2)"}, refs...)...)
}

func (r repository) trunkName(ctx context.Context) (string, bool, error) {
	names, err := r.localBranches(ctx, "main", "master")
	if err != nil {
		return "", false, err
	}
	for _, name := range []string{"main", "master"} {
		if strings.Contains("\n"+names+"\n", "\n"+name+"\n") {
			return name, false, nil
		}
	}
	recorded, err := r.OriginDefault(ctx)
	if err != nil {
		return "", false, fmt.Errorf("resolve default branch: %w", err)
	}
	if recorded == "" {
		return "", false, errNoTrunk
	}
	if names, err = r.localBranches(ctx, recorded); err != nil {
		return "", false, err
	}
	if !strings.Contains("\n"+names+"\n", "\n"+recorded+"\n") {
		return "", false, errNoTrunk
	}
	return recorded, true, nil
}

func (r repository) trunk(ctx context.Context) (trunkTarget, error) {
	var target trunkTarget
	var err error
	if target.name, target.inferred, err = r.trunkName(ctx); err != nil {
		return trunkTarget{}, err
	}
	if r.Kind == vcs.KindJJ {
		target.rev, err = r.jjRevision(ctx, "bookmarks(exact:"+strconv.Quote(target.name)+")")
	} else {
		target.rev, err = r.revision(ctx, "refs/heads/"+target.name)
	}
	return target, err
}

func (t trunkTarget) claims(bookmark string) error {
	if bookmark == t.name && t.inferred {
		return fmt.Errorf("%s cannot be a workspace publication bookmark: it is the repository default branch", bookmark)
	}
	if bookmark == "main" && t.name != "main" || bookmark == "master" && t.name != "main" && t.name != "master" {
		return fmt.Errorf("%s cannot be a workspace publication bookmark: it would become the repository trunk", bookmark)
	}
	return nil
}

func (r repository) revision(ctx context.Context, rev string) (string, error) {
	if r.Kind == vcs.KindGit {
		return r.run(ctx, "rev-parse", "--verify", "--end-of-options", rev+"^{commit}")
	}
	return r.jjRevision(ctx, rev)
}

func (r repository) jjRevision(ctx context.Context, rev string) (string, error) {
	out, err := r.run(ctx, "--ignore-working-copy", "log", "--no-graph", "--limit", "2", "--template", `commit_id ++ "\n"`, "--revisions="+rev)
	if err != nil {
		return "", err
	}
	if out == "" || strings.Contains(out, "\n") {
		return "", fmt.Errorf("%s must resolve to one revision", rev)
	}
	return out, nil
}

func (r repository) branch(ctx context.Context) (string, error) {
	out, err := r.run(ctx, "symbolic-ref", "--quiet", "HEAD")
	return strings.TrimPrefix(out, "refs/heads/"), err
}

func (r repository) branchRevision(ctx context.Context, name string) (string, error) {
	ref := "refs/heads/" + name
	out, err := r.run(ctx, "for-each-ref", "--format=%(refname) %(objectname)", ref)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(out, "\n") {
		found, rev, _ := strings.Cut(line, " ")
		if found == ref {
			return rev, nil
		}
	}
	return "", nil
}

func (r repository) tip(ctx context.Context) (string, error) {
	if r.Kind == vcs.KindJJ {
		return r.revision(ctx, "@-")
	}
	return r.revision(ctx, "HEAD")
}

func (r repository) recorded(registryMeta string) (Record, error) {
	rec, exists, err := Load(registryMeta, r.Root)
	if err != nil {
		return rec, err
	}
	if !exists {
		return rec, fmt.Errorf("no publication bookmark recorded for %s; run substrate workspace bookmark <name> in this checkout", r.Root)
	}
	return rec, nil
}

func (r repository) requireBranch(ctx context.Context, bookmark string) error {
	if r.Kind == vcs.KindGit {
		branch, err := r.branch(ctx)
		if err != nil || branch != bookmark {
			return fmt.Errorf("%s must be checked out to publish; switch to it or run substrate workspace bookmark <name>", bookmark)
		}
	}
	return nil
}

func PublicationBookmark(ctx context.Context, repo *vcs.Repo, meta string) (string, error) {
	r := repository{repo, meta}
	if r.own() {
		return "", nil
	}
	primary, err := r.primary(ctx)
	if err != nil {
		return "", err
	}
	if _, err := openWorkspaceRegistry(primary); err != nil {
		return "", err
	}
	rec, err := r.recorded(primary.meta)
	if err != nil {
		return "", err
	}
	if err := r.requireBranch(ctx, rec.Bookmark); err != nil {
		return "", err
	}
	return rec.Bookmark, nil
}

func (r repository) configureJJ(ctx context.Context, trunk bool) error {
	if _, err := r.run(ctx, "config", "set", "--workspace", "snapshot.auto-update-stale", "true"); err != nil {
		return err
	}
	const key = "experimental-advance-branches.enabled-branches"
	if !trunk {
		_, err := r.run(ctx, "config", "set", "--workspace", key, "[]")
		return err
	}
	out, err := r.run(ctx, "config", "list", "--workspace", key)
	if err != nil || out == "" {
		return err
	}
	_, err = r.run(ctx, "config", "unset", "--workspace", key)
	return err
}

func (r repository) validateBookmark(ctx context.Context, bookmark string) error {
	res, err := xshell.RunIn(ctx, r.Root, "git", "check-ref-format", "refs/heads/"+bookmark)
	if strings.HasPrefix(bookmark, "-") || xshell.Check(res, err) != nil {
		return fmt.Errorf("invalid publication bookmark %q", bookmark)
	}
	return nil
}

func (r repository) validateVersion() error {
	if kitver.Major(r.Root) < 1 {
		return errors.New(versionError)
	}
	return nil
}

func (r repository) requireJJOnPath() error {
	if r.Kind == vcs.KindJJ {
		return nil
	}
	root := filepath.Dir(r.meta)
	if (hasJJMarker(r.Root) || (root != r.Root && hasJJMarker(root))) && !xshell.Have("jj") {
		v := minimumWorkspaceJJ
		return fmt.Errorf("jj workspaces require jj %d.%d.%d or later on PATH", v[0], v[1], v[2])
	}
	return nil
}

func hasJJMarker(root string) bool {
	_, err := os.Lstat(filepath.Join(root, ".jj"))
	return err == nil
}

func (r repository) prepareJJWorkspace(ctx context.Context) (jjWorkspaceLayout, error) {
	var layout jjWorkspaceLayout
	if r.Kind != vcs.KindJJ {
		return layout, nil
	}
	if err := requireWorkspaceVersion(ctx, "jj workspaces", "jj", "jj ", minimumWorkspaceJJ); err != nil {
		return layout, err
	}
	gitDir, err := r.gitDir(ctx)
	if err != nil {
		return layout, err
	}
	layout.gitDir = checkout.Canonical(gitDir)
	layout.colocated = layout.gitDir == r.meta
	if layout.colocated {
		err = requireWorkspaceVersion(ctx, "colocated jj workspaces", "git", "git version ", [3]int{2, 42, 0})
	}
	return layout, err
}

func requireWorkspaceVersion(ctx context.Context, scope, tool, prefix string, minimum [3]int) error {
	res, err := xshell.RunC(ctx, tool, "--version")
	if err := xshell.Check(res, err); err != nil {
		return fmt.Errorf("%s require %s %d.%d.%d or later: %w", scope, tool, minimum[0], minimum[1], minimum[2], err)
	}
	found := strings.TrimSpace(string(res.Stdout))
	version, ok := strings.CutPrefix(found, prefix)
	var major, minor, patch int
	n, _ := fmt.Sscanf(version, "%d.%d.%d", &major, &minor, &patch)
	older := major < minimum[0] || (major == minimum[0] &&
		(minor < minimum[1] || (minor == minimum[1] && patch < minimum[2])))
	if !ok || n != 3 || older {
		return fmt.Errorf("%s require %s %d.%d.%d or later; found %q", scope, tool, minimum[0], minimum[1], minimum[2], found)
	}
	return nil
}

func workspaceRoot(main string) (string, error) {
	var cfg struct {
		Workspaces struct {
			Root string `json:"root"`
		} `json:"workspaces"`
	}
	data, err := os.ReadFile(filepath.Join(main, "substrate.json"))
	if err == nil {
		if err := json.Unmarshal(data, &cfg); err != nil {
			return "", fmt.Errorf("read workspace root from substrate.json: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read workspace configuration: %w", err)
	}
	path := cfg.Workspaces.Root
	if path == "" {
		path = ".workspaces"
	}
	clean := filepath.Clean(path)
	if filepath.IsAbs(path) || vcs.HasParentSegment(path) || clean == "." || strings.ContainsFunc(path, unicode.IsControl) {
		return "", errors.New("workspaces.root must be a relative directory inside the repository without .. segments")
	}
	for i, part := range strings.Split(clean, string(filepath.Separator)) {
		if part == ".git" || part == ".jj" || (i == 0 && part == ".substrate") {
			return "", fmt.Errorf("workspaces.root cannot use %s", part)
		}
		main = filepath.Join(main, part)
		if info, err := os.Lstat(main); err == nil && !info.IsDir() {
			return "", fmt.Errorf("workspace parent %s must be a directory, not a symlink or file", main)
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("inspect workspace parent: %w", err)
		}
	}
	return clean, nil
}

func (r repository) gitDir(ctx context.Context) (string, error) {
	if r.Kind == vcs.KindJJ {
		return r.run(ctx, "--ignore-working-copy", "git", "root")
	}
	return r.meta, nil
}

func exclude(gitDir, root string) error {
	info := filepath.Join(gitDir, "info")
	if err := os.MkdirAll(info, 0o755); err != nil {
		return fmt.Errorf("create Git info directory: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(info, "exclude"), os.O_CREATE|os.O_APPEND|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("open Git exclude: %w", err)
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("lock Git exclude: %w", err)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return fmt.Errorf("read Git exclude: %w", err)
	}
	pattern := "/" + strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(filepath.ToSlash(root)) + "/"
	if strings.Contains("\n"+string(data)+"\n", "\n"+pattern+"\n") {
		return nil
	}
	if len(data) != 0 && data[len(data)-1] != '\n' {
		pattern = "\n" + pattern
	}
	if _, err := io.WriteString(f, pattern+"\n"); err != nil {
		return fmt.Errorf("update Git exclude: %w", err)
	}
	return nil
}
