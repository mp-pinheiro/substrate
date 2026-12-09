package advisory

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/bashglob"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type function struct {
	Name       string
	Start, End int
	Score      int
	Parts      []part
}

type source struct {
	path, profile, lang string
}

type repo struct {
	root  string
	cfg   *config.Config
	langs *config.LangMap
}

func Run(ctx context.Context, out io.Writer, root string, args []string) error {
	if kitver.Major(root) < 1 {
		return nil
	}
	const usage = "usage: advisory complexity [--base <git-revision>] | advisory near-miss [--jscpd <report.json>]"
	if len(args) != 1 && len(args) != 3 {
		return fmt.Errorf("%s", usage)
	}
	var option string
	switch args[0] {
	case "complexity":
		option = "--base"
	case "near-miss":
		option = "--jscpd"
	default:
		return fmt.Errorf("%s", usage)
	}
	var value string
	if len(args) == 3 {
		if args[1] != option || args[2] == "" {
			return fmt.Errorf("%s", usage)
		}
		value = args[2]
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("resolve advisory repository root: %w", err)
	}
	cfg, err := config.LoadConfig(filepath.Join(root, "substrate.json"))
	if err != nil {
		return fmt.Errorf("load advisory profile configuration: %w", err)
	}
	langs, err := config.LoadLangMap(filepath.Join(root, ".substrate", "langmap.json"))
	if err != nil {
		return fmt.Errorf("load advisory profile language map: %w", err)
	}
	r := repo{root: root, cfg: cfg, langs: langs}
	var report bytes.Buffer
	if args[0] == "complexity" {
		err = r.complexity(ctx, &report, value)
	} else {
		err = r.nearMiss(ctx, &report, value)
	}
	if err != nil {
		return err
	}
	if _, err := report.WriteTo(out); err != nil {
		return fmt.Errorf("write %s advisory report: %w", args[0], err)
	}
	return nil
}

func (r repo) git(ctx context.Context, args ...string) ([]byte, error) {
	env := []string{"LC_ALL=C", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1"}
	res, err := xshell.RunInEnv(ctx, r.root, env, "git", append([]string{"--no-pager", "-c", "core.fsmonitor=false"}, args...)...)
	if err := xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return res.Stdout, nil
}

func (r repo) source(path string) (source, bool) {
	if !filepath.IsLocal(path) {
		return source{}, false
	}
	for _, name := range strings.Split(path, "/") {
		switch name {
		case ".git", ".jj", ".substrate", ".omp", ".claude", ".github", "node_modules", "fixtures", "templates":
			return source{}, false
		}
	}
	for _, glob := range r.cfg.Unscanned {
		if bashglob.Match(glob, path) {
			return source{}, false
		}
	}
	if !r.regular(path) {
		return source{}, false
	}
	entry, ok := r.langs.EntryFor(filepath.Join(r.root, path))
	if !ok || !slices.Contains(r.cfg.Profiles, entry.Profile) || !r.cfg.ScopeAllows(path, entry.Profile) {
		return source{}, false
	}
	return source{path: path, profile: entry.Profile, lang: entry.ASTLang}, true
}

func (r repo) regular(path string) bool {
	for dir := filepath.Dir(path); dir != "."; dir = filepath.Dir(dir) {
		info, err := os.Lstat(filepath.Join(r.root, dir))
		if err != nil || !info.IsDir() {
			return false
		}
	}
	info, err := os.Lstat(filepath.Join(r.root, path))
	return err == nil && info.Mode().IsRegular()
}

func nulFields(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
}

func (r repo) untracked(ctx context.Context) ([]string, error) {
	data, err := r.git(ctx, "ls-files", "-z", "--others", "--exclude-standard")
	return nulFields(data), err
}

func markdown(s string) string {
	s = strings.NewReplacer("\r", `\r`, "\n", `\n`, "\t", `\t`, "|", "&#124;").Replace(s)
	delim := "`"
	for strings.Contains(s, delim) {
		delim += "`"
	}
	return delim + " " + s + " " + delim
}
