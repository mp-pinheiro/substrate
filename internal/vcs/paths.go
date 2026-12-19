package vcs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

func HasParentSegment(path string) bool {
	return slices.Contains(strings.Split(path, "/"), "..")
}

func (r *Repo) OutsideWorktreeScan(ctx context.Context, path string) bool {
	args := []string{"check-ignore", "--quiet", "--", "./" + path}
	if r.Kind == KindJJ {
		if strings.ContainsRune(path, '/') {
			if _, err := os.Stat(filepath.Join(r.Root, ".git")); err == nil {
				indexed, err := xshell.RunInC(ctx, r.Root, "git", args...)
				if err == nil && indexed.Code == 128 && r.underGitlink(ctx, path) {
					return true
				}
			}
		}
		store, err := xshell.RunInC(ctx, r.Root, "jj", "--ignore-working-copy", "--no-pager", "git", "root")
		if err != nil || store.Code != 0 {
			return r.underUntrackedGitRepo(ctx, path)
		}
		args = []string{"--git-dir=" + strings.TrimSpace(string(store.Stdout)), "--work-tree=" + r.Root,
			"check-ignore", "--no-index", "--quiet", "--", "./" + path}
	}
	res, err := xshell.RunInC(ctx, r.Root, "git", args...)
	r.gitChecked = r.Kind == KindGit && err == nil && (res.Code == 0 || res.Code == 1 && len(res.Stderr) == 0)
	if err == nil && res.Code == 128 && r.Kind == KindGit && r.underGitlink(ctx, path) {
		return true
	}
	if err != nil || res.Code != 0 {
		return r.underUntrackedGitRepo(ctx, path)
	}
	if r.Kind == KindJJ {
		return r.jjUntracked(ctx, "@", JJFilePatterns([]string{path})[0])
	}
	return true
}

func (r *Repo) jjUntracked(ctx context.Context, revision, pattern string) bool {
	files, err := xshell.RunInC(ctx, r.Root, "jj", "--ignore-working-copy", "--no-pager", "file", "list", "-r", revision, "-T", `"tracked"`, pattern)
	return err == nil && files.Code == 0 && len(files.Stdout) == 0
}

func (r *Repo) underUntrackedGitRepo(ctx context.Context, path string) bool {
	for dir := filepath.Dir(path); dir != "."; dir = filepath.Dir(dir) {
		metadata := filepath.Join(dir, ".git")
		if _, err := os.Stat(filepath.Join(r.Root, metadata)); err != nil {
			continue
		}
		repo, err := xshell.RunInC(ctx, r.Root, "git", "rev-parse", "--resolve-git-dir", "./"+metadata)
		if err != nil || repo.Code != 0 {
			continue
		}
		if r.Kind == KindJJ {
			pattern := JJPrefixPatterns([]string{dir})[0]
			if !r.jjUntracked(ctx, "@", pattern) {
				return false
			}
			parent, err := r.JJFirstWorkingParent(ctx)
			return err == nil && r.jjUntracked(ctx, parent, pattern)
		}
		files, err := xshell.RunInC(ctx, r.Root, "git", "--literal-pathspecs", "ls-files", "-z", "--", dir)
		return err == nil && files.Code == 0 && len(files.Stdout) == 0
	}
	return false
}

func (r *Repo) underGitlink(ctx context.Context, path string) bool {
	args := []string{"--literal-pathspecs", "ls-files", "--stage", "-z", "--"}
	for parent := filepath.Dir(path); parent != "."; parent = filepath.Dir(parent) {
		args = append(args, parent)
	}
	if len(args) == 5 {
		return false
	}
	result, err := xshell.RunInC(ctx, r.Root, "git", args...)
	if err != nil || result.Code != 0 {
		return false
	}
	for rest := string(result.Stdout); rest != ""; {
		entry, next, _ := strings.Cut(rest, "\x00")
		meta, name, _ := strings.Cut(entry, "\t")
		if strings.HasPrefix(meta, "160000 ") && strings.HasPrefix(path, name+"/") {
			return true
		}
		rest = next
	}
	return false
}

func (r *Repo) ChangedPaths(ctx context.Context) ([]string, string, error) {
	if kitver.Major(r.Root) >= 1 {
		changes, err := r.LiteralChanges(ctx)
		if err != nil {
			return nil, "", err
		}
		paths := make([]string, len(changes))
		for i, c := range changes {
			paths[i] = c.Path
		}
		sort.Strings(paths)
		return slices.Compact(paths), "", nil
	}
	if r.Kind == KindJJ {
		return r.changedPathsJJ(ctx)
	}
	return r.changedPathsGit(ctx)
}

func (r *Repo) changedPathsJJ(ctx context.Context) ([]string, string, error) {
	res, err := xshell.RunInC(ctx, r.Root, "jj", "diff", "--name-only")
	if err != nil {
		return nil, "", fmt.Errorf("vcs: run jj diff: %w", err)
	}
	if res.Code != 0 {
		return nil, trimTrailingNewlines(string(res.Stderr)), nil
	}
	return sortUniqueLines(string(res.Stdout)), "", nil
}

// SAFETY: bash groups diff+ls-files under one 2> redirect and pipes to sort
// with pipefail; the group's exit status is ls-files' alone, so a failing
// diff with succeeding ls-files reports no error and diff's stderr is lost.
func (r *Repo) changedPathsGit(ctx context.Context) ([]string, string, error) {
	diffRes, err := xshell.RunInC(ctx, r.Root, "git", "diff", "--name-only", "--diff-filter=ACDMRTUXB", "HEAD", "--")
	if err != nil {
		return nil, "", fmt.Errorf("vcs: run git diff: %w", err)
	}
	lsRes, err := xshell.RunInC(ctx, r.Root, "git", "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return nil, "", fmt.Errorf("vcs: run git ls-files: %w", err)
	}
	if lsRes.Code != 0 {
		combined := trimTrailingNewlines(string(diffRes.Stderr) + string(lsRes.Stderr))
		return nil, combined, nil
	}
	stdout := string(diffRes.Stdout) + string(lsRes.Stdout)
	return sortUniqueLines(stdout), "", nil
}

// WHY: Go's string `<` compares raw bytes, which is exactly LC_ALL=C order.
func sortUniqueLines(s string) []string {
	lines := splitLines(s)
	if len(lines) == 0 {
		return nil
	}
	sort.Strings(lines)
	out := lines[:1]
	for _, l := range lines[1:] {
		if l != out[len(out)-1] {
			out = append(out, l)
		}
	}
	return out
}
