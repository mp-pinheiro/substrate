package enginecli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/mp-pinheiro/substrate/internal/gate"
	"github.com/mp-pinheiro/substrate/internal/kitver"
)

func docsReport(ctx context.Context, root string) error {
	if kitver.Major(root) < 1 {
		return nil
	}
	kit := filepath.Join(root, ".substrate")
	inventory, err := gate.BuildInventory(root, kit, "")
	if err != nil {
		return fmt.Errorf("docs report inventory: %w", err)
	}
	defer func() { _ = os.Remove(inventory) }()
	config := filepath.Join(root, "substrate.json")
	for _, name := range []string{"docs-scan.ts", "docs-extras.ts"} {
		helper := filepath.Join(kit, "profiles", "docs", "helpers", name)
		args := []string{"--config=/dev/null", "--no-env-file", helper, "report"}
		if name == "docs-extras.ts" {
			args = append(args, root, config, inventory)
		}
		cmd := exec.CommandContext(ctx, "bun", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "REPO_ROOT="+root, "CONFIG="+config, "INVENTORY="+inventory)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}
