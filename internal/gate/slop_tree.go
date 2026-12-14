package gate

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type slopTree struct {
	paths   []string
	objects map[string]string
}

func readSlopTree(ctx context.Context, tree Base) (slopTree, error) {
	res, err := tree.git.run(ctx, "ls-tree", "-r", "-z", "--full-tree", tree.Tree)
	if err := xshell.Check(res, err); err != nil {
		return slopTree{}, fmt.Errorf("list %s: %w", tree.Description, err)
	}
	out := slopTree{objects: make(map[string]string)}
	for rest := string(res.Stdout); rest != ""; {
		line, tail, _ := strings.Cut(rest, "\x00")
		rest = tail
		header, path, _ := strings.Cut(line, "\t")
		mode, oid, _ := strings.Cut(header, " blob ")
		if mode == "100644" || mode == "100755" {
			out.paths = append(out.paths, path)
			out.objects[path] = oid
		}
	}
	sort.Strings(out.paths)
	return out, nil
}

type slopBlobs struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

func (b *slopBlobs) start(ctx context.Context, git baseGit) error {
	args := []string{"cat-file", "--batch=%(objecttype) %(objectsize)"}
	if git.dir != "" {
		args = append([]string{"--git-dir=" + git.dir}, args...)
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = git.root
	in, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("open git cat-file input: %w", err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return fmt.Errorf("open git cat-file output: %w", err)
	}
	if err := cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return fmt.Errorf("start git cat-file: %w", err)
	}
	b.cmd, b.in, b.out = cmd, in, bufio.NewReader(out)
	return nil
}

func (b *slopBlobs) close() {
	if b.cmd != nil {
		b.in.Close()
		_ = b.cmd.Wait()
	}
}

func (b *slopBlobs) read(ctx context.Context, git baseGit, oid string) ([]byte, error) {
	if b.cmd == nil {
		if err := b.start(ctx, git); err != nil {
			return nil, err
		}
	}
	if _, err := io.WriteString(b.in, oid+"\n"); err != nil {
		return nil, fmt.Errorf("request git blob %s: %w", oid, err)
	}
	header, err := b.out.ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("read the git cat-file header for %s: %w", oid, err)
	}
	size, ok := strings.CutPrefix(strings.TrimSuffix(header, "\n"), "blob ")
	n, err := strconv.Atoi(size)
	if !ok || err != nil || n < 0 {
		return nil, fmt.Errorf("unexpected response from git cat-file: %q", header)
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(b.out, data); err != nil {
		return nil, fmt.Errorf("read git blob %s: %w", oid, err)
	}
	if end, err := b.out.ReadByte(); err != nil || end != '\n' {
		return nil, fmt.Errorf("missing delimiter after git blob %s", oid)
	}
	return data, nil
}
