package gate

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type lfsPathState struct {
	filter bool
	owned  bool
}

func (in *slopGateInputs) readLocalLFSChanges(ctx context.Context, root string, files []string) error {
	source := os.Getenv("SUBSTRATE_SLOP_SOURCE_ROOT")
	if source == "" {
		source = root
	}
	if len(files) == 0 || fileExists(filepath.Join(source, ".jj")) || !fileExists(filepath.Join(source, ".git")) {
		return nil
	}
	owned := os.Getenv("SUBSTRATE_CHECKPOINT_PATHS")
	head, err := GitHeadBase(ctx, source)
	if err != nil || (head.Tree == "" && owned == "") {
		return err
	}
	paths, err := lfsAttributes(ctx, root, files)
	if err != nil {
		return err
	}
	in.lfsPaths = make(map[string]lfsPathState, len(paths))
	for _, rel := range strings.Split(owned, "\n") {
		if paths[rel] {
			in.lfsPaths[rel] = lfsPathState{filter: true, owned: true}
		}
	}
	if head.Tree == "" {
		return nil
	}
	if in.base.Tree != "" && in.base.Tree != head.Tree {
		git := baseGit{root: root}
		res, runErr := git.run(ctx, "diff", "--no-ext-diff", "--no-renames", "--name-only", "--diff-filter=AMT", "-z", in.base.Tree, head.Tree, "--")
		if err := xshell.Check(res, runErr); err != nil {
			return fmt.Errorf("list paths changed in HEAD for LFS comparison: %w", err)
		}
		for rest := string(res.Stdout); rest != ""; {
			path, tail, _ := strings.Cut(rest, "\x00")
			rest = tail
			if _, ok := paths[path]; !ok {
				paths[path] = false
			}
		}
	}
	if len(paths) == 0 && in.base.Tree != "" {
		return nil
	}
	tracked, err := head.git.run(ctx, "ls-files", "--cached", "-z")
	if err := xshell.Check(tracked, err); err != nil {
		return fmt.Errorf("list tracked LFS candidates: %w", err)
	}
	in.lfsHead = head
	for rest := string(tracked.Stdout); rest != ""; {
		path, tail, _ := strings.Cut(rest, "\x00")
		rest = tail
		if filter, found := paths[path]; found || in.base.Tree == "" {
			if !in.lfsPaths[path].owned {
				in.lfsPaths[path] = lfsPathState{filter: filter}
			}
		}
	}
	return nil
}

func lfsAttributes(ctx context.Context, root string, files []string) (map[string]bool, error) {
	var input bytes.Buffer
	for _, path := range files {
		input.WriteString(path)
		input.WriteByte(0)
	}
	res, err := xshell.RunStdinC(ctx, root, input.Bytes(), "git", "check-attr", "-z", "--stdin", "filter")
	if err := xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("read working tree LFS attributes: %w", err)
	}
	paths := make(map[string]bool)
	for rest := string(res.Stdout); rest != ""; {
		path, tail, _ := strings.Cut(rest, "\x00")
		_, tail, _ = strings.Cut(tail, "\x00")
		value, tail, ok := strings.Cut(tail, "\x00")
		if !ok {
			return nil, fmt.Errorf("invalid Git attributes response for %q", path)
		}
		rest = tail
		if value == "lfs" {
			paths[path] = true
		}
	}
	return paths, nil
}

func (in *slopGateInputs) willCommitLFSPointer(ctx context.Context, path string, content []byte) (bool, error) {
	state, check := in.lfsPaths[path]
	if !check {
		return false, nil
	}
	if state.owned {
		return true, nil
	}
	committed, found, err := in.lfsHead.ReadFile(ctx, path)
	if err != nil || !found {
		return false, err
	}
	return parseLFSPointer(committed).oid != "" || (state.filter && !bytes.Equal(content, committed)), nil
}
