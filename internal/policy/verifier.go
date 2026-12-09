package policy

import (
	"fmt"
	"path/filepath"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/verifier"
)

func ConfigureVerifier(cfg *config.Config, substrateDir string, major int) error {
	if major < 1 || cfg == nil || !cfg.Present {
		return nil
	}
	p, err := verifier.Load(filepath.Join(substrateDir, "profiles"), cfg)
	if err != nil {
		return fmt.Errorf("configure verifier: %w", err)
	}
	cfg.VerifierAsks = p.Asks
	return nil
}
