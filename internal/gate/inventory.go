package gate

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/mp-pinheiro/substrate/internal/kitver"
)

func BuildInventory(repoRoot, subDir, fileListEnv string) (string, error) {
	var root string
	version, _ := os.ReadFile(filepath.Join(subDir, "VERSION"))
	if kitver.ParseMajor(string(version)) >= 1 {
		var err error
		root, err = filepath.Abs(repoRoot)
		if err == nil {
			root, err = filepath.EvalSymlinks(root)
		}
		if err != nil {
			return "", fmt.Errorf("inventory: resolve evaluated tree: %w", err)
		}
	}

	var data []byte
	var err error
	if fileListEnv != "" {
		data, err = os.ReadFile(fileListEnv)
		if err != nil {
			return "", fmt.Errorf("inventory: cannot read SUBSTRATE_FILE_LIST (%s)", fileListEnv)
		}
	} else {
		data, err = vcsInventory(repoRoot, root)
		if err != nil {
			return "", err
		}
	}

	inventory, err := os.CreateTemp("", "substrate-inventory-*")
	if err != nil {
		return "", fmt.Errorf("inventory: create temp: %w", err)
	}
	name := inventory.Name()
	keep := false
	defer func() {
		if !keep {
			inventory.Close()
			os.Remove(name)
		}
	}()

	if fileListEnv != "" && root == "" {
		if _, err := inventory.Write(data); err != nil {
			return "", fmt.Errorf("inventory: write: %w", err)
		}
	} else {
		scanner := bufio.NewScanner(bytes.NewReader(data))
		if fileListEnv == "" {
			scanner.Split(scanNUL)
		}
		if err := writeInventory(inventory, scanner, repoRoot, root); err != nil {
			return "", err
		}
	}
	if err := inventory.Close(); err != nil {
		return "", fmt.Errorf("inventory: close: %w", err)
	}
	info, err := os.Stat(name)
	if err != nil || info.Size() == 0 {
		if fileListEnv != "" {
			return "", fmt.Errorf("inventory: SUBSTRATE_FILE_LIST is empty — a scoped gate over nothing cannot pass blind")
		}
		return "", fmt.Errorf("inventory: inventory is empty — wrong directory, or VCS not initialized")
	}
	keep = true
	return name, nil
}

func vcsInventory(repoRoot, root string) ([]byte, error) {
	if root != "" {
		info, _, err := inventoryPathInfo(root, "substrate.json")
		if err != nil && !inventoryMissing(err) {
			return nil, fmt.Errorf("inventory: inspect substrate.json: %w", err)
		}
		if err == nil && !info.Mode().IsRegular() {
			return nil, errors.New("inventory: substrate.json is not a regular file")
		}
	}
	mode := cfgString(filepath.Join(repoRoot, "substrate.json"), ".inventory")
	if mode == "auto" || mode == "" {
		var err error
		if root == "" {
			_, err = os.Stat(filepath.Join(repoRoot, ".jj"))
		} else {
			_, _, err = inventoryPathInfo(root, ".jj")
			if err != nil && !inventoryMissing(err) {
				return nil, fmt.Errorf("inventory: inspect .jj: %w", err)
			}
		}
		if err == nil {
			mode = "jj"
		} else {
			mode = "git"
		}
	}

	var cmd *exec.Cmd
	switch mode {
	case "jj":
		cmd = exec.Command("jj", "file", "list", "-T", "path ++ \"\\0\"")
	case "git":
		if root != "" && os.Getenv("SUBSTRATE_CHECKPOINT_CANDIDATE") == "1" {
			cmd = exec.Command("git", "ls-files", "--cached", "--others", "--exclude-standard", "-z")
		} else {
			cmd = exec.Command("git", "ls-files", "-z")
		}
	default:
		return nil, fmt.Errorf("inventory: unknown inventory mode: %s", mode)
	}
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("inventory: %s failed: %w", mode, err)
	}
	return out, nil
}

func writeInventory(inventory *os.File, scanner *bufio.Scanner, repoRoot, root string) error {
	w := bufio.NewWriter(inventory)
	for scanner.Scan() {
		f := scanner.Text()
		if root == "" {
			info, err := os.Stat(filepath.Join(repoRoot, f))
			if err != nil || info.IsDir() {
				continue
			}
		} else {
			keep, err := containedInventoryPath(root, f)
			if err != nil {
				return fmt.Errorf("inventory: inspect tracked path %q: %w", f, err)
			}
			if !keep {
				continue
			}
		}
		if _, err := w.WriteString(f); err != nil {
			return fmt.Errorf("inventory: write: %w", err)
		}
		if err := w.WriteByte('\n'); err != nil {
			return fmt.Errorf("inventory: write: %w", err)
		}
	}
	if err := scanner.Err(); root != "" && err != nil {
		return fmt.Errorf("inventory: read: %w", err)
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("inventory: flush: %w", err)
	}
	return nil
}

func containedInventoryPath(root, path string) (bool, error) {
	if !filepath.IsLocal(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\x00\r\n") {
		return false, errors.New("not a representable repository-relative inventory path")
	}
	info, leafLink, err := inventoryPathInfo(root, path)
	if inventoryMissing(err) {
		return leafLink && strings.EqualFold(filepath.Ext(path), ".md"), nil
	}
	if err != nil {
		return false, err
	}
	if info.IsDir() {
		return false, nil
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("not a regular file")
	}
	return true, nil
}

func inventoryPathInfo(root, path string) (fs.FileInfo, bool, error) {
	dir := root
	remaining := path
	hops := 0
	leafLink := false
	for remaining != "" {
		var segment string
		segment, remaining, _ = strings.Cut(remaining, "/")
		switch segment {
		case "", ".":
			continue
		case "..":
			if dir == root {
				return nil, false, errors.New("symlink escapes the evaluated tree")
			}
			dir = filepath.Dir(dir)
			continue
		}
		node := filepath.Join(dir, segment)
		info, err := os.Lstat(node)
		if err != nil {
			return nil, leafLink, fmt.Errorf("inspect path component %q: %w", segment, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			hops++
			if hops > 40 {
				return nil, false, errors.New("symlink loop or more than 40 symlink hops")
			}
			target, err := os.Readlink(node)
			if err != nil {
				return nil, false, fmt.Errorf("read symlink %q: %w", segment, err)
			}
			if filepath.IsAbs(target) {
				relative, inside := strings.CutPrefix(target, strings.TrimSuffix(root, "/")+"/")
				if !inside && target != root {
					return nil, false, errors.New("symlink escapes the evaluated tree")
				}
				target = relative
				if !inside {
					target = "."
				}
				dir = root
			}
			if remaining == "" {
				leafLink = true
				remaining = target
			} else {
				remaining = target + "/" + remaining
			}
			continue
		}
		if remaining == "" {
			return info, leafLink, nil
		}
		if !info.IsDir() {
			return nil, leafLink, syscall.ENOTDIR
		}
		dir = node
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, leafLink, fmt.Errorf("inspect resolved directory: %w", err)
	}
	return info, leafLink, nil
}

func inventoryMissing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func scanNUL(data []byte, atEOF bool) (advance int, token []byte, err error) {
	for i := 0; i < len(data); i++ {
		if data[i] == 0 {
			return i + 1, data[:i], nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func cfgString(configPath, key string) string {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return ""
	}
	var cfg map[string]interface{}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return ""
	}
	parts := strings.Split(key, ".")
	v := interface{}(cfg)
	for _, p := range parts {
		m, ok := v.(map[string]interface{})
		if !ok {
			return ""
		}
		v = m[p]
	}
	s, _ := v.(string)
	return s
}

func cfgJSON(configPath, key string) string {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return "null"
	}
	var cfg map[string]interface{}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return "null"
	}
	parts := strings.Split(key, ".")
	v := interface{}(cfg)
	for _, p := range parts {
		m, ok := v.(map[string]interface{})
		if !ok {
			return "null"
		}
		v = m[p]
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return string(b)
}
