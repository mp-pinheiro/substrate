package vcs

import (
	"context"
	"fmt"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/xshell"
)

const originPrefix = "refs/remotes/origin/"

func (r *Repo) OriginDefault(ctx context.Context) (string, error) {
	var gitArgs []string
	if r.Kind == KindJJ {
		res, err := xshell.RunInC(ctx, r.Root, "jj", "--ignore-working-copy", "git", "root")
		if err := xshell.Check(res, err); err != nil {
			return "", fmt.Errorf("vcs: resolve jj backing Git directory: %w", err)
		}
		gitArgs = []string{"--git-dir=" + trimTrailingNewlines(string(res.Stdout))}
	}
	ref, found, err := GitOptional(ctx, r.Root, append(gitArgs, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")...)
	if err != nil {
		return "", fmt.Errorf("vcs: read origin/HEAD: %w", err)
	}
	if !found {
		return "", nil
	}
	name, ok := strings.CutPrefix(ref, originPrefix)
	if !ok || name == "" || name == "HEAD" {
		return "", nil
	}
	res, err := xshell.RunInC(ctx, r.Root, "git", append(gitArgs, "for-each-ref", "--format=%(refname)", ref)...)
	if err := xshell.Check(res, err); err != nil {
		return "", fmt.Errorf("vcs: verify origin default %q: %w", name, err)
	}
	for _, found := range splitLines(string(res.Stdout)) {
		if found == ref {
			return name, nil
		}
	}
	return "", nil
}

func GitOptional(ctx context.Context, root string, args ...string) (string, bool, error) {
	res, err := xshell.RunInC(ctx, root, "git", args...)
	if err == nil && res.Code == 1 {
		return "", false, nil
	}
	if err := xshell.Check(res, err); err != nil {
		return "", false, fmt.Errorf("run git: %w", err)
	}
	return strings.TrimSpace(string(res.Stdout)), true, nil
}
