package baselinemerge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/vcs"
)

const baselinePath = "substrate-baseline.json"

type resolution struct {
	changed bool
	other   bool
}

func Run(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return usage()
	}
	var onto string
	switch args[0] {
	case "merge":
		if len(args) != 4 && len(args) != 5 {
			return usage()
		}
	case "resolve":
		if len(args) != 1 {
			if len(args) != 3 || args[1] != "--onto" || args[2] == "" {
				return usage()
			}
			onto = args[2]
		}
	default:
		return usage()
	}
	root, err := checkoutRoot()
	if err != nil {
		return fail(err)
	}
	if args[0] == "resolve" {
		return Resolve(ctx, root, onto)
	}
	if kitver.Major(root) < 1 {
		return fail(fmt.Errorf("baseline merge requires a 1.x kit"))
	}
	path := baselinePath
	if len(args) == 5 {
		path = args[4]
	}
	code, err := mergeDriver(ctx, root, args[1], args[2], args[3], path)
	if err != nil {
		return fail(err)
	}
	return code
}

func Resolve(ctx context.Context, root, onto string) int {
	if kitver.Major(root) < 1 {
		return fail(fmt.Errorf("baseline resolve requires a 1.x kit"))
	}
	repo, err := vcs.Detect(root)
	if err != nil {
		return fail(err)
	}
	gitPresent, err := exists(filepath.Join(root, ".git"))
	if err != nil {
		return fail(err)
	}
	var state gitOperation
	if gitPresent || repo.Kind == vcs.KindGit {
		state, err = gitState(ctx, root)
		if err != nil {
			return fail(err)
		}
	}
	useGit := state != gitIdle || repo.Kind == vcs.KindGit
	var result resolution
	if useGit {
		result, err = resolveGit(ctx, root, onto, state)
	} else {
		result, err = resolveJJ(ctx, root, onto)
	}
	if err != nil {
		return fail(err)
	}
	if result.other {
		fmt.Fprintln(os.Stderr, "Other conflicts remain. Resolve them before running the gate.")
		return 1
	}
	if result.changed {
		if useGit {
			fmt.Fprintln(os.Stderr, "Restored the trunk baseline. Complete the Git rebase or merge, then checkpoint or run substrate gate.")
		} else {
			fmt.Fprintln(os.Stderr, "Restored the trunk baseline. Checkpoint or run substrate gate.")
		}
	}
	return 0
}

func checkoutRoot() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("find checkout: %w", err)
	}
	for dir := cwd; ; dir = filepath.Dir(dir) {
		for _, marker := range [...]string{".git", ".jj"} {
			found, err := exists(filepath.Join(dir, marker))
			if err != nil {
				return "", err
			}
			if found {
				return dir, nil
			}
		}
		if filepath.Dir(dir) == dir {
			return "", fmt.Errorf("no Git or jj checkout from %s", cwd)
		}
	}
}

func exists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return err == nil, nil
	}
	return false, fmt.Errorf("check %s: %w", path, err)
}

func usage() int {
	fmt.Fprintln(os.Stderr, "usage: substrate-engine baseline merge <base> <ours> <theirs> [<path>]")
	fmt.Fprintln(os.Stderr, "       substrate-engine baseline resolve [--onto <rev>]")
	return 2
}

func fail(err error) int {
	fmt.Fprintf(os.Stderr, "substrate-engine baseline: %v\n", err)
	return 2
}

type acceptance struct {
	From   json.Number `json:"from"`
	To     json.Number `json:"to"`
	At     string      `json:"at"`
	Reason string      `json:"reason"`
}

func accepted(data []byte) map[string]acceptance {
	var doc struct {
		Accepted map[string]acceptance `json:"accepted"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return nil
	}
	return doc.Accepted
}

func reportDiscarded(w io.Writer, trunk, branch []byte) {
	discarded := accepted(branch)
	if len(discarded) == 0 {
		return
	}
	carried := accepted(trunk)
	var keys []string
	for key, entry := range discarded {
		if kept, ok := carried[key]; !ok || kept != entry {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		entry := discarded[key]
		_, _ = fmt.Fprintf(w, "Earlier branch acceptance for %q (%s to %s on %s) was not applied. Reason %q\n", key, entry.From, entry.To, entry.At, entry.Reason)
	}
}
