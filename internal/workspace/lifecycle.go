package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/mp-pinheiro/substrate/internal/checkout"
	"github.com/mp-pinheiro/substrate/internal/lifecycle"
	"github.com/mp-pinheiro/substrate/internal/vcs"
)

func (r repository) create(ctx context.Context, primary repository, opts options, layout jjWorkspaceLayout) (Record, error) {
	var rec Record
	if opts.name == "" || filepath.Base(opts.name) != opts.name || opts.name == "." || opts.name == ".." ||
		strings.HasPrefix(opts.name, "-") || strings.TrimSpace(opts.name) != opts.name || strings.ContainsFunc(opts.name, unicode.IsControl) {
		return rec, fmt.Errorf("invalid workspace name %q", opts.name)
	}
	bookmark := opts.bookmark
	if bookmark == "" {
		bookmark = opts.name
	}
	if err := r.validateBookmark(ctx, bookmark); err != nil {
		return rec, err
	}
	source := r
	if r.Kind != primary.Kind {
		source = primary
	}
	from := opts.rev
	if from == "HEAD" && source.Kind == vcs.KindJJ {
		from = "@-"
	}
	var base string
	var err error
	if from != "" {
		if base, err = source.revision(ctx, from); err != nil {
			return rec, err
		}
	}
	trunk, err := source.trunk(ctx)
	if err != nil && (from == "" || !errors.Is(err, errNoTrunk)) {
		return rec, err
	}
	if from == "" {
		base = trunk.rev
	}
	if err := trunk.claims(bookmark); err != nil {
		return rec, err
	}
	relativeRoot, err := workspaceRoot(primary.Root)
	if err != nil {
		return rec, err
	}
	path := filepath.Join(primary.Root, relativeRoot, opts.name)
	rec = Record{Path: path, Name: opts.name, Bookmark: bookmark, Base: base, Trunk: bookmark == trunk.name, CreatedAt: time.Now().UTC()}
	if err := primary.checkAvailable(rec, false); err != nil {
		return rec, err
	}
	if _, err := os.Lstat(path); err == nil {
		return rec, fmt.Errorf("workspace path %s already exists", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return rec, fmt.Errorf("inspect workspace path: %w", err)
	}
	gitDir := layout.gitDir
	if primary.Kind == vcs.KindGit {
		gitDir = primary.meta
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return rec, fmt.Errorf("create workspace parent: %w", err)
	}
	if err := exclude(gitDir, relativeRoot); err != nil {
		return rec, err
	}
	if primary.Kind == vcs.KindJJ {
		args := make([]string, 0, 9)
		args = append(args, "workspace", "add")
		if layout.colocated {
			args = append(args, "--colocate")
		}
		_, err = source.run(ctx, append(args, "--name", rec.Name, "-r", base, "--", path)...)
	} else {
		_, err = source.run(ctx, "worktree", "add", "-b", bookmark, "--", path, base)
	}
	if err != nil {
		return rec, err
	}
	if primary.Kind == vcs.KindJJ {
		created := repository{&vcs.Repo{Root: path, Kind: vcs.KindJJ}, primary.meta}
		err = created.configureJJ(ctx, rec.Trunk)
	}
	if err == nil {
		err = Save(primary.meta, rec)
	}
	if err != nil {
		return rec, errors.Join(err, source.rollbackCreation(ctx, rec))
	}
	return rec, nil
}

func (r repository) rollbackCreation(ctx context.Context, rec Record) error {
	if err := r.removeVCS(ctx, rec); err != nil {
		return err
	}
	if r.Kind == vcs.KindGit {
		_, err := r.run(ctx, "update-ref", "-d", "refs/heads/"+rec.Bookmark, rec.Base)
		return err
	}
	return nil
}

func (r repository) checkAvailable(rec Record, updating bool) error {
	all, err := records(r.meta)
	if err != nil {
		return err
	}
	for _, other := range all {
		if other.Path == rec.Path {
			if updating {
				continue
			}
			return fmt.Errorf("workspace path %s is already registered", rec.Path)
		}
		if other.Name == rec.Name {
			return fmt.Errorf("workspace name %s is already registered at %s", rec.Name, other.Path)
		}
		if !rec.Trunk && other.Bookmark == rec.Bookmark {
			return fmt.Errorf("%s is already the publication bookmark for %s", rec.Bookmark, other.Path)
		}
	}
	return nil
}

func (r repository) adopt(ctx context.Context, primary repository, bookmark string) (Record, error) {
	var rec Record
	if r.own() {
		return rec, errors.New("the primary checkout uses its existing publication rule")
	}
	if err := r.validateBookmark(ctx, bookmark); err != nil {
		return rec, err
	}
	trunk, err := r.trunk(ctx)
	if err != nil {
		return rec, err
	}
	rec, exists, err := Load(primary.meta, r.Root)
	if err != nil {
		return rec, err
	}
	if !exists {
		base, err := r.adoptionBase(ctx, trunk)
		if err != nil {
			return rec, err
		}
		name := filepath.Base(r.Root)
		if r.Kind == vcs.KindJJ {
			name, err = r.run(ctx, "--ignore-working-copy", "workspace", "list", "-T", `if(current_workspace, name ++ "\n")`)
			if err != nil {
				return rec, err
			}
			if name == "" {
				return rec, fmt.Errorf("cannot find the jj workspace name for %s", r.Root)
			}
		}
		rec = Record{Path: r.Root, Name: name, Base: base, CreatedAt: time.Now().UTC()}
	}
	if err := trunk.claims(bookmark); err != nil {
		return rec, err
	}
	rec.Bookmark = bookmark
	rec.Trunk = bookmark == trunk.name
	if err := primary.checkAvailable(rec, true); err != nil {
		return rec, err
	}
	if r.Kind == vcs.KindJJ {
		err = r.configureJJ(ctx, rec.Trunk)
	} else {
		err = r.switchBranch(ctx, bookmark)
	}
	if err != nil {
		return rec, err
	}
	return rec, Save(primary.meta, rec)
}

func (r repository) switchBranch(ctx context.Context, name string) error {
	if branch, err := r.branch(ctx); err == nil && branch == name {
		return nil
	}
	rev, err := r.branchRevision(ctx, name)
	if err != nil {
		return err
	}
	if rev == "" {
		_, err = r.run(ctx, "switch", "-c", name)
		return err
	}
	head, err := r.tip(ctx)
	if err != nil {
		return err
	}
	if head != rev {
		return fmt.Errorf("%s already points to another commit; choose a new publication bookmark", name)
	}
	_, err = r.run(ctx, "switch", "--no-guess", "--", name)
	return err
}

func (r repository) adoptionBase(ctx context.Context, trunk trunkTarget) (string, error) {
	if r.Kind == vcs.KindGit {
		return r.run(ctx, "merge-base", "HEAD", trunk.rev)
	}
	return r.jjRevision(ctx, fmt.Sprintf("heads(::(%s) & ::(@-))", trunk.rev))
}

func (r repository) done(ctx context.Context, rec Record) error {
	target, err := r.sameCheckout(ctx, rec.Path)
	if err != nil {
		return err
	}
	if target.own() {
		return errors.New("cannot remove the primary checkout")
	}
	changes, err := target.LiteralChanges(ctx)
	if err != nil {
		return fmt.Errorf("inspect working-copy changes: %w", err)
	}
	ledgers, err := lifecycle.SessionCheckouts(target.meta, "")
	if err != nil {
		return fmt.Errorf("inspect workspace ledgers: %w", err)
	}
	if len(changes) > 0 {
		sessions := pendingSessions(target.Root, ledgers, changes)
		if len(sessions) > 0 {
			return fmt.Errorf("%s has pending owned work for %s; checkpoint it before removing the workspace", rec.Name, strings.Join(sessions, ", "))
		}
		return fmt.Errorf("%s has uncommitted changes; preserve them before removing the workspace", rec.Name)
	}
	trunk, err := target.trunk(ctx)
	if err != nil {
		return err
	}
	tip, err := target.tip(ctx)
	if err != nil {
		return err
	}
	unpushed, err := target.unpushed(ctx, rec, tip, trunk)
	if err != nil {
		return err
	}
	if unpushed != 0 {
		return fmt.Errorf("%s has unpushed commits (%d); publish them before removing the workspace", rec.Name, unpushed)
	}
	remover := repository{&vcs.Repo{Root: r.Root, Kind: target.Kind}, r.meta}
	if err := remover.removeVCS(ctx, rec); err != nil {
		return err
	}
	var registryErr error
	if target.meta != r.meta {
		registryErr = Remove(r.meta, rec.Path)
	}
	return errors.Join(registryErr, os.RemoveAll(checkout.Dir(target.meta, rec.Path)), os.RemoveAll(lifecycle.StateDir(target.meta, rec.Path)))
}

func (r repository) removeVCS(ctx context.Context, rec Record) error {
	if r.Kind == vcs.KindGit {
		_, err := r.run(ctx, "worktree", "remove", "--", rec.Path)
		return err
	}
	path, err := r.run(ctx, "--ignore-working-copy", "workspace", "root", "--name", rec.Name)
	if err != nil {
		return err
	}
	if checkout.Canonical(path) != rec.Path {
		return fmt.Errorf("jj workspace %s is now at %s, not %s", rec.Name, path, rec.Path)
	}
	_, err = r.run(ctx, "workspace", "remove", "--", rec.Name)
	return err
}
