package vcs

import (
	"context"
	"fmt"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

func (r *Repo) JJFirstWorkingParent(ctx context.Context) (string, error) {
	res, err := xshell.RunInC(ctx, r.Root, "jj", "--ignore-working-copy", "--no-pager", "log", "-r", "@", "--no-graph", "-T", `parents.first().commit_id()`)
	if err := xshell.Check(res, err); err != nil {
		return "", fmt.Errorf("resolve Jujutsu working-copy parent: %w", err)
	}
	rev := strings.TrimSpace(string(res.Stdout))
	if rev == "" {
		return "", fmt.Errorf("the Jujutsu working copy has no parent")
	}
	return rev, nil
}

func (r *Repo) WorkingParentRevision(ctx context.Context) (string, error) {
	if r.Kind == KindJJ {
		return r.JJFirstWorkingParent(ctx)
	}
	return "HEAD", nil
}

func (r *Repo) SlopKitV1(ctx context.Context) bool {
	return kitver.Major(r.Root) >= 1 || r.CommittedSlopKitV1(ctx)
}

func (r *Repo) CommittedSlopKitV1(ctx context.Context) bool {
	rev, err := r.WorkingParentRevision(ctx)
	if err != nil {
		return false
	}
	const version = ".substrate/VERSION"
	var result xshell.Result
	if r.Kind == KindJJ {
		result, err = xshell.RunInC(ctx, r.Root, "jj", "--ignore-working-copy", "--no-pager", "file", "show", "-r", rev, version)
	} else {
		result, err = xshell.RunInC(ctx, r.Root, "git", "cat-file", "blob", rev+":"+version)
	}
	return err == nil && result.Code == 0 && kitver.ParseMajor(string(result.Stdout)) >= 1
}

func (r *Repo) BaseContent(ctx context.Context, path, rev string) (string, bool) {
	if rev == "" {
		rev = "HEAD"
		if r.Kind == KindJJ {
			rev = "@-"
		}
	}
	attempts := [][]string{{"git", "show", rev + ":" + path}}
	if r.Kind == KindJJ {
		file := JJFilePatterns([]string{path})[0]
		attempts = [][]string{
			{"jj", "file", "show", "--no-pager", "-r", rev, file},
			{"jj", "cat", "--no-pager", "-r", rev, file},
		}
	}
	for _, argv := range attempts {
		res, err := xshell.RunInC(ctx, r.Root, argv[0], argv[1:]...)
		if err == nil && res.Code == 0 {
			return string(res.Stdout), true
		}
	}
	return "", false
}
