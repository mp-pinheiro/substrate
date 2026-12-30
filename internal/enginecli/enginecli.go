package enginecli

import (
	"context"
	"fmt"
	"os"
	"sort"

	"github.com/mp-pinheiro/substrate/internal/advisory"
	"github.com/mp-pinheiro/substrate/internal/authorpolicy"
	"github.com/mp-pinheiro/substrate/internal/baselinemerge"
	"github.com/mp-pinheiro/substrate/internal/completion"
	"github.com/mp-pinheiro/substrate/internal/debt"
	"github.com/mp-pinheiro/substrate/internal/enginepin"
	"github.com/mp-pinheiro/substrate/internal/engineselect"
	"github.com/mp-pinheiro/substrate/internal/gate"
	"github.com/mp-pinheiro/substrate/internal/hook"
	"github.com/mp-pinheiro/substrate/internal/maintenance"
	"github.com/mp-pinheiro/substrate/internal/receipt"
	"github.com/mp-pinheiro/substrate/internal/transaction"
	"github.com/mp-pinheiro/substrate/internal/upgrade"
	"github.com/mp-pinheiro/substrate/internal/workspace"
)

func Run(args []string, version string) int {
	if len(args) == 0 {
		fmt.Fprintf(os.Stderr, "usage: substrate-engine <command> [args]\n")
		return 2
	}
	if args[0] == "hook" && len(args) >= 2 && hook.IsBashPolicyHook(args[1]) {
		if code, stop := engineselect.MaybeWithModernSessionPin(args, version); stop {
			return code
		}
		hook.EngineVersion = version
		return hook.DispatchWithLegacyBash(context.Background(), args[1], args[2:], os.Stdin, func(payload []byte) (int, bool) {
			return engineselect.MaybeWithHookStdin(args, version, payload)
		})
	}
	if code, stop := engineselect.Maybe(args, version); stop {
		return code
	}
	switch args[0] {
	case "version":
		if _, err := fmt.Fprintf(os.Stdout, "%s\n", version); err != nil {
			fmt.Fprintf(os.Stderr, "substrate-engine: %v\n", err)
			return 2
		}
		return 0
	case "upgrade":
		return upgrade.Run(context.Background(), args[1:], version)
	case "completion":
		return completion.Script(args[1:])
	case "__complete":
		return completion.Complete(args[1:])
	case "receipt":
		return receipt.Dispatch(context.Background(), args[1:])
	case "gitleaks-deep-key":
		return runGitleaksDeepKey()
	case "pin":
		return runPin(args[1:], version)
	case "hook":
		if len(args) < 2 {
			fmt.Fprintf(os.Stderr, "usage: substrate-engine hook <name> [args]\n")
			return 2
		}
		hook.EngineVersion = version
		return hook.Dispatch(context.Background(), args[1], args[2:], os.Stdin)
	case "gate":
		return gate.Run(context.Background(), args[1:], version)
	case "baseline":
		return baselinemerge.Run(context.Background(), args[1:])
	case "advisory":
		root, err := os.Getwd()
		if err == nil {
			if len(args) == 2 && args[1] == "docs" {
				err = docsReport(context.Background(), root)
			} else {
				err = advisory.Run(context.Background(), os.Stdout, root, args[1:])
			}
		}
		if err != nil {
			return fail(err)
		}
		return 0
	case "author-policy":
		return authorpolicy.Run(context.Background(), args[1:], os.Stdin)
	case "markers":
		if err := gate.RunMarkers(context.Background(), os.Stdout); err != nil {
			return fail(err)
		}
		return 0
	case "comments":
		if err := debt.Run(context.Background(), os.Stdout, args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "substrate-engine: %v\n", err)
			return 2
		}
		return 0
	case "checkpoint":
		rc := transaction.RunCheckpoint(context.Background(), args[1:])
		if rc == transaction.ExitPreflight {
			return 2
		}
		return rc
	case "workspace":
		return workspace.Run(context.Background(), args[1:], os.Stdin, os.Stdout, os.Stderr)
	case "restructure":
		rc := transaction.RunRestructure(context.Background(), args[1:])
		if rc == transaction.ExitPreflight {
			return 2
		}
		return rc
	case "maintenance":
		if len(args) > 1 {
			switch args[1] {
			case "upgrade-preview":
				if len(args) != 3 {
					return fail(fmt.Errorf("usage: substrate-engine maintenance upgrade-preview <candidate kit directory>"))
				}
				if err := gate.UpgradePreview(context.Background(), args[2], os.Stdout); err != nil {
					return fail(err)
				}
				return 0
			case "verify-transition":
				if len(args) < 5 {
					fmt.Fprintf(os.Stderr, "usage: substrate-engine maintenance verify-transition <from> <to> <fingerprint>\n")
					return 2
				}
				if err := maintenance.VerifyTransition(args[2], args[3], args[4]); err != nil {
					fmt.Fprintf(os.Stderr, "substrate-engine: verify-transition: %v\n", err)
					return 1
				}
				return 0
			case "repository-receipt-matches":
				if err := maintenance.RepositoryReceiptMatches(""); err != nil {
					fmt.Fprintf(os.Stderr, "substrate-engine: repository-receipt-matches: %v\n", err)
					return 1
				}
				return 0
			case "receipt-matches":
				if err := maintenance.ReceiptMatches(); err != nil {
					fmt.Fprintf(os.Stderr, "substrate-engine: receipt-matches: %v\n", err)
					return 1
				}
				return 0
			case "external-status":
				if len(args) < 4 {
					fmt.Fprintf(os.Stderr, "usage: substrate-engine maintenance external-status <repoRuntime|userHarness> <status>\n")
					return 2
				}
				if err := maintenance.RecordExternalStatus(args[2], args[3]); err != nil {
					fmt.Fprintf(os.Stderr, "substrate-engine: external-status: %v\n", err)
					return 1
				}
				return 0
			}
		}
		rc := maintenance.RunMaintenance(context.Background(), args[1:])
		if rc == maintenance.ExitPreflight {
			return 2
		}
		return rc
	case "capabilities":
		caps := []string{"advisory", "author-policy", "baseline", "capabilities", "checkpoint", "comments", "gate", "gitleaks-deep-key", "hook", "hook.bash-policy", "maintenance", "maintenance.external-phases", "markers", "pin", "receipt", "restructure", "version", "workspace"}
		sort.Strings(caps)
		for _, c := range caps {
			if _, err := fmt.Fprintf(os.Stdout, "%s\n", c); err != nil {
				fmt.Fprintf(os.Stderr, "substrate-engine: %v\n", err)
				return 2
			}
		}
		return 0
	default:
		fmt.Fprintf(os.Stderr, "substrate-engine: unknown command: %s\n", args[0])
		return 2
	}
}

func runGitleaksDeepKey() int {
	repoRoot, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	key, err := receipt.GitleaksDeepKey(context.Background(), repoRoot)
	if err != nil {
		return fail(err)
	}
	return printLine(key)
}

func runPin(args []string, version string) int {
	if len(args) < 1 || args[0] != "emit" {
		fmt.Fprintf(os.Stderr, "usage: substrate-engine pin emit\n")
		return 1
	}
	exePath, err := os.Executable()
	if err != nil {
		return fail(err)
	}
	pin, err := enginepin.Emit(exePath, version)
	if err != nil {
		return fail(err)
	}
	return printLine(string(pin))
}

func printLine(s string) int {
	if _, err := fmt.Fprintf(os.Stdout, "%s\n", s); err != nil {
		return fail(err)
	}
	return 0
}

func fail(err error) int {
	fmt.Fprintf(os.Stderr, "substrate-engine: %v\n", err)
	return 1
}
