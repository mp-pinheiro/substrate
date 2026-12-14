package hook

import (
	"context"

	"github.com/mp-pinheiro/substrate/internal/lifecycle"
)

func observeBash(ctx context.Context, roots []string, payload []byte) int {
	var code int
	for _, root := range roots {
		code = max(code, dispatchLifecycle(ctx, bashTargetEnv(root), []string{"observe"}, payload))
	}
	return code
}

func dispatchLifecycle(ctx context.Context, e env, args []string, payload []byte) int {
	repo, err := e.repo()
	if err != nil {
		if len(args) > 0 && (args[0] == "blocked" || args[0] == "blocked-stop") {
			writeResult(nil, []byte(err.Error()+"\n"))
			return 2
		}
		return 0
	}
	eng := lifecycle.New(e.paths(), repo)
	res := eng.Run(ctx, args, payload)
	writeResult(res.Stdout, res.Stderr)
	return res.Code
}
