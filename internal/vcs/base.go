package vcs

import (
	"context"

	"github.com/mp-pinheiro/substrate/internal/xshell"
)

func (r *Repo) BaseContent(ctx context.Context, path string) (string, bool) {
	attempts := [][]string{{"git", "show", "HEAD:" + path}}
	if r.Kind == KindJJ {
		attempts = [][]string{
			{"jj", "file", "show", "--no-pager", "-r", "@-", path},
			{"jj", "cat", "--no-pager", "-r", "@-", path},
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
