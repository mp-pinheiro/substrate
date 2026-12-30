package upgrade

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/engineselect"
	"github.com/mp-pinheiro/substrate/internal/logx"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type installation struct {
	path      string
	version   string
	published bool
	install   func(ctx context.Context, version string) error
}

func installed(running string) installation {
	version, _, _ := strings.Cut(running, "+")
	kit := os.Getenv("SUBSTRATE_KIT_ROOT")
	if engineselect.Published(os.Getenv("SUBSTRATE_KIT_SOURCE")) {
		if exe, err := os.Executable(); err == nil {
			return installation{path: exe, version: version, published: true, install: binary(exe).install}
		}
	}
	if kit != "" && exists(filepath.Join(kit, ".git")) {
		return installation{path: filepath.Join(kit, "bin", "substrate"), version: version, install: checkout(kit).install}
	}
	return installation{path: filepath.Join(kit, "bin", "substrate"), version: version, install: func(context.Context, string) error {
		return errors.New("this command is an unpublished build; install a release with: go install github.com/mp-pinheiro/substrate/cmd/substrate@latest")
	}}
}

type binary string

func (b binary) install(_ context.Context, version string) error {
	engine, err := engineselect.Install(version)
	if err != nil {
		return fmt.Errorf("download substrate %s: %w", version, err)
	}
	data, err := os.ReadFile(engine)
	if err != nil {
		return fmt.Errorf("read the downloaded command: %w", err)
	}
	if err := xshell.WriteFileAtomicPreservingMode(string(b), data, 0o755); err != nil {
		return fmt.Errorf("replace %s: %w", b, err)
	}
	return nil
}

type checkout string

func (c checkout) git(ctx context.Context, args ...string) (string, error) {
	res, err := xshell.RunIn(ctx, string(c), "git", args...)
	if err := xshell.Check(res, err); err != nil {
		return "", fmt.Errorf("git %s in %s: %w", args[0], c, err)
	}
	return strings.TrimSpace(string(res.Stdout)), nil
}

func (c checkout) published(ctx context.Context, version string) (string, error) {
	if _, err := c.git(ctx, "fetch", "--quiet", "origin"); err != nil {
		return "", err
	}
	if _, err := c.git(ctx, "fetch", "--quiet", "--no-tags", "origin", "refs/tags/v"+version); err != nil {
		return "", fmt.Errorf("fetch v%s from the kit's origin: %w", version, err)
	}
	commit, err := c.git(ctx, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil {
		return "", err
	}
	for _, trunk := range []string{"origin/main", "origin/master"} {
		if _, err := c.git(ctx, "rev-parse", "--verify", "--quiet", trunk); err != nil {
			continue
		}
		if _, err := c.git(ctx, "merge-base", "--is-ancestor", commit, trunk); err != nil {
			return "", fmt.Errorf("v%s is not on %s, so repositories cannot vendor it", version, trunk)
		}
		return commit, nil
	}
	return "", fmt.Errorf("the origin of %s has no main or master branch", c)
}

func (c checkout) install(ctx context.Context, version string) error {
	if exists(filepath.Join(string(c), ".jj")) {
		return fmt.Errorf("the command runs from the jj checkout at %s; move that checkout to v%s yourself", c, version)
	}
	dirty, err := c.git(ctx, "status", "--porcelain")
	if err != nil {
		return err
	}
	if dirty != "" {
		return fmt.Errorf("the kit checkout at %s has local changes; commit or discard them first", c)
	}
	commit, err := c.published(ctx, version)
	if err != nil {
		return err
	}
	if _, err := c.git(ctx, "merge-base", "--is-ancestor", "HEAD", commit); err != nil {
		return fmt.Errorf("the kit checkout at %s has commits that v%s lacks; move it yourself", c, version)
	}
	engine, err := c.build(ctx, commit, version)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(engine) }()
	move := []string{"switch", "--quiet", "--detach", commit}
	if _, err := c.git(ctx, "symbolic-ref", "--quiet", "HEAD"); err == nil {
		move = []string{"merge", "--quiet", "--ff-only", commit}
	}
	if _, err := c.git(ctx, move...); err != nil {
		return err
	}
	if err := os.Rename(engine, filepath.Join(string(c), "build", "substrate-engine")); err != nil {
		return fmt.Errorf("install the v%s engine: %w", version, err)
	}
	logx.Out().Infof("the kit checkout at %s is at %s; a script that pins it needs the same commit", c, commit)
	return nil
}

func (c checkout) build(ctx context.Context, commit, version string) (string, error) {
	work, err := os.MkdirTemp("", "substrate-kit-")
	if err != nil {
		return "", fmt.Errorf("stage v%s: %w", version, err)
	}
	defer func() { _ = os.RemoveAll(work) }()
	tree := filepath.Join(work, "kit")
	if _, err := c.git(ctx, "worktree", "add", "--quiet", "--detach", tree, commit); err != nil {
		return "", err
	}
	defer func() { _, _ = c.git(ctx, "worktree", "remove", "--force", tree) }()
	stamp, err := os.ReadFile(filepath.Join(tree, "VERSION"))
	if err != nil {
		return "", fmt.Errorf("read the version of v%s: %w", version, err)
	}
	if stamped := strings.TrimSpace(string(stamp)); stamped != version {
		return "", fmt.Errorf("v%s carries kit %s, and a kit checkout can only follow stable releases", version, stamped)
	}
	engine := filepath.Join(string(c), "build", "substrate-engine-"+version)
	if err := os.MkdirAll(filepath.Dir(engine), 0o755); err != nil {
		return "", fmt.Errorf("stage v%s: %w", version, err)
	}
	res, err := xshell.RunIn(ctx, tree, "bash", "core/build-engine.sh", version, engine)
	if err := xshell.Check(res, err); err != nil {
		return "", fmt.Errorf("build the v%s engine: %w", version, err)
	}
	return engine, nil
}
