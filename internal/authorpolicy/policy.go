package authorpolicy

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

var ownerPaths = []string{".github/CODEOWNERS", "CODEOWNERS", "docs/CODEOWNERS", ".forgejo/CODEOWNERS", ".gitea/CODEOWNERS"}

type Policy struct {
	path   string
	emails map[string]struct{}
}

func (p *Policy) Path() string { return p.path }

func Enabled(root string) (bool, error) {
	if kitver.Major(root) < 1 {
		return false, nil
	}
	data, err := os.ReadFile(filepath.Join(root, "substrate.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("open substrate.json author policy: %w", err)
	}
	var cfg struct {
		Enabled bool `json:"codeowners_authors"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return false, fmt.Errorf("read substrate.json author policy: %w", err)
	}
	return cfg.Enabled, nil
}

func Load(root string) (_ *Policy, retErr error) {
	enabled, err := Enabled(root)
	if !enabled || err != nil {
		return nil, err
	}
	dir, err := syscall.Open(root, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open repository for CODEOWNERS lookup: %w", err)
	}
	defer closeOwnerDir(dir, root, &retErr)
	for _, path := range ownerPaths {
		owners, err := readOwnerFile(dir, path)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		if owners == nil {
			continue
		}
		if len(owners) == 0 {
			return nil, fmt.Errorf("%s has no literal maintainer email owners; handles and teams are not resolved", path)
		}
		return &Policy{path: path, emails: owners}, nil
	}
	return nil, fmt.Errorf("missing CODEOWNERS file (searched %s)", strings.Join(ownerPaths, ", "))
}

func closeOwnerDir(fd int, path string, target *error) {
	if err := syscall.Close(fd); err != nil {
		*target = errors.Join(*target, fmt.Errorf("close CODEOWNERS lookup directory %q: %w", path, err))
	}
}

func readOwnerFile(dir int, path string) (_ map[string]struct{}, retErr error) {
	parent, leaf, nested := strings.Cut(path, "/")
	if nested {
		fd, err := syscall.Openat(dir, parent, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("open owner directory %q: %w", parent, err)
		}
		defer closeOwnerDir(fd, parent, &retErr)
		dir = fd
	} else {
		leaf = parent
	}
	fd, err := syscall.Openat(dir, leaf, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open owner file: %w", err)
	}
	file := os.NewFile(uintptr(fd), path)
	defer func() {
		if err := file.Close(); err != nil {
			retErr = errors.Join(retErr, fmt.Errorf("close owner file: %w", err))
		}
	}()
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat owner file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file")
	}
	return readOwners(bufio.NewScanner(file))
}

func readOwners(lines *bufio.Scanner) (map[string]struct{}, error) {
	owners := make(map[string]struct{})
	for lines.Scan() {
		fields := strings.Fields(strings.SplitN(lines.Text(), "#", 2)[0])
		if len(fields) < 2 {
			continue
		}
		for _, token := range fields[1:] {
			address, err := mail.ParseAddress(token)
			if err == nil && address.Address == token && strings.IndexByte(token, '@') > 0 {
				owners[strings.ToLower(token)] = struct{}{}
			}
		}
	}
	if err := lines.Err(); err != nil {
		return nil, fmt.Errorf("scan owner entries: %w", err)
	}
	return owners, nil
}

func (p *Policy) check(email, revision string) error {
	if _, ok := p.emails[strings.ToLower(email)]; ok {
		return nil
	}
	if revision != "" {
		return fmt.Errorf("commit %s author email %q is not listed in %s", revision, email, p.path)
	}
	return fmt.Errorf("author email %q is not listed in %s", email, p.path)
}

func (p *Policy) CheckpointAuthor(ctx context.Context, repo *vcs.Repo) (string, error) {
	var email string
	if repo.Kind == vcs.KindJJ {
		value, err := jjAuthor(ctx, repo.Root, "@")
		if err != nil {
			return "", fmt.Errorf("resolve working-copy author for %s: %w", p.path, err)
		}
		email = value
	} else {
		res, runErr := xshell.RunIn(ctx, repo.Root, "git", "var", "GIT_AUTHOR_IDENT")
		if err := xshell.ExitErr(res, runErr); err != nil {
			return "", fmt.Errorf("resolve Git author for %s: %w", p.path, err)
		}
		ident := string(res.Stdout)
		open, close := strings.LastIndexByte(ident, '<'), strings.LastIndexByte(ident, '>')
		if open < 0 || close <= open {
			return "", fmt.Errorf("cannot read Git author email from the resolved identity for %s", p.path)
		}
		email = ident[open+1 : close]
	}
	return email, p.check(email, "")
}

func (p *Policy) CheckRecordedAuthor(ctx context.Context, repo *vcs.Repo, revision, expected string) error {
	var email string
	var err error
	if repo.Kind == vcs.KindJJ {
		email, err = jjAuthor(ctx, repo.Root, revision)
	} else {
		email, err = gitOutput(ctx, repo.Root, "", "log", "-1", "--no-show-signature", "--no-notes", "--no-decorate", "--format=%ae", revision, "--")
	}
	if err != nil {
		return fmt.Errorf("read commit %s author for %s: %w", revision, p.path, err)
	}
	if err := p.check(email, revision); err != nil {
		return err
	}
	if !strings.EqualFold(email, expected) {
		return fmt.Errorf("commit %s recorded author email %q instead of %q checked against %s", revision, email, expected, p.path)
	}
	return nil
}

func jjAuthor(ctx context.Context, root, revision string) (string, error) {
	res, runErr := xshell.RunIn(ctx, root, "jj", "log", "--no-graph", "-r", revision, "-T", "author.email()")
	return string(res.Stdout), xshell.ExitErr(res, runErr)
}
