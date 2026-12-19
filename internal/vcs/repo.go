package vcs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type Kind string

const (
	KindJJ  Kind = "jj"
	KindGit Kind = "git"
)

type Repo struct {
	Root       string
	Kind       Kind
	gitChecked bool
}

func (r *Repo) GitUsable() bool {
	return r.Kind == KindGit && r.gitChecked
}

func Detect(root string) (*Repo, error) {
	jjPath := filepath.Join(root, ".jj")
	_, err := os.Stat(jjPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("vcs: stat %s: %w", jjPath, err)
	}
	kind := KindGit
	if err == nil && xshell.Have("jj") {
		kind = KindJJ
	}
	return &Repo{Root: root, Kind: kind}, nil
}

func (r *Repo) MetadataDir(ctx context.Context) (string, error) {
	res, runErr := xshell.RunInC(ctx, r.Root, "git", "rev-parse", "--git-common-dir")
	if runErr == nil && res.Code == 0 {
		dir := strings.TrimRight(string(res.Stdout), "\n")
		if filepath.IsAbs(dir) {
			return dir, nil
		}
		return filepath.Join(r.Root, dir), nil
	}
	return JJMetadataDir(r.Root)
}

func JJMetadataDir(root string) (string, error) {
	jjDir := filepath.Join(root, ".jj")
	info, err := os.Stat(jjDir)
	if err != nil || !info.IsDir() {
		return "", errors.New("vcs: no git or jj metadata directory")
	}
	pointer := filepath.Join(jjDir, "repo")
	pointerInfo, err := os.Lstat(pointer)
	if err != nil || !pointerInfo.Mode().IsRegular() {
		return jjDir, nil
	}
	data, err := os.ReadFile(pointer)
	if err != nil {
		return "", fmt.Errorf("vcs: read %s: %w", pointer, err)
	}
	store := strings.TrimRight(string(data), "\r\n")
	if !filepath.IsAbs(store) {
		store = filepath.Join(jjDir, store)
	}
	store = filepath.Clean(store)
	if info, err := os.Stat(store); err != nil || !info.IsDir() {
		return "", fmt.Errorf("vcs: %s names a missing jj repository store", pointer)
	}
	return filepath.Dir(store), nil
}
