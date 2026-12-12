package baselinemerge

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type gitOperation uint8

const (
	gitIdle gitOperation = iota
	gitRebase
	gitMerge
)

func gitState(ctx context.Context, root string) (gitOperation, error) {
	out, err := git(ctx, root, "rev-parse", "--path-format=absolute", "--git-path", "rebase-merge", "--git-path", "rebase-apply", "--git-path", "MERGE_HEAD")
	if err != nil {
		return gitIdle, err
	}
	for i, path := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		found, err := exists(path)
		if err != nil {
			return gitIdle, err
		}
		if found {
			if i < 2 {
				return gitRebase, nil
			}
			return gitMerge, nil
		}
	}
	return gitIdle, nil
}

func git(ctx context.Context, root string, args ...string) ([]byte, error) {
	res, err := xshell.RunInC(ctx, root, "git", args...)
	if err := xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return res.Stdout, nil
}

func gitObject(ctx context.Context, root, rev string) (string, error) {
	res, err := xshell.RunInC(ctx, root, "git", "rev-parse", "--verify", "--quiet", "--end-of-options", rev)
	if err == nil && res.Code == 1 {
		return "", nil
	}
	if err := xshell.Check(res, err); err != nil {
		return "", fmt.Errorf("git object %q: %w", rev, err)
	}
	return strings.TrimSpace(string(res.Stdout)), nil
}

func gitTrunkBlob(ctx context.Context, root, onto, path string) (string, error) {
	if onto != "" {
		rev, err := gitObject(ctx, root, onto+"^{commit}")
		if err != nil {
			return "", err
		}
		if rev == "" {
			return "", fmt.Errorf("git revision %q does not name a commit", onto)
		}
		return gitObject(ctx, root, rev+":"+path)
	}
	const main = "refs/heads/main"
	blob, err := gitObject(ctx, root, main+":"+path)
	if err != nil || blob != "" {
		return blob, err
	}
	if rev, err := gitObject(ctx, root, main); err != nil || rev != "" {
		return "", err
	}
	return gitObject(ctx, root, "refs/heads/master:"+path)
}

func mergeDriver(ctx context.Context, root, base, ours, theirs, path string) (int, error) {
	state, err := gitState(ctx, root)
	if err != nil {
		return 2, err
	}
	local, err := os.ReadFile(ours)
	if err != nil {
		return 2, fmt.Errorf("read ours: %w", err)
	}
	incoming, err := os.ReadFile(theirs)
	if err != nil {
		return 2, fmt.Errorf("read theirs: %w", err)
	}
	if state == gitRebase {
		reportDiscarded(os.Stderr, local, incoming)
		return 0, nil
	}
	trunk, err := gitTrunkBlob(ctx, root, "", path)
	if err != nil {
		return 2, err
	}
	if trunk != "" {
		data, err := git(ctx, root, "cat-file", "blob", trunk)
		if err != nil {
			return 2, err
		}
		switch {
		case bytes.Equal(local, data):
			reportDiscarded(os.Stderr, data, incoming)
			return 0, nil
		case bytes.Equal(incoming, data):
			if err := writeDriverResult(ours, data); err != nil {
				return 2, err
			}
			reportDiscarded(os.Stderr, data, local)
			return 0, nil
		}
	}
	merged, err := xshell.RunC(ctx, "git", "merge-file", "-p", "-L", "ours", "-L", "base", "-L", "theirs", "--", ours, base, theirs)
	if err != nil || merged.Code < 0 || merged.Code > 127 {
		return 2, fmt.Errorf("git merge-file: %w", xshell.Check(merged, err))
	}
	if merged.Code == 0 {
		merged.Stdout = conflictMarkers(local, incoming)
	}
	if err := writeDriverResult(ours, merged.Stdout); err != nil {
		return 2, err
	}
	return 1, nil
}

func writeDriverResult(path string, data []byte) error {
	if err := os.WriteFile(path, data, 0600); err != nil {
		return fmt.Errorf("write merge result: %w", err)
	}
	return nil
}

func conflictMarkers(ours, theirs []byte) []byte {
	out := make([]byte, 0, len(ours)+len(theirs)+40)
	for _, part := range [...]struct {
		marker string
		data   []byte
	}{{"<<<<<<< ours\n", ours}, {"=======\n", theirs}} {
		out = append(out, part.marker...)
		out = append(out, part.data...)
		if len(part.data) != 0 && part.data[len(part.data)-1] != '\n' {
			out = append(out, '\n')
		}
	}
	return append(out, ">>>>>>> theirs\n"...)
}

type gitConflicts struct {
	baseline bool
	other    bool
	ours     string
	theirs   string
}

func parseGitConflicts(data string) gitConflicts {
	var found gitConflicts
	for data != "" {
		var entry string
		entry, data, _ = strings.Cut(data, "\x00")
		info, name, _ := strings.Cut(entry, "\t")
		if name != baselinePath {
			found.other = true
			continue
		}
		found.baseline = true
		fields := strings.Fields(info)
		switch fields[2] {
		case "2":
			found.ours = fields[1]
		case "3":
			found.theirs = fields[1]
		}
	}
	return found
}

func resolveGit(ctx context.Context, root, onto string, state gitOperation) (resolution, error) {
	entries, err := git(ctx, root, "ls-files", "--unmerged", "-z")
	if err != nil {
		return resolution{}, err
	}
	conflicts := parseGitConflicts(string(entries))
	result := resolution{other: conflicts.other}
	if !conflicts.baseline {
		return result, nil
	}
	var trunk string
	switch state {
	case gitRebase:
		trunk = conflicts.ours
	case gitMerge:
		trunk, err = gitTrunkBlob(ctx, root, onto, baselinePath)
		if err != nil {
			return result, err
		}
	default:
		return result, fmt.Errorf("resolve the baseline during a Git merge or rebase")
	}
	if trunk == "" {
		return result, fmt.Errorf("the Git trunk has no %s version to restore", baselinePath)
	}
	var flag, branch string
	switch trunk {
	case conflicts.ours:
		flag, branch = "--ours", conflicts.theirs
	case conflicts.theirs:
		flag, branch = "--theirs", conflicts.ours
	default:
		return result, fmt.Errorf("neither Git side of %s matches the trunk", baselinePath)
	}
	var kept, discarded []byte
	if branch != "" && branch != trunk {
		kept, err = git(ctx, root, "cat-file", "blob", trunk)
		if err != nil {
			return result, err
		}
		discarded, err = git(ctx, root, "cat-file", "blob", branch)
		if err != nil {
			return result, err
		}
	}
	if _, err := git(ctx, root, "checkout", flag, "--", baselinePath); err != nil {
		return result, err
	}
	if _, err := git(ctx, root, "add", "--", baselinePath); err != nil {
		return result, err
	}
	reportDiscarded(os.Stderr, kept, discarded)
	result.changed = true
	return result, nil
}
