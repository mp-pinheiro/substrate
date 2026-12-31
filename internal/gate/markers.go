package gate

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/mp-pinheiro/substrate/internal/comments"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/slop"
	"github.com/mp-pinheiro/substrate/internal/verifier"
)

type advisoryTree struct {
	root  string
	cfg   *config.Config
	lm    *config.LangMap
	paths []string
}

func advisoryInputs(root, vendor string) (*advisoryTree, error) {
	cfg, err := config.LoadConfig(filepath.Join(root, "substrate.json"))
	if err != nil {
		return nil, fmt.Errorf("advisory: load config: %w", err)
	}
	lm, err := config.LoadLangMap(filepath.Join(vendor, "langmap.json"))
	if err != nil {
		return nil, fmt.Errorf("advisory: load langmap: %w", err)
	}
	inventory, err := BuildInventory(root, vendor, "")
	if err != nil {
		return nil, err
	}
	defer os.Remove(inventory)
	paths, err := readInventory(inventory)
	if err != nil {
		return nil, err
	}
	return &advisoryTree{root: root, cfg: cfg, lm: lm, paths: paths}, nil
}

func (tree *advisoryTree) sourcePaths() []string {
	unscanned := newUnscannedPaths(tree.cfg.Unscanned)
	var source []string
	for _, path := range tree.paths {
		if !unscanned.match(path) {
			source = append(source, path)
		}
	}
	return source
}

func RunMarkers(ctx context.Context, out io.Writer) error {
	vendor, root, err := ResolveRoots()
	if err != nil {
		return err
	}
	if kitver.Major(root) < 1 {
		return nil
	}
	tree, err := advisoryInputs(root, vendor)
	if err != nil {
		return err
	}
	source := tree.sourcePaths()
	scanner := slop.NewScanner(tree.cfg)
	report, err := scanner.Markers(ctx, tree.lm, root, source, false)
	if err != nil {
		return fmt.Errorf("marker scan: %w", err)
	}
	rows, err := includeSkipMarkers(tree, vendor, report.Markers)
	if err != nil {
		return err
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Name != rows[j].Name {
			return rows[i].Name < rows[j].Name
		}
		return rows[i].Line < rows[j].Line
	})
	for _, m := range rows {
		status := "other"
		if m.Unused {
			status = "unused"
		} else if m.Kind == "comment" || m.Kind == "skip" {
			status = "used"
		}
		if _, err := fmt.Fprintf(out, "%s\t%s:%d\tgate:allow-%s\n", status, m.Name, m.Line, m.Kind); err != nil {
			return fmt.Errorf("write marker: %w", err)
		}
	}
	return nil
}

func includeSkipMarkers(tree *advisoryTree, vendor string, rows []comments.Marker) ([]comments.Marker, error) {
	policy, err := verifier.Load(filepath.Join(vendor, "profiles"), tree.cfg)
	if err != nil {
		return nil, fmt.Errorf("marker scan: %w", err)
	}
	found, err := policy.Suppressions(tree.root, tree.paths)
	if err != nil {
		return nil, fmt.Errorf("marker scan: %w", err)
	}
	type position struct {
		name string
		line int
	}
	positions := make(map[position]int)
	for i, m := range rows {
		if m.Kind == "skip" {
			rows[i].Unused = true
			positions[position{m.Name, m.Line}] = i
		}
	}
	for _, loc := range found {
		if index, ok := positions[position{loc.Path, loc.Line}]; ok {
			rows[index].Unused = !loc.Suppressed
		} else {
			rows = append(rows, comments.Marker{Name: loc.Path, Line: loc.Line, Kind: "skip", Unused: !loc.Suppressed})
		}
	}
	return rows, nil
}
