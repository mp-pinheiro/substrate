package baselinemerge

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/xshell"
)

const (
	jjBaseline = "root-file:" + baselinePath
	jjCommitID = `commit_id ++ "\n"`
)

func jjRun(ctx context.Context, root string, snapshot bool, args ...string) (xshell.Result, error) {
	global := []string{"--no-pager", "--color=never"}
	if !snapshot {
		global = append(global, "--ignore-working-copy")
	}
	res, err := xshell.RunInC(ctx, root, "jj", append(global, args...)...)
	if err != nil {
		return res, fmt.Errorf("start jj: %w", err)
	}
	return res, nil
}

func jj(ctx context.Context, root string, snapshot bool, args ...string) ([]byte, error) {
	res, err := jjRun(ctx, root, snapshot, args...)
	if err := xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("jj %s: %w", args[0], err)
	}
	return res.Stdout, nil
}

func jjTrunk(ctx context.Context, root, onto string) (string, error) {
	choices := []string{`bookmarks(exact:main)`, `bookmarks(exact:master)`}
	if onto != "" {
		choices = []string{onto}
	}
	for i, rev := range choices {
		out, err := jj(ctx, root, i == 0, "log", "--no-graph", "--template", jjCommitID, "--revision="+rev)
		if err != nil {
			return "", err
		}
		switch commits := strings.Fields(string(out)); len(commits) {
		case 0:
			continue
		case 1:
			return commits[0], nil
		default:
			return "", fmt.Errorf("jj revision %q does not name a single commit", rev)
		}
	}
	if onto != "" {
		return "", fmt.Errorf("jj revision %q does not name a commit", onto)
	}
	return "", fmt.Errorf("no local jj main or master bookmark found")
}

func jjBaselineConflict(ctx context.Context, root, rev string) (bool, error) {
	res, err := jjRun(ctx, root, false, "resolve", "--list", "--revision="+rev, "--", jjBaseline)
	if err == nil && res.Code == 2 && bytes.HasPrefix(res.Stderr, []byte("Error: No conflicts found at the given path(s)\n")) {
		return false, nil
	}
	if err := xshell.Check(res, err); err != nil {
		return false, fmt.Errorf("jj resolve --list: %w", err)
	}
	return true, nil
}

func firstJJBaselineConflict(ctx context.Context, root, revs string) (string, bool, error) {
	out, err := jj(ctx, root, false, "log", "--no-graph", "--reversed", "--template", jjCommitID, "--revision="+revs)
	if err != nil {
		return "", false, err
	}
	commits := strings.Fields(string(out))
	for _, rev := range commits {
		conflict, err := jjBaselineConflict(ctx, root, rev)
		if err != nil {
			return "", false, err
		}
		if conflict {
			return rev, true, nil
		}
	}
	return "", len(commits) > 0, nil
}

func earlierJJBaseline(ctx context.Context, root, rev string) ([]byte, error) {
	template := `if(!commit.conflict(), commit.commit_id() ++ "\n")`
	out, err := jj(ctx, root, false, "evolog", "--no-graph", "--template", template, "--revision="+rev)
	if err != nil || len(out) == 0 {
		return nil, err
	}
	id, _, _ := strings.Cut(string(out), "\n")
	res, err := jjRun(ctx, root, false, "file", "show", "--revision="+id, "--", jjBaseline)
	if err == nil && res.Code == 1 && bytes.HasPrefix(res.Stderr, []byte("Error: No such path: "+baselinePath+"\n")) {
		return nil, nil
	}
	if err := xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("read previous jj baseline: %w", err)
	}
	return res.Stdout, nil
}

func resolveJJ(ctx context.Context, root, onto string) (resolution, error) {
	trunk, err := jjTrunk(ctx, root, onto)
	if err != nil {
		return resolution{}, err
	}
	revs := trunk + "..@ & conflicts()"
	var result resolution
	var trunkBaseline []byte
	for {
		rev, conflicted, err := firstJJBaselineConflict(ctx, root, revs)
		if err != nil || rev == "" {
			result.other = conflicted
			return result, err
		}
		if !result.changed {
			conflict, err := jjBaselineConflict(ctx, root, trunk)
			if err != nil {
				return result, err
			}
			if conflict {
				return result, fmt.Errorf("the jj trunk has a conflicted %s", baselinePath)
			}
			trunkBaseline, err = jj(ctx, root, false, "file", "show", "--revision="+trunk, "--", jjBaseline)
			if err != nil {
				return result, err
			}
		}
		branch, err := earlierJJBaseline(ctx, root, rev)
		if err != nil {
			return result, err
		}
		if _, err := jj(ctx, root, true, "restore", "--from="+trunk, "--into="+rev, "--", jjBaseline); err != nil {
			return result, err
		}
		result.changed = true
		reportDiscarded(os.Stderr, trunkBaseline, branch)
	}
}
