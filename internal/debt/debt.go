package debt

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/comments"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/gate"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/slop"
)

func Run(ctx context.Context, out io.Writer, args []string) error {
	summary, selected, err := options(args)
	if err != nil {
		return err
	}
	vendor, root, err := gate.ResolveRoots()
	if err != nil {
		return fmt.Errorf("comments: %w", err)
	}
	cfg, err := config.LoadConfig(filepath.Join(root, "substrate.json"))
	if err != nil {
		return fmt.Errorf("comments: %w", err)
	}
	v1 := kitver.Major(root) >= 1
	if v1 {
		if err := cfg.PolicyErr(); err != nil {
			return fmt.Errorf("comments: %w", err)
		}
	}
	lm, err := config.LoadLangMap(filepath.Join(vendor, "langmap.json"))
	if err != nil {
		return fmt.Errorf("comments: %w", err)
	}
	paths, err := inventoryPaths(root, vendor, selected)
	if err != nil {
		return fmt.Errorf("comments: %w", err)
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)

	input := inventory{root: root, cfg: cfg, lm: lm, v1: v1}
	if v1 {
		input.scanner = slop.NewScanner(cfg)
	} else {
		input.scanner = comments.NewScanner(cfg)
	}
	r := report{out: bufio.NewWriter(out), summary: summary, rules: make(map[ruleMode]int)}
	for _, rel := range paths {
		scanned, err := input.scan(ctx, rel)
		if err != nil {
			return fmt.Errorf("comments: %w", err)
		}
		if err := r.add(scanned); err != nil {
			return fmt.Errorf("write comment and prose findings: %w", err)
		}
	}
	if err := r.finish(); err != nil {
		return fmt.Errorf("write comment and prose totals: %w", err)
	}
	return nil
}

func options(args []string) (bool, []string, error) {
	summary := len(args) > 0 && args[0] == "--summary"
	if summary {
		args = args[1:]
	}
	if len(args) > 0 && args[0] == "--" {
		return summary, args[1:], nil
	}
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			return false, nil, fmt.Errorf("comments: unknown option %q", arg)
		}
	}
	return summary, args, nil
}

func inventoryPaths(root, vendor string, selected []string) ([]string, error) {
	if len(selected) == 0 {
		path, err := gate.BuildInventory(root, vendor, "")
		if err != nil {
			return nil, fmt.Errorf("build inventory: %w", err)
		}
		defer func() { _ = os.Remove(path) }()
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read inventory: %w", err)
		}
		return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"), nil
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve repository root: %w", err)
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("resolve repository root: %w", err)
	}
	paths := make([]string, 0, len(selected))
	for _, path := range selected {
		rel, err := containedPath(root, canonical, path)
		if err != nil {
			return nil, err
		}
		paths = append(paths, rel)
	}
	return paths, nil
}

func containedPath(root, canonical, path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve path %q: %w", path, err)
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || !filepath.IsLocal(rel) || strings.ContainsAny(rel, "\r\n") {
		return "", fmt.Errorf("not a repository file path: %q", path)
	}
	target, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve path %q: %w", path, err)
	}
	targetRel, err := filepath.Rel(canonical, target)
	if err != nil || !filepath.IsLocal(targetRel) {
		return "", fmt.Errorf("path %q resolves outside the repository", path)
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", fmt.Errorf("inspect path %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("not a regular file: %q", path)
	}
	return rel, nil
}

type inventory struct {
	root    string
	cfg     *config.Config
	lm      *config.LangMap
	scanner *comments.Scanner
	v1      bool
}

func (s inventory) classify(rel string, content []byte) slop.Kind {
	if s.v1 {
		return slop.Classify(s.cfg, s.lm, rel, content)
	}
	entry, ok := s.lm.EntryForSource(rel, string(content))
	if ok && config.IsSourceMode(entry.Mode, false) && s.cfg.ScopeAllows(rel, entry.Profile) {
		return slop.KindSource
	}
	return slop.KindNone
}

func (s inventory) scan(ctx context.Context, rel string) (slop.Result, error) {
	if s.cfg.Unscans(rel) {
		return slop.Result{}, nil
	}
	path := filepath.Join(s.root, rel)
	if !s.v1 {
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			return slop.Result{}, nil
		}
		if err != nil {
			return slop.Result{}, fmt.Errorf("inspect %s: %w", rel, err)
		}
		if !info.Mode().IsRegular() {
			return slop.Result{}, nil
		}
	}
	kind := s.classify(rel, nil)
	if kind == slop.KindNone {
		shebang, err := hasShebang(path)
		if errors.Is(err, os.ErrNotExist) {
			return slop.Result{}, nil
		}
		if err != nil {
			return slop.Result{}, fmt.Errorf("probe %s: %w", rel, err)
		}
		if !shebang {
			return slop.Result{}, nil
		}
	}
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return slop.Result{}, nil
	}
	if err != nil {
		return slop.Result{}, fmt.Errorf("read %s: %w", rel, err)
	}
	if kind != slop.KindSource {
		first, _, _ := bytes.Cut(content, []byte{'\n'})
		kind = s.classify(rel, first)
	}
	result, err := slop.Scan(ctx, s.scanner, s.cfg, s.lm, rel, kind, content)
	if err != nil {
		return result, fmt.Errorf("scan inventory: %w", err)
	}
	return result, nil
}

func hasShebang(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, fmt.Errorf("open file: %w", err)
	}
	defer func() { _ = f.Close() }()
	var prefix [2]byte
	n, err := io.ReadFull(f, prefix[:])
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return false, fmt.Errorf("read file prefix: %w", err)
	}
	return n == 2 && prefix == [2]byte{'#', '!'}, nil
}

type ruleMode struct {
	rule string
	mode string
}

type fileTotal struct {
	path  string
	count int
}

type report struct {
	out     *bufio.Writer
	summary bool
	rules   map[ruleMode]int
	files   []fileTotal
}

func (r *report) add(scan slop.Result) error {
	for _, f := range scan.Comments.Findings {
		if err := r.finding(scan.Name, f.Line, f.Rule, f.Mode, f.Text); err != nil {
			return err
		}
	}
	for _, f := range scan.Prose.Findings {
		if err := r.finding(scan.Name, f.Line, "prose/"+f.Pack+": "+f.Rule, f.Mode, f.Text); err != nil {
			return err
		}
	}
	if n := len(scan.Comments.Findings) + len(scan.Prose.Findings); r.summary && n > 0 {
		r.files = append(r.files, fileTotal{scan.Name, n})
	}
	return nil
}

func (r *report) finding(path string, line int, rule string, mode config.Mode, text string) error {
	label := "advisory"
	if mode == config.ModeBlock {
		label = "block"
	}
	r.rules[ruleMode{rule, label}]++
	if r.summary {
		return nil
	}
	if strings.ContainsAny(text, "\r\n") {
		text = strings.Join(strings.Fields(text), " ")
	}
	if _, err := fmt.Fprintf(r.out, "%s:%d: %s %s: %s\n", path, line, label, rule, text); err != nil {
		return fmt.Errorf("write %s:%d: %w", path, line, err)
	}
	return nil
}

var tsvPath = strings.NewReplacer("\\", "\\\\", "\t", `\t`)

func (r *report) finish() error {
	keys := make([]ruleMode, 0, len(r.rules))
	for k := range r.rules {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b ruleMode) int {
		if a.rule != b.rule {
			return strings.Compare(a.rule, b.rule)
		}
		return strings.Compare(a.mode, b.mode)
	})
	if !r.summary {
		if len(keys) != 0 {
			if err := r.out.WriteByte('\n'); err != nil {
				return fmt.Errorf("write totals separator: %w", err)
			}
		}
		if _, err := r.out.WriteString("Totals per rule:\n"); err != nil {
			return fmt.Errorf("write totals heading: %w", err)
		}
	}
	for _, k := range keys {
		format := "  %s (%s): %d\n"
		if r.summary {
			format = "%s\t%s\t%d\n"
		}
		if _, err := fmt.Fprintf(r.out, format, k.rule, k.mode, r.rules[k]); err != nil {
			return fmt.Errorf("write rule total: %w", err)
		}
	}
	for _, f := range r.files {
		if _, err := fmt.Fprintf(r.out, "%s\t%d\n", tsvPath.Replace(f.path), f.count); err != nil {
			return fmt.Errorf("write file total: %w", err)
		}
	}
	if err := r.out.Flush(); err != nil {
		return fmt.Errorf("flush totals: %w", err)
	}
	return nil
}
