package transaction

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/logx"
	"github.com/mp-pinheiro/substrate/internal/recovery"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

func finalizeCheckpointBookmark(opts *checkpointOpts, publicationBookmark, commit string, ctx context.Context, repo *vcs.Repo) int {
	warning, err := finalizePublicationBookmark(ctx, repo, publicationBookmark, commit)
	if err != nil {
		next := "inspect the local publication bookmark and preserve the commit; do not run jj undo/redo/op restore"
		if kitver.Major(repo.Root) < 1 {
			next = fmt.Sprintf("run jj bookmark set %s -r %s; do not run jj undo/redo/op restore", publicationBookmark, commit)
		}
		return emitCheckpointFailure(*opts, recovery.Report{
			Status: "incomplete", Code: "checkpoint.bookmark-finalize", Owner: "user", Retry: "terminal",
			Summary: "checkpoint committed but publication bookmark finalization failed",
			Details: []string{fmt.Sprintf("commit: %s", commit), err.Error()}, Next: next,
		}, 1)
	}
	_ = opts.lock.note(lockCommitNote, []byte(commit))
	opts.publicationWarning = warning
	if warning != "" {
		logx.Err().Warnf("%s", warning)
	}
	return 0
}

func finalizePublicationBookmark(ctx context.Context, repo *vcs.Repo, name, commit string) (string, error) {
	if repo.Kind != vcs.KindJJ || name == "" {
		return "", nil
	}
	if kitver.Major(repo.Root) < 1 {
		if err := xshell.ExitErr(xshell.RunIn(ctx, repo.Root, "jj", "bookmark", "set", name, "-r", commit)); err != nil {
			return "", fmt.Errorf("jj bookmark set %s -r %s failed", name, commit)
		}
		return "", nil
	}

	const targetTemplate = `if(self.remote(), "", if(self.conflict(), "conflicted", if(self.present(), self.normal_target().commit_id())))`
	res, err := xshell.RunInC(ctx, repo.Root, "jj", "--ignore-working-copy", "bookmark", "list", "--template", targetTemplate, "--", "exact:"+name)
	if err := xshell.Check(res, err); err != nil {
		return "", fmt.Errorf("inspect local publication bookmark %q: %w", name, err)
	}
	var location string
	switch target := strings.TrimSpace(string(res.Stdout)); target {
	case "":
		return "", setCheckpointBookmark(ctx, repo.Root, name, commit)
	case commit:
		return "", nil
	case "conflicted":
		revset := "bookmarks(exact:" + strconv.Quote(name) + ")"
		targets, err := xshell.RunInC(ctx, repo.Root, "jj", "--ignore-working-copy", "log", "--no-graph", "-r", revset, "-T", `commit_id ++ "\n"`)
		if err := xshell.Check(targets, err); err != nil {
			return "", fmt.Errorf("inspect conflicted publication bookmark targets %q: %w", name, err)
		}
		location = "conflicted"
		if ids := strings.Fields(string(targets.Stdout)); len(ids) > 0 {
			location += " at " + strings.Join(ids, ", ")
		}
	default:
		ancestor := target + " & ::(" + commit + ")"
		ancestry, err := xshell.RunInC(ctx, repo.Root, "jj", "--ignore-working-copy", "log", "--no-graph", "-r", ancestor, "-T", "commit_id")
		if err := xshell.Check(ancestry, err); err != nil {
			return "", fmt.Errorf("check ancestry of publication bookmark %q: %w", name, err)
		}
		if len(ancestry.Stdout) > 0 {
			return "", setCheckpointBookmark(ctx, repo.Root, name, commit)
		}
		location = "at " + target
	}
	return fmt.Sprintf("checkpoint left publication bookmark %q %s; run %s to publish this checkpoint", name, location, checkpointBookmarkMoveCommand(name, commit)), nil
}

func setCheckpointBookmark(ctx context.Context, root, name, commit string) error {
	if err := xshell.Check(xshell.RunIn(ctx, root, "jj", "bookmark", "set", "-r", commit, "--", name)); err != nil {
		return fmt.Errorf("jj bookmark set %q -r %s failed: %w", name, commit, err)
	}
	return nil
}

func checkpointReceiptWithPublicationWarning(receipt, warning string) string {
	if warning == "" {
		return receipt
	}
	data, _ := json.Marshal(warning)
	return strings.TrimSuffix(receipt, "}") + `,"publicationWarning":` + string(data) + "}"
}

func checkpointBookmarkMoveCommand(name, commit string) string {
	arg := name
	if strings.Trim(arg, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._/-") != "" {
		arg = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
	}
	if strings.HasPrefix(name, "-") {
		return "jj bookmark set -r " + commit + " --allow-backwards -- " + arg
	}
	return "jj bookmark set " + arg + " -r " + commit + " --allow-backwards"
}
