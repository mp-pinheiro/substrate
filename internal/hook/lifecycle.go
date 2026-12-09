package hook

import (
	"context"
	"io"

	"github.com/mp-pinheiro/substrate/internal/lifecycle"
)

func dispatchLifecycle(ctx context.Context, e env, args []string, stdin io.Reader) int {
	repo, err := e.repo()
	if err != nil {
		if len(args) > 0 && (args[0] == "blocked" || args[0] == "blocked-stop") {
			writeResult(nil, []byte(err.Error()+"\n"))
			return 2
		}
		return 0
	}
	eng := lifecycle.New(e.paths(), repo)
	res := eng.Run(ctx, args, stdin)
	writeResult(res.Stdout, res.Stderr)
	return res.Code
}
