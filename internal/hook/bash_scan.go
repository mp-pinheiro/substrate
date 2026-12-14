package hook

import (
	"context"
	"fmt"
	"strings"
)

func scanBashTargets(ctx context.Context, targets []string, payload hookPayload) int {
	if len(targets) == 1 {
		return dispatchChangedFilesScan(ctx, bashTargetEnv(targets[0]), payload)
	}
	var blocks, warnings strings.Builder
	for _, root := range targets {
		stdout, stderr, code := changedFilesScan(ctx, bashTargetEnv(root), payload)
		if code != 0 {
			if text := strings.TrimSpace(string(stderr)); text != "" {
				fmt.Fprintf(&blocks, "Checkout %s\n%s\n", root, text)
			}
			continue
		}
		if v, malformed := decodePayload(stdout); !malformed {
			if text, _ := jqAlt(v, "hookSpecificOutput.additionalContext"); text != "" {
				fmt.Fprintf(&warnings, "Checkout %s\n%s\n", root, text)
			}
		}
	}
	stdout, stderr, code := slopScanOutput(blocks.String(), warnings.String())
	writeResult(stdout, stderr)
	return code
}
