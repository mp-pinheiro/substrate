package lifecycle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/mp-pinheiro/substrate/internal/canonjson"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/gate"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

func (e *Engine) Start(ctx context.Context, payload []byte) Result {
	session, _ := sessionFromPayload(payload)
	statePath := e.statePath(session)

	warning := e.reportRefreshWarning(ctx)
	blockedEnabled := e.blockedEnabled()
	if blockedEnabled {
		defer lockLedger(statePath)()
	}
	current := e.snapshot(ctx)
	state := newLedger(session, e.paths.RepoRoot, current, nullable(current.Error))

	if err := e.writeLedger(statePath, state); err != nil {
		return Result{Stderr: []byte(msgStateWriteFailed), Code: 2}
	}

	msg := fmt.Sprintf(
		"Substrate lifecycle active. After direct verification, checkpoint with: "+
			"substrate checkpoint --session %s --message 'type(scope): subject'. Never commit or push directly.",
		session)
	if blockedEnabled {
		msg += fmt.Sprintf(" If an exact failing check needs the user's decision, use the red receipt from a session checkpoint: substrate blocked --session %s --check '<check>' --receipt '<red-id>' --decision '<decision needed from the user>'. Leave the work uncommitted.", session)
	}
	if warning != "" {
		msg += " " + warning
	}
	if sentence := CommentPolicySentence(ctx, e.paths); sentence != "" {
		msg += " " + sentence
	}

	doc := canonjson.NewObject().Set("hookSpecificOutput", canonjson.NewObject().
		Set("hookEventName", "SessionStart").
		Set("additionalContext", msg))
	out, err := marshalLine(doc)
	if err != nil {
		return Result{Code: 2}
	}
	return Result{Stdout: out, Code: 0}
}

func CommentPolicySentence(ctx context.Context, paths config.Paths) string {
	repo, err := vcs.Detect(paths.RepoRoot)
	if err != nil {
		return ""
	}
	cfg := CommentPolicyConfig(ctx, paths, repo)
	if cfg == nil {
		return ""
	}
	if cfg.Directives() {
		return "This repository allows no authored comments except machine directives, and the hooks refuse any other new comment."
	}
	return "Under this repository's comment policy, a comment states a reason, invariant, unit or external constraint the code cannot show; the hooks refuse new comments that narrate, restate or annotate the edit."
}

func CommentPolicyConfig(ctx context.Context, paths config.Paths, repo *vcs.Repo) *config.Config {
	if !repo.SlopKitV1(ctx) {
		return nil
	}
	candidate, err := config.LoadConfig(paths.ConfigPath)
	if err != nil || candidate.PolicyErr() != nil {
		return nil
	}
	revision, err := repo.WorkingParentRevision(ctx)
	if err != nil {
		return candidate
	}
	effective, err := gate.LoadSlopPolicy(func(path string) ([]byte, bool, error) {
		content, found := repo.BaseContent(ctx, path, revision)
		return []byte(content), found, nil
	}, candidate, nil, 1)
	if err != nil {
		return nil
	}
	return effective.Config
}

func (e *Engine) reportRefreshWarning(ctx context.Context) string {
	reportPath := filepath.Join(e.paths.SubstrateDir, "report.sh")
	info, err := os.Stat(reportPath)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return ""
	}
	res, err := xshell.RunIn(ctx, e.paths.RepoRoot, reportPath, "--refresh")
	if err != nil {
		return ""
	}
	return trimTrailingNewlines(string(res.Stderr))
}
