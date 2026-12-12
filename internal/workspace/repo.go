package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"

	"github.com/mp-pinheiro/substrate/internal/checkout"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

const versionError = "workspace commands require a 1.x kit"

type repository struct {
	*vcs.Repo
	meta string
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
	target, err := open(ctx, root)
	if err != nil {
		return target, err
	}
	if target.meta != r.meta || target.Root != root {
		return target, fmt.Errorf("%s is not a checkout of this repository", root)
	}
	return target, nil
}

func (r repository) primary(ctx context.Context) (repository, error) {
	if r.own() {
		return r, nil
	}
	return r.sameCheckout(ctx, filepath.Dir(r.meta))
}

func (r repository) run(ctx context.Context, args ...string) (string, error) {
	res, err := xshell.RunInC(ctx, r.Root, string(r.Kind), args...)
	if err := xshell.Check(res, err); err != nil {
		return "", fmt.Errorf("%s %s: %w", r.Kind, args[0], err)
	}
	return strings.TrimRight(string(res.Stdout), "\n"), nil
}

func (r repository) trunk(ctx context.Context) (string, error) {
	var names string
	var err error
	if r.Kind == vcs.KindJJ {
		names, err = r.run(ctx, "--ignore-working-copy", "bookmark", "list", "-T", `if(!remote && present, name ++ "\n")`)
	} else {
		names, err = r.run(ctx, "for-each-ref", "--format=%(refname:lstrip=2)", "refs/heads/main", "refs/heads/master")
	}
	if err != nil {
		return "", err
	}
	for _, name := range []string{"main", "master"} {
		if strings.Contains("\n"+names+"\n", "\n"+name+"\n") {
			return name, nil
		}
	}
	return "", errors.New("no local main or master to use as trunk")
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

func (r repository) recorded() (Record, error) {
	rec, exists, err := Load(r.meta, r.Root)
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
	rec, err := r.recorded()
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

func (r repository) exclude(ctx context.Context, root string) error {
	gitDir := r.meta
	if r.Kind == vcs.KindJJ {
		var err error
		gitDir, err = r.run(ctx, "--ignore-working-copy", "git", "root")
		if err != nil {
			return err
		}
	}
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
