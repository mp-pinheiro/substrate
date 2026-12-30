package transaction

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

type moduleLink struct{ name, to string }

func ProvisionCandidateDependencies(sourceRoot, candidateDir string) ([]string, error) {
	root, err := filepath.EvalSymlinks(sourceRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve dependency root %s: %w", sourceRoot, err)
	}
	links := make([]string, 0)
	err = filepath.WalkDir(candidateDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("walk %s: %w", path, walkErr)
		}
		if !entry.IsDir() {
			return nil
		}
		switch entry.Name() {
		case ".git", ".substrate", "node_modules":
			return filepath.SkipDir
		}
		relDir, err := filepath.Rel(candidateDir, path)
		if err != nil {
			return fmt.Errorf("resolve candidate dependency path: %w", err)
		}
		source := filepath.Join(sourceRoot, relDir, "node_modules")
		info, err := os.Stat(source)
		if os.IsNotExist(err) || errors.Is(err, syscall.ENOTDIR) || err == nil && !info.IsDir() {
			return nil
		}
		if err != nil {
			return fmt.Errorf("stat dependency %s: %w", source, err)
		}
		source, err = filepath.EvalSymlinks(source)
		if err != nil {
			return fmt.Errorf("resolve dependency %s: %w", source, err)
		}
		target := filepath.Join(candidateDir, relDir, "node_modules")
		if _, err := os.Lstat(target); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("stat candidate dependency %s: %w", target, err)
		}
		links = append(links, target)
		return linkModules(root, candidateDir, source, target)
	})
	if err != nil {
		_ = CleanupCandidateDependencies(links)
		return nil, fmt.Errorf("walk candidate dependencies: %w", err)
	}
	return links, nil
}

func linkModules(root, candidateDir, source, target string) error {
	links, siblings, err := moduleLinks(root, candidateDir, source)
	if err != nil {
		return err
	}
	if !siblings {
		links = []moduleLink{{to: source}}
	}
	for _, link := range links {
		path := filepath.Join(target, link.name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return fmt.Errorf("create candidate dependency directory: %w", err)
		}
		if err := os.Symlink(link.to, path); err != nil {
			return fmt.Errorf("link candidate dependency %s: %w", path, err)
		}
	}
	return nil
}

func moduleLinks(root, candidateDir, modules string) ([]moduleLink, bool, error) {
	entries, err := os.ReadDir(modules)
	if err != nil {
		return nil, false, fmt.Errorf("read dependency directory: %w", err)
	}
	links, siblings := make([]moduleLink, 0, len(entries)), false
	for _, entry := range entries {
		path := filepath.Join(modules, entry.Name())
		if entry.IsDir() && (entry.Name() == ".bin" || strings.HasPrefix(entry.Name(), "@")) {
			nested, nestedSiblings, err := moduleLinks(root, candidateDir, path)
			if err != nil {
				return nil, false, err
			}
			for _, link := range nested {
				links = append(links, moduleLink{name: filepath.Join(entry.Name(), link.name), to: link.to})
			}
			siblings = siblings || nestedSiblings
			continue
		}
		link := moduleLink{name: entry.Name(), to: path}
		if entry.Type()&fs.ModeSymlink != 0 {
			to, err := os.Readlink(path)
			if err != nil {
				return nil, false, fmt.Errorf("read dependency link: %w", err)
			}
			if !filepath.IsAbs(to) {
				to = filepath.Join(modules, to)
			}
			if rel, err := filepath.Rel(root, to); err == nil && filepath.IsLocal(rel) {
				link.to = filepath.Join(candidateDir, rel)
				siblings = siblings || !slices.Contains(strings.Split(rel, string(filepath.Separator)), "node_modules")
			}
		}
		links = append(links, link)
	}
	return links, siblings, nil
}

func CleanupCandidateDependencies(links []string) error {
	for _, link := range links {
		if err := os.RemoveAll(link); err != nil {
			return fmt.Errorf("remove candidate dependency %s: %w", link, err)
		}
	}
	return nil
}
