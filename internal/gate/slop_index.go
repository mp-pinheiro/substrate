package gate

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/slop"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

func CheckStagedSlop(ctx context.Context, root string, major int) error {
	base, err := GitHeadBase(ctx, root)
	if err != nil {
		return fmt.Errorf("comment gate: %w", err)
	}
	git := baseGit{root: root}
	staged, err := git.run(ctx, "write-tree")
	if err := xshell.Check(staged, err); err != nil {
		return fmt.Errorf("read staged tree: %w", err)
	}
	if base.Tree != "" {
		base.Description = "the committed version"
	}
	in := slopGateInputs{
		base:      base,
		candidate: Base{Tree: strings.TrimSpace(string(staged.Stdout)), git: git, Description: "the Git index"},
		kitMajor:  major,
	}
	if err := in.load(ctx, filepath.Join(root, ".substrate")); err != nil {
		return err
	}
	var output []string
	for _, check := range [...]struct {
		name string
		kind slop.Kind
	}{{commentsCheck, slop.KindSource}, {proseCheck, slop.KindMarkdown}} {
		if in.cfg.SlopCheckDisabled(check.name) {
			continue
		}
		rc, _, message, _ := in.scanSlopFiles(ctx, root, nil, check.kind, false)
		if rc >= 2 {
			return errors.New(message)
		}
		if rc == 1 {
			output = append(output, message)
		}
	}
	if len(output) != 0 {
		return errors.New(strings.Join(output, "\n"))
	}
	return nil
}
