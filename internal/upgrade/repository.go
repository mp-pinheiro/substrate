package upgrade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/engineselect"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/logx"
)

const maxSubject = 50

type repository struct {
	root    string
	version string
	source  string
}

type standing int

const (
	ungoverned standing = iota
	ownKit
	current
	outdated
	majorBehind
	ahead
)

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func governed() (repository, error) {
	dir, err := os.Getwd()
	if err != nil {
		return repository{}, fmt.Errorf("resolve the working directory: %w", err)
	}
	for {
		version, err := os.ReadFile(filepath.Join(dir, ".substrate", "VERSION"))
		if err == nil {
			return vendored(dir, strings.TrimSpace(string(version))), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return repository{}, fmt.Errorf("read the vendored kit: %w", err)
		}
		parent := filepath.Dir(dir)
		if parent == dir || exists(filepath.Join(dir, ".git")) || exists(filepath.Join(dir, ".jj")) {
			return repository{}, nil
		}
		dir = parent
	}
}

func vendored(root, fallback string) repository {
	var identity struct {
		Version string `json:"version"`
		Source  string `json:"source"`
	}
	data, err := os.ReadFile(filepath.Join(root, ".substrate", "vendor.json"))
	if err != nil || json.Unmarshal(data, &identity) != nil || identity.Version == "" {
		return repository{root: root, version: fallback}
	}
	return repository{root: root, version: identity.Version, source: identity.Source}
}

func (r repository) against(target string) (standing, error) {
	if r.root == "" {
		return ungoverned, nil
	}
	if exists(filepath.Join(r.root, "core", "vendor-source.sh")) {
		return ownKit, nil
	}
	order, err := kitver.Compare(r.version, target)
	switch {
	case err != nil:
		return ungoverned, fmt.Errorf("read the kit version of %s: %w", r.root, err)
	case order == 0:
		return current, nil
	case order > 0:
		return ahead, nil
	case kitver.ParseMajor(r.version) < kitver.ParseMajor(target):
		return majorBehind, nil
	}
	return outdated, nil
}

func (r repository) sync(ctx context.Context, command, target string, flags []string) int {
	subject := "chore(substrate): kit " + target
	if len(subject) > maxSubject {
		subject = "chore(substrate): update kit"
	}
	cmd := exec.CommandContext(ctx, command, append([]string{"bootstrap", "--checkpoint", "--message", subject}, flags...)...)
	cmd.Dir, cmd.Env = r.root, withoutLauncher(os.Environ())
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	if err == nil {
		logx.Out().Successf("%s is on kit %s", r.root, target)
		return 0
	}
	logx.Err().Warnf("moving %s to kit %s did not finish; fix the problem above and rerun substrate upgrade", r.root, target)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 {
		return exit.ExitCode()
	}
	return refuse(err)
}

func withoutLauncher(env []string) []string {
	launcher := []string{
		"SUBSTRATE_KIT_ROOT", "SUBSTRATE_KIT_SOURCE", "SUBSTRATE_KIT_REVISION", "SUBSTRATE_KIT_VERSION",
		"SUBSTRATE_ENGINE_BIN", engineselect.GuardEnv,
	}
	return slices.DeleteFunc(env, func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(launcher, name)
	})
}
