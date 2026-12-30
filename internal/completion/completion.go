package completion

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mp-pinheiro/substrate/internal/logx"
	"github.com/mp-pinheiro/substrate/internal/workspace"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

const exitFiles = 3

type item struct {
	value string
	help  string
}

type place struct {
	repo string
	kit  string
}

func Script(args []string) int {
	if len(args) == 1 {
		if script, ok := scripts[args[0]]; ok {
			logx.Out().Print(script)
			return written()
		}
	}
	logx.Err().Line("usage: substrate completion bash|zsh|fish")
	return 2
}

func Complete(args []string) int {
	current := ""
	if last := len(args) - 1; last >= 0 {
		args, current = args[:last], args[last]
	}
	items, files := suggest(here(), args, current)
	if files {
		return exitFiles
	}
	var out strings.Builder
	for _, it := range items {
		out.WriteString(it.value + "\t" + it.help + "\n")
	}
	logx.Out().Print(out.String())
	return written()
}

func written() int {
	if logx.Out().Err() != nil {
		return 2
	}
	return 0
}

func suggest(p place, words []string, current string) ([]item, bool) {
	node := command{commands: commands}
	var pending *values
	used := map[string]bool{}
	given := 0
	for _, word := range words {
		if pending != nil {
			pending = nil
			continue
		}
		if next, ok := node.command(word); ok && given == 0 {
			node, used = next, map[string]bool{}
			continue
		}
		name, _, attached := strings.Cut(word, "=")
		if attached {
			name += "="
		}
		if f, ok := node.flag(name); ok {
			used[name] = !f.repeat
			if !attached {
				pending = f.value
			}
			continue
		}
		if !strings.HasPrefix(word, "-") {
			given++
		}
	}
	if pending != nil {
		return pending.suggest(p, "", current)
	}
	if name, value, attached := strings.Cut(current, "="); attached {
		if f, ok := node.flag(name + "="); ok {
			return f.value.suggest(p, f.name, value)
		}
		return nil, false
	}
	return node.suggest(p, used, given, current)
}

func (c command) suggest(p place, used map[string]bool, given int, current string) ([]item, bool) {
	dashed := strings.HasPrefix(current, "-")
	if !dashed && c.args != nil && (given == 0 || c.args.files) {
		return c.args.suggest(p, "", current)
	}
	var out []item
	for _, sub := range c.commands {
		if given == 0 && (current == "" || dashed == strings.HasPrefix(sub.name, "-")) {
			out = append(out, item{sub.name, sub.help})
		}
	}
	for _, f := range c.flags {
		if (current == "" || dashed) && !used[f.name] {
			out = append(out, item{f.name, f.help})
		}
	}
	return out, false
}

func (v *values) suggest(p place, lead, current string) ([]item, bool) {
	if v.items == nil {
		return nil, v.files
	}
	var taken []string
	if cut := strings.LastIndexByte(current, ','); v.list && cut >= 0 {
		lead += current[:cut+1]
		taken = strings.Split(current[:cut], ",")
	}
	var out []item
	for _, it := range v.items(p) {
		if !slices.Contains(taken, it.value) {
			it.value = lead + it.value
			out = append(out, it)
		}
	}
	return out, false
}

func here() place {
	p := place{kit: os.Getenv("SUBSTRATE_KIT_ROOT")}
	dir, err := os.Getwd()
	if err != nil {
		return p
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "substrate.json")); err == nil {
			p.repo = dir
			return p
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return p
		}
		dir = parent
	}
}

func profileNames(p place) []item {
	var out []item
	for _, source := range []struct{ root, dir, help string }{
		{p.kit, "profiles", "kit profile"},
		{p.repo, "substrate-profiles", "repository profile"},
	} {
		if source.root == "" {
			continue
		}
		found, err := filepath.Glob(filepath.Join(source.root, source.dir, "*", "profile.json"))
		if err != nil {
			continue
		}
		for _, path := range found {
			out = append(out, item{filepath.Base(filepath.Dir(path)), source.help})
		}
	}
	return out
}

func metricNames(p place) []item {
	data, err := os.ReadFile(filepath.Join(p.repo, "substrate-baseline.json"))
	if err != nil {
		return nil
	}
	var baseline struct {
		Metrics map[string]json.RawMessage `json:"metrics"`
	}
	if json.Unmarshal(data, &baseline) != nil {
		return nil
	}
	out := make([]item, 0, len(baseline.Metrics))
	for name, best := range baseline.Metrics {
		out = append(out, item{name, "best " + string(best)})
	}
	slices.SortFunc(out, func(a, b item) int { return strings.Compare(a.value, b.value) })
	return out
}

func branchNames(place) []item {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := xshell.Run(ctx, "git", "for-each-ref", "--format=%(refname:short)", "refs/heads")
	if xshell.ExitErr(res, err) != nil {
		return nil
	}
	return named(strings.Fields(string(res.Stdout)))
}

func workspaceNames(place) []item {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	names, err := workspace.Names(ctx, ".")
	if err != nil {
		return nil
	}
	return named(names)
}

func named(names []string) []item {
	out := make([]item, len(names))
	for i, name := range names {
		out[i].value = name
	}
	return out
}
