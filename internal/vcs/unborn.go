package vcs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/fastio"
)

func (r *Repo) UnbornGitHead() bool {
	if !r.GitUsable() {
		return false
	}
	for _, name := range []string{"GIT_DIR", "GIT_COMMON_DIR", "GIT_NAMESPACE"} {
		if _, set := os.LookupEnv(name); set {
			return false
		}
	}
	gitDir, ok := plainGitDir(r.Root)
	if !ok {
		return false
	}
	head, err := fastio.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return false
	}
	ref, ok := strings.CutPrefix(strings.TrimSuffix(string(head), "\n"), "ref: ")
	if !ok || !plainRefName(ref) {
		return false
	}
	if _, err := os.Lstat(filepath.Join(gitDir, filepath.FromSlash(ref))); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	return !packedRefListed(filepath.Join(gitDir, "packed-refs"), ref)
}

func plainRefName(ref string) bool {
	rest, ok := strings.CutPrefix(ref, "refs/")
	if !ok || rest == "" || strings.HasSuffix(ref, ".lock") || strings.Contains(ref, "..") {
		return false
	}
	for _, part := range strings.Split(rest, "/") {
		if part == "" || part[0] == '.' {
			return false
		}
	}
	for _, c := range ref {
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if !letter && !strings.ContainsRune("/._-", c) {
			return false
		}
	}
	return true
}

func packedRefListed(path, ref string) bool {
	data, err := fastio.ReadFile(path)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" || line[0] == '#' || line[0] == '^' {
			continue
		}
		if _, name, found := strings.Cut(line, " "); !found || name == ref {
			return true
		}
	}
	return false
}

func plainGitDir(root string) (string, bool) {
	gitDir := filepath.Join(root, ".git")
	for _, part := range []string{"", "objects", "refs"} {
		if info, err := os.Lstat(filepath.Join(gitDir, part)); err != nil || !info.IsDir() {
			return "", false
		}
	}
	return gitDir, true
}
