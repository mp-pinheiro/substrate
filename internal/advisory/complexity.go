package advisory

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type change struct {
	path, from string
}

func (r repo) changed(ctx context.Context, base string) ([]change, string, error) {
	untracked, err := r.untracked(ctx)
	if err != nil {
		return nil, "", err
	}
	if base != "" {
		id, resolveErr := r.git(ctx, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
		if resolveErr != nil {
			return nil, "", resolveErr
		}
		base = strings.TrimSpace(string(id))
	} else {
		parents, parentErr := r.git(ctx, "rev-list", "--parents", "-n", "1", "HEAD")
		if parentErr != nil {
			if _, unborn := r.git(ctx, "symbolic-ref", "-q", "HEAD"); unborn != nil {
				return nil, "", parentErr
			}
			return r.added(ctx, untracked)
		}
		ids := strings.Fields(string(parents))
		base = ids[0]
		rows, diffErr := r.diff(ctx, base)
		if diffErr != nil {
			return nil, "", diffErr
		}
		if len(rows) != 0 || len(untracked) != 0 {
			return withUntracked(rows, untracked), base, nil
		}
		if len(ids) == 1 {
			shallow, err := r.git(ctx, "rev-parse", "--is-shallow-repository")
			if err != nil {
				return nil, "", err
			}
			if strings.TrimSpace(string(shallow)) == "true" {
				return nil, "", fmt.Errorf("complexity: first parent unavailable in shallow checkout")
			}
			return r.added(ctx, untracked)
		}
		base = ids[1]
	}
	rows, err := r.diff(ctx, base)
	return withUntracked(rows, untracked), base, err
}

func withUntracked(rows []change, paths []string) []change {
	if len(paths) == 0 {
		return rows
	}
	seen := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		seen[row.path] = struct{}{}
	}
	for _, path := range paths {
		if _, ok := seen[path]; !ok {
			rows = append(rows, change{path: path})
		}
	}
	return rows
}

func (r repo) added(ctx context.Context, untracked []string) ([]change, string, error) {
	tracked, err := r.git(ctx, "ls-files", "-z", "--cached")
	return withUntracked(withUntracked(nil, nulFields(tracked)), untracked), "", err
}

func (r repo) diff(ctx context.Context, base string) ([]change, error) {
	out, err := r.git(ctx, "diff", "--cached", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all", "--name-status", "--find-renames", "-z", base, "--")
	if err != nil {
		return nil, err
	}
	unstaged, err := r.git(ctx, "diff-files", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all", "--no-renames", "--name-only", "-z", "--")
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{})
	var rows []change
	for fields := nulFields(out); len(fields) > 0; {
		status, path := fields[0], fields[1]
		fields = fields[2:]
		switch status[0] {
		case 'R', 'C':
			rows = append(rows, change{path: fields[0], from: path})
			seen[fields[0]] = struct{}{}
			fields = fields[1:]
		case 'A':
			rows = append(rows, change{path: path})
		default:
			rows = append(rows, change{path: path, from: path})
		}
		seen[path] = struct{}{}
	}
	for _, path := range nulFields(unstaged) {
		if _, ok := seen[path]; !ok {
			rows = append(rows, change{path: path, from: path})
		}
	}
	return rows, nil
}

type coverage struct {
	files, scanned, unavailable, inapplicable int
}

type increase struct {
	source
	function
	prior int
	added bool
}

func (r repo) complexity(ctx context.Context, out *bytes.Buffer, override string) error {
	changes, base, err := r.changed(ctx, override)
	if err != nil {
		return err
	}
	profiles := make(map[string]*coverage, len(r.cfg.Profiles))
	for _, profile := range r.cfg.Profiles {
		profiles[profile] = &coverage{}
	}
	var inputs []*parseInput
	type pair struct {
		src          source
		old, current *parseInput
	}
	var pairs []pair
	for _, row := range changes {
		s, ok := r.source(row.path)
		if !ok {
			continue
		}
		stat := profiles[s.profile]
		stat.files++
		if s.lang == "" {
			if ext := filepath.Ext(s.path); ext == ".svelte" || ext == ".sql" || s.profile == "shell" {
				stat.unavailable++
			} else {
				stat.inapplicable++
			}
			continue
		}
		data, err := os.ReadFile(filepath.Join(r.root, s.path))
		if err != nil {
			stat.unavailable++
			continue
		}
		p := pair{src: s, current: &parseInput{lang: s.lang, data: data}}
		if row.from != "" {
			before, err := r.git(ctx, "cat-file", "blob", base+":"+row.from)
			if err != nil {
				stat.unavailable++
				continue
			}
			if bytes.Equal(before, data) {
				stat.files--
				continue
			}
			p.old = &parseInput{lang: s.lang, data: before}
			inputs = append(inputs, p.old)
		}
		pairs = append(pairs, p)
		inputs = append(inputs, p.current)
	}
	parseAll(ctx, inputs, false)
	var increases []increase
	newFunctions := 0
	for _, p := range pairs {
		stat := profiles[p.src.profile]
		if p.current.err != nil || (p.old != nil && p.old.err != nil) {
			stat.unavailable++
			continue
		}
		stat.scanned++
		prior := make(map[string][]int)
		if p.old != nil {
			for _, fn := range p.old.functions {
				prior[fn.Name] = append(prior[fn.Name], fn.Score)
			}
		}
		for _, fn := range p.current.functions {
			old, existed := 0, len(prior[fn.Name]) > 0
			if existed {
				old = prior[fn.Name][0]
				prior[fn.Name] = prior[fn.Name][1:]
			}
			if fn.Score > old {
				increases = append(increases, increase{p.src, fn, old, !existed})
				if !existed {
					newFunctions++
				}
			}
		}
	}
	slices.SortFunc(increases, func(a, b increase) int {
		if n := cmp.Compare(b.Score-b.prior, a.Score-a.prior); n != 0 {
			return n
		}
		if n := cmp.Compare(a.path, b.path); n != 0 {
			return n
		}
		return cmp.Compare(a.Start, b.Start)
	})
	fmt.Fprintln(out, "\n## Cognitive complexity\n\nAdvisory only. Branches, nesting and other control flow can increase this estimate; scores are not comparable across languages.")
	if base == "" {
		fmt.Fprintln(out, "\nBase: empty tree (no parent revision).")
	} else {
		fmt.Fprintf(out, "\nBase: %s.\n", markdown(base))
	}
	fmt.Fprintln(out, "\n| Profile | Candidate files | Parsed | Unavailable | No function grammar needed |\n| --- | ---: | ---: | ---: | ---: |")
	profileNames := slices.Clone(r.cfg.Profiles)
	slices.Sort(profileNames)
	for _, name := range slices.Compact(profileNames) {
		s := profiles[name]
		fmt.Fprintf(out, "| %s | %d | %d | %d | %d |\n", markdown(name), s.files, s.scanned, s.unavailable, s.inapplicable)
	}
	fmt.Fprintf(out, "\nSummary: %d changed functions increased (%d existing, %d new). Showing up to 20. Unavailable includes missing parsers, unsupported function grammars and syntax errors.\n", len(increases), len(increases)-newFunctions, newFunctions)
	if len(increases) > 0 {
		fmt.Fprintln(out, "\n| Profile | Function | Current location | Before | After | Increase |\n| --- | --- | --- | ---: | ---: | ---: |")
	}
	for _, n := range increases[:min(20, len(increases))] {
		before := fmt.Sprint(n.prior)
		if n.added {
			before = "new (0)"
		}
		fmt.Fprintf(out, "| %s | %s | %s | %s | %d | +%d |\n", markdown(n.profile), markdown(n.Name), markdown(fmt.Sprintf("%s:%d", n.path, n.Start)), before, n.Score, n.Score-n.prior)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("analyze changed functions: %w", err)
	}
	return nil
}
