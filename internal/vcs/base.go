package vcs

import (
	"context"

	"github.com/mp-pinheiro/substrate/internal/xshell"
)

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
