package transaction

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/logx"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type patchLines struct {
	Added   int `json:"added"`
	Deleted int `json:"deleted"`
}

type patchScope struct {
	Source               patchLines `json:"source"`
	Tests                patchLines `json:"tests"`
	Docs                 patchLines `json:"docs"`
	TopLevelDirectories  []string   `json:"topLevelDirectories"`
	RootFiles            []string   `json:"rootFiles"`
	NewFilesOutsideRoots []string   `json:"newFilesOutsideRoots"`
}

type patchPath struct {
	previous string
	status   byte
}

func reportCheckpointScope(ctx context.Context, repo *vcs.Repo, commit, receipt string, machine bool) string {
	if kitver.Major(repo.Root) < 1 {
		return receipt
	}
	scope, err := checkpointScope(ctx, repo, commit)
	if err != nil {
		logx.Err().Line("checkpoint patch scope unavailable: %v", err)
		return receipt
	}
	if machine {
		data, err := json.Marshal(scope)
		if err == nil {
			return strings.TrimSuffix(receipt, "}") + `,"patchScope":` + string(data) + "}"
		}
		logx.Err().Line("checkpoint patch scope unavailable: %v", err)
		return receipt
	}
	logx.Out().Line("checkpoint patch scope: source +%d/-%d, tests +%d/-%d, docs +%d/-%d",
		scope.Source.Added, scope.Source.Deleted, scope.Tests.Added, scope.Tests.Deleted, scope.Docs.Added, scope.Docs.Deleted)
	for _, item := range []struct {
		label string
		paths []string
	}{
		{"top-level directories", scope.TopLevelDirectories},
		{"root files", scope.RootFiles},
		{"new files outside source roots", scope.NewFilesOutsideRoots},
	} {
		if len(item.paths) != 0 {
			logx.Out().Line("  %s: %q", item.label, item.paths)
		}
	}
	return receipt
}

func checkpointScope(ctx context.Context, repo *vcs.Repo, commit string) (patchScope, error) {
	var diff xshell.Result
	var err error
	var configArgs []string
	var cmd string
	if repo.Kind == vcs.KindJJ {
		const metadata = `self.diff().files().map(|f| ":" ++ f.status_char() ++ "\0" ++ if(f.status() == "renamed" || f.status() == "copied", f.source().path() ++ "\0") ++ f.path() ++ "\0").join("")`
		const stats = `self.diff().stat().files().map(|f| f.lines_added() ++ "\t" ++ f.lines_removed() ++ "\t" ++ f.path() ++ "\0").join("")`
		cmd = "jj"
		diff, err = xshell.RunInC(ctx, repo.Root, cmd, "--ignore-working-copy", "--color=never", "--no-pager", "log", "--no-graph", "-r", commit, "-T", metadata+" ++ "+stats)
		configArgs = []string{"--ignore-working-copy", "file", "show", "-r", commit, "--", "substrate.json"}
	} else {
		cmd = "git"
		diff, err = xshell.RunInEnv(ctx, repo.Root, []string{"LC_ALL=C", "GIT_ATTR_SOURCE=" + commit}, cmd,
			"diff-tree", "--root", "-m", "--first-parent", "--no-commit-id", "--no-ext-diff", "--no-textconv",
			"--no-color", "--no-relative", "--ignore-submodules=none", "--find-renames", "--raw", "--numstat", "-r", "-z", commit, "--")
		configArgs = []string{"show", commit + ":substrate.json"}
	}
	if err := xshell.Check(diff, err); err != nil {
		return patchScope{}, fmt.Errorf("inspect committed patch %s: %w", commit, err)
	}
	config, _ := xshell.RunInC(ctx, repo.Root, cmd, configArgs...)
	return parsePatchScope(string(diff.Stdout), checkpointSourceRoots(config.Stdout))
}

func checkpointSourceRoots(data []byte) []string {
	var cfg struct {
		Roots  []string                   `json:"source_roots"`
		Scopes map[string]json.RawMessage `json:"scopes"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return nil
	}
	if cfg.Roots == nil {
		cfg.Roots = make([]string, 0, len(cfg.Scopes))
		for scope := range cfg.Scopes {
			cfg.Roots = append(cfg.Roots, scope)
		}
	}
	roots := cfg.Roots[:0]
	for _, root := range cfg.Roots {
		if ValidateSafePath(root) == nil {
			roots = append(roots, path.Clean(root))
		}
	}
	return roots
}

func parsePatchScope(raw string, roots []string) (patchScope, error) {
	scope := patchScope{TopLevelDirectories: []string{}, RootFiles: []string{}, NewFilesOutsideRoots: []string{}}
	files := make(map[string]patchPath)
	dirs := make(map[string]struct{})
	invalid := fmt.Errorf("invalid committed diff record")
	if raw != "" && !strings.HasSuffix(raw, "\x00") {
		return patchScope{}, invalid
	}
	next := func() string {
		var field string
		field, raw, _ = strings.Cut(raw, "\x00")
		return field
	}
	for strings.HasPrefix(raw, ":") {
		header := next()
		status := header[strings.LastIndexByte(header, ' ')+1:]
		status = strings.TrimPrefix(status, ":")
		name := next()
		if status == "" || name == "" {
			return patchScope{}, invalid
		}
		change := patchPath{status: status[0]}
		switch change.status {
		case 'R':
			change.previous, name = name, next()
		case 'C':
			name = next()
		}
		if name == "" {
			return patchScope{}, invalid
		}
		files[name] = change
		scope.touch(dirs, name)
		if change.previous != "" {
			scope.touch(dirs, change.previous)
		}
		if (change.status == 'A' || change.status == 'C') && outsideSourceRoots(name, roots) {
			scope.NewFilesOutsideRoots = append(scope.NewFilesOutsideRoots, name)
		}
	}
	for raw != "" {
		added, rest, aOK := strings.Cut(next(), "\t")
		deleted, name, dOK := strings.Cut(rest, "\t")
		if !aOK || !dOK {
			return patchScope{}, invalid
		}
		if name == "" {
			_ = next()
			name = next()
		}
		change, ok := files[name]
		if !ok {
			return patchScope{}, invalid
		}
		if added == "-" && deleted == "-" {
			continue
		}
		a, aErr := strconv.Atoi(added)
		d, dErr := strconv.Atoi(deleted)
		if aErr != nil || dErr != nil || a < 0 || d < 0 {
			return patchScope{}, invalid
		}
		if a != 0 {
			scope.lines(name).Added += a
		}
		if d != 0 {
			if change.previous != "" {
				name = change.previous
			}
			scope.lines(name).Deleted += d
		}
	}
	for dir := range dirs {
		scope.TopLevelDirectories = append(scope.TopLevelDirectories, dir)
	}
	slices.Sort(scope.TopLevelDirectories)
	slices.Sort(scope.RootFiles)
	scope.RootFiles = slices.Compact(scope.RootFiles)
	slices.Sort(scope.NewFilesOutsideRoots)
	return scope, nil
}

func (s *patchScope) touch(dirs map[string]struct{}, name string) {
	if dir, _, ok := strings.Cut(name, "/"); ok {
		dirs[dir] = struct{}{}
	} else {
		s.RootFiles = append(s.RootFiles, name)
	}
}

func outsideSourceRoots(name string, roots []string) bool {
	for _, root := range roots {
		if root == "." || strings.HasPrefix(name, root+"/") {
			return false
		}
	}
	return len(roots) > 0
}

func (s *patchScope) lines(name string) *patchLines {
	name = strings.ToLower(name)
	base := path.Base(name)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	switch ext {
	case ".md", ".mdx", ".rst", ".adoc", ".asciidoc":
		return &s.Docs
	}
	switch stem {
	case "readme", "changelog", "copying", "license", "contributing":
		return &s.Docs
	}
	var testDir bool
	for dir, rest, ok := strings.Cut(name, "/"); ok; dir, rest, ok = strings.Cut(rest, "/") {
		switch dir {
		case "doc", "docs":
			return &s.Docs
		case "test", "tests", "__tests__", "spec", "specs":
			testDir = true
		}
	}
	if testDir || strings.HasPrefix(stem, "test_") || strings.HasSuffix(stem, "_test") || strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, ".spec") {
		return &s.Tests
	}
	return &s.Source
}
