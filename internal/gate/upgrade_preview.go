package gate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/comments"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/lazyre"
	"github.com/mp-pinheiro/substrate/internal/policy"
	"github.com/mp-pinheiro/substrate/internal/slop"
	"github.com/mp-pinheiro/substrate/internal/verifier"
)

func UpgradePreview(ctx context.Context, vendor string, out io.Writer) error {
	_, root, err := ResolveRoots()
	if err != nil {
		return err
	}
	tree, err := advisoryInputs(root, vendor)
	if err != nil {
		return err
	}
	source := tree.sourcePaths()
	markers, err := comments.NewScanner(tree.cfg).Markers(ctx, tree.lm, root, source, true)
	if err != nil {
		return fmt.Errorf("preview comment exemptions: %w", err)
	}
	newComments, flaggedProse, err := previewDebt(ctx, tree)
	if err != nil {
		return err
	}
	checks, err := verifier.Load(filepath.Join(vendor, "profiles"), tree.cfg)
	if err != nil {
		return fmt.Errorf("preview verifier policy: %w", err)
	}
	locations, err := checks.Scan(root, tree.paths)
	if err != nil {
		return fmt.Errorf("preview test markers: %w", err)
	}
	oracles, err := legacyOracles(root)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("Substrate 1.0 upgrade preview (no changes applied)\n")
	previewSection(&b, "Plan oracles containing a literal exit 3", oracles)
	var changed []string
	for _, finding := range markers.New {
		changed = append(changed, fmt.Sprintf("%s:%d (%s)", finding.Name, finding.Line, finding.Rule))
	}
	previewSection(&b, "Comments losing a marker exemption", changed)
	previewSection(&b, "Comments newly flagged by 1.x rules", newComments)
	previewSection(&b, "Prose findings in governed Markdown", flaggedProse)
	previewSection(&b, "Test skip and focus markers per file", describeLocations(locations))
	var asks []string
	for _, rel := range tree.paths {
		if checks.Asks(rel) && policy.ProtectPaths(policy.Input{FilePath: rel}, tree.cfg, root).Level == policy.LevelAllow {
			asks = append(asks, rel)
		}
	}
	previewSection(&b, "Tracked paths newly requiring approval", asks)
	previewSection(&b, "Verifier paths requiring approval on creation or edit", checks.AskGlobs())
	if !tree.cfg.PathRulesValid(1) {
		problems, err := config.InvalidPathEntries(filepath.Join(root, "substrate.json"))
		if err != nil {
			return fmt.Errorf("preview path lists: %w", err)
		}
		previewSection(&b, "Path entries to fix before updating", problems)
	}
	b.WriteString("Shell writes to governed files are checked inside compound commands. Use the maintenance transaction for the baseline and vendored kit. Reads remain allowed. Headless agents cannot approve verifier edits.\n")
	if _, err := io.WriteString(out, b.String()); err != nil {
		return fmt.Errorf("write upgrade preview: %w", err)
	}
	return nil
}

func previewDebt(ctx context.Context, tree *advisoryTree) (commentRows, proseRows []string, err error) {
	if err := tree.cfg.PolicyErr(); err != nil {
		return nil, nil, fmt.Errorf("preview comment and prose policy: %w", err)
	}
	scanner, legacy := slop.NewScanner(tree.cfg), comments.NewScanner(tree.cfg)
	for _, rel := range tree.paths {
		if tree.cfg.Unscans(rel) {
			continue
		}
		content, err := os.ReadFile(filepath.Join(tree.root, rel))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("preview debt: read %s: %w", rel, err)
		}
		kind := slop.Classify(tree.cfg, tree.lm, rel, content)
		if kind == slop.KindNone {
			continue
		}
		current, err := slop.Scan(ctx, scanner, tree.cfg, tree.lm, rel, kind, content)
		if err != nil {
			return nil, nil, fmt.Errorf("preview debt: %w", err)
		}
		switch kind {
		case slop.KindSource:
			if len(current.Comments.Findings) == 0 {
				continue
			}
			prior, err := slop.Scan(ctx, legacy, tree.cfg, tree.lm, rel, kind, content)
			if err != nil {
				return nil, nil, fmt.Errorf("preview legacy comments: %w", err)
			}
			if n := newCommentCount(current.Comments.Findings, prior.Comments.Findings); n > 0 {
				commentRows = append(commentRows, fmt.Sprintf("%s: %d", rel, n))
			}
		case slop.KindMarkdown:
			if n := len(current.Prose.Findings); n > 0 {
				proseRows = append(proseRows, fmt.Sprintf("%s: %d", rel, n))
			}
		}
	}
	sort.Strings(commentRows)
	sort.Strings(proseRows)
	return commentRows, proseRows, nil
}

func newCommentCount(current, prior []comments.Finding) int {
	if len(prior) == 0 {
		return len(current)
	}
	type location struct {
		line int
		rule string
	}
	old := make(map[location]int, len(prior))
	for _, f := range prior {
		old[location{f.Line, f.Rule}]++
	}
	count := 0
	for _, f := range current {
		key := location{f.Line, f.Rule}
		if old[key] > 0 {
			old[key]--
		} else {
			count++
		}
	}
	return count
}

func previewSection(b *strings.Builder, name string, rows []string) {
	fmt.Fprintf(b, "\n%s:\n", name)
	if len(rows) == 0 {
		b.WriteString("  none\n")
	}
	for _, row := range rows {
		fmt.Fprintf(b, "  %s\n", row)
	}
}

func describeLocations(locations []verifier.Location) []string {
	type group struct {
		count int
		lines []string
	}
	byPath := make(map[string]*group)
	var paths []string
	for _, loc := range locations {
		g := byPath[loc.Path]
		if g == nil {
			g = new(group)
			byPath[loc.Path] = g
			paths = append(paths, loc.Path)
		}
		text := fmt.Sprintf("%d %s", loc.Line, loc.Marker)
		if loc.Suppressed {
			text += " (reviewed)"
		} else {
			g.count++
		}
		g.lines = append(g.lines, text)
	}
	sort.Strings(paths)
	for i, path := range paths {
		g := byPath[path]
		paths[i] = fmt.Sprintf("%s: %d counted; lines %s", path, g.count, strings.Join(g.lines, ", "))
	}
	return paths
}

var exitThree = lazyre.MustCompile(`(^|[[:space:];|&({])(exit|return)[[:space:]]+['"]?3['"]?([[:space:];|&)}]|$)`)

func legacyOracles(root string) ([]string, error) {
	plans, err := filepath.Glob(filepath.Join(root, ".pi", "plans", "*.md"))
	if err != nil {
		return nil, fmt.Errorf("preview plans: %w", err)
	}
	var rows []string
	for _, path := range plans {
		info, err := os.Lstat(path)
		if err != nil {
			return nil, fmt.Errorf("preview plan %s: %w", path, err)
		}
		if !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("preview plan %s: %w", path, err)
		}
		name := filepath.Join(".pi", "plans", filepath.Base(path))
		active := false
		start := len(rows)
		for i, line := range strings.Split(string(data), "\n") {
			if line == "state: abandoned" || line == "state: superseded" {
				rows = rows[:start]
				break
			}
			if strings.HasPrefix(line, "## ") {
				active = strings.HasPrefix(line, "## Acceptance")
			} else if active && strings.HasPrefix(line, "- [") {
				claim, cmd, ok := strings.Cut(line, " :: ")
				if ok && exitThree.MatchString(cmd) {
					rows = append(rows, fmt.Sprintf("%s:%d %s", name, i+1, claim))
				}
			}
		}
	}
	return rows, nil
}
