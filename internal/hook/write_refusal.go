package hook

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/canonjson"
	"github.com/mp-pinheiro/substrate/internal/comments"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/policy"
	"github.com/mp-pinheiro/substrate/internal/slop"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

func writeRefusal(ctx context.Context, e env, in policy.Input, cfg *config.Config, permissionMode string) policy.Decision {
	allow := policy.Decision{Level: policy.LevelAllow}
	abs := in.FilePath
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(e.repoRoot, abs)
	}
	rel, err := filepath.Rel(e.repoRoot, abs)
	if err != nil {
		return allow
	}
	before, after, certain := policy.RebuildEdit(abs, in.Raw)
	if !certain || after == "" || before == after {
		return allow
	}
	repo, err := e.repo()
	if err != nil {
		return allow
	}
	candidateErr := cfg.PolicyErr()
	cfg, err = slop.BaseConfig(func(path string) ([]byte, bool, error) {
		return committedWriteConfig(ctx, repo, path)
	}, cfg)
	if err != nil {
		return allow
	}
	lm, _ := config.LoadLangMap(e.paths().LangMapPath)
	afterBytes := []byte(after)
	kind := slop.Classify(cfg, lm, rel, afterBytes)
	if kind == slop.KindNone {
		return allow
	}
	if candidateErr != nil {
		return policy.Decision{Level: policy.LevelBlock, Message: "substrate: invalid comment or prose policy: " + candidateErr.Error() + "\n"}
	}
	if cfg.PolicyErr() != nil {
		return allow
	}
	beforeBytes := []byte(before)
	beforeKind := slop.KindNone
	if before != "" {
		beforeKind = slop.Classify(cfg, lm, rel, beforeBytes)
	}
	var scanner *comments.Scanner
	if kind == slop.KindSource || beforeKind == slop.KindSource {
		scanner = slop.NewScanner(cfg)
	}
	base, err := slop.Scan(ctx, scanner, cfg, lm, rel, beforeKind, beforeBytes)
	if err != nil {
		return writeScanError(rel, err)
	}
	if base.Comments.Malformed {
		return allow
	}
	current, err := slop.Scan(ctx, scanner, cfg, lm, rel, kind, afterBytes)
	if err != nil {
		return writeScanError(rel, err)
	}
	findings := slop.Introduced(current, base)
	if !findings.Empty() {
		return policy.Decision{Level: policy.LevelBlock, Message: writeRefusalMessage(cfg, findings)}
	}
	markers := slop.NewMarkers(current, base)
	if len(markers) == 0 {
		return allow
	}
	message := writeMarkerQuestions(rel, kind, markers)
	if permissionMode == "bypassPermissions" {
		return policy.Decision{Level: policy.LevelBlock, Message: message + "\nClaude Code can skip permission prompts in this mode. Use a session that can ask the user, or remove the marker.\n"}
	}
	return policy.Decision{Level: policy.LevelAsk, Message: message}
}

func committedWriteConfig(ctx context.Context, repo *vcs.Repo, path string) ([]byte, bool, error) {
	if text, ok := repo.BaseContent(ctx, path, ""); ok {
		return []byte(text), true, nil
	}
	var result xshell.Result
	var err error
	if repo.Kind == vcs.KindJJ {
		result, err = xshell.RunInC(ctx, repo.Root, "jj", "--ignore-working-copy", "--no-pager", "file", "list", "-r", "@-", "-T", `"present"`, vcs.JJFilePatterns([]string{path})[0])
	} else {
		result, err = xshell.RunInC(ctx, repo.Root, "git", "--literal-pathspecs", "ls-tree", "-z", "HEAD", "--", path)
		if err == nil && result.Code != 0 && unbornWriteBase(ctx, repo.Root) {
			return nil, false, nil
		}
	}
	if err != nil {
		return nil, false, fmt.Errorf("inspect committed tree for %s: %w", path, err)
	}
	if result.Code == 0 && len(result.Stdout) == 0 {
		return nil, false, nil
	}
	return nil, false, fmt.Errorf("could not read committed %s", path)
}

func unbornWriteBase(ctx context.Context, root string) bool {
	head, err := xshell.RunInC(ctx, root, "git", "symbolic-ref", "--quiet", "HEAD")
	if err != nil || head.Code != 0 {
		return false
	}
	ref, err := xshell.RunInC(ctx, root, "git", "show-ref", "--verify", "--quiet", strings.TrimSpace(string(head.Stdout)))
	return err == nil && ref.Code == 1
}

func writeScanError(rel string, err error) policy.Decision {
	var infra *comments.InfrastructureError
	if errors.As(err, &infra) && strings.HasPrefix(infra.Error(), "comment gate: ast-grep unavailable") {
		return policy.Decision{Level: policy.LevelWarn, Message: "substrate: ast-grep is unavailable; the write-time comment check skipped " + rel + "."}
	}
	return policy.Decision{Level: policy.LevelAllow}
}

func writeRefusalMessage(cfg *config.Config, findings slop.Introduction) string {
	const (
		commentHeading = "substrate: this edit adds comments the comment policy refuses\n"
		proseHeading   = "substrate: this edit adds sentences the prose policy refuses\n"
		intentRemedy   = "Delete these comments, or move the fact into names or structure. A comment that stays states a reason, invariant, unit or external constraint the code cannot show, for example: // The API drops the first request after a deploy, so retry once (#412).\n"
		directRemedy   = "This repository allows no authored comments except machine directives. Delete them and move the fact into names or structure.\n"
		proseRemedy    = "Rewrite these sentences in plain language.\n"
	)
	var commentLines, proseLines []string
	for _, f := range findings.Comments {
		if strings.HasPrefix(f.Rule, "prose/") {
			proseLines = append(proseLines, f.String())
		} else {
			commentLines = append(commentLines, f.String())
		}
	}
	for _, f := range findings.Prose {
		proseLines = append(proseLines, f.String())
	}
	var message strings.Builder
	if len(commentLines) != 0 {
		sort.Strings(commentLines)
		message.WriteString(commentHeading)
		for _, line := range commentLines {
			message.WriteString(line)
			message.WriteByte('\n')
		}
		if cfg.Directives() {
			message.WriteString(directRemedy)
		} else {
			message.WriteString(intentRemedy)
		}
	}
	if len(proseLines) != 0 {
		sort.Strings(proseLines)
		message.WriteString(proseHeading)
		for _, line := range proseLines {
			message.WriteString(line)
			message.WriteByte('\n')
		}
		message.WriteString(proseRemedy)
	}
	return message.String()
}

func writeMarkerQuestions(rel string, kind slop.Kind, markers []string) string {
	name := "comment"
	if kind == slop.KindMarkdown {
		name = "prose"
	}
	var message strings.Builder
	for i, marker := range markers {
		lineText := strings.TrimPrefix(marker, rel+":")
		line, text, _ := strings.Cut(lineText, ": ")
		if i != 0 {
			message.WriteByte('\n')
		}
		fmt.Fprintf(&message, "Approve the new gate:allow-%s at %s:%s? It exempts this text from the %s policy: %s", name, rel, line, name, text)
	}
	return message.String()
}

func protectWriteDecision(ctx context.Context, e env, payload hookPayload, in policy.Input, cfg *config.Config) policy.Decision {
	decision := policy.ProtectPaths(in, cfg, e.repoRoot)
	if decision.Level == policy.LevelBlock || kitver.Major(e.paths().RepoRoot) < 1 {
		return decision
	}
	targets := writeRenameTargets(payload, in.Cwd)
	extra := in
	for _, path := range targets {
		extra.FilePath = path
		pathDecision := policy.ProtectPaths(extra, cfg, e.repoRoot)
		decision = combineWritePolicy(decision, pathDecision)
		if decision.Level == policy.LevelBlock {
			return decision
		}
	}
	mode, _ := jqAlt(payload.value, "permission_mode")
	decision = combineWritePolicy(decision, writeRefusal(ctx, e, in, cfg, mode))
	for _, path := range targets {
		if decision.Level == policy.LevelBlock {
			break
		}
		extra.FilePath = path
		decision = combineWritePolicy(decision, writeRefusal(ctx, e, extra, cfg, mode))
	}
	return decision
}

func combineWritePolicy(first, second policy.Decision) policy.Decision {
	if second.Level > first.Level {
		return second
	}
	if second.Level == policy.LevelAsk && first.Level == policy.LevelAsk {
		first.Message += "\n" + second.Message
	}
	return first
}

func writeRenameTargets(payload hookPayload, cwd string) []string {
	tool, _ := jqAlt(payload.value, "tool_name")
	if tool != "edit" || cwd == "" {
		return nil
	}
	root, ok := payload.value.(*canonjson.Object)
	if !ok {
		return nil
	}
	value, _ := root.Get("tool_input")
	input, ok := value.(*canonjson.Object)
	if !ok {
		return nil
	}
	edits, _ := input.Get("edits")
	entries, ok := edits.([]canonjson.Value)
	if !ok {
		return nil
	}
	var paths []string
	for _, edit := range entries {
		entry, ok := edit.(*canonjson.Object)
		if !ok {
			continue
		}
		value, _ := entry.Get("rename")
		name, ok := value.(string)
		if !ok || name == "" {
			continue
		}
		if !filepath.IsAbs(name) {
			name = filepath.Join(cwd, name)
		}
		name = filepath.Clean(name)
		if !slices.Contains(paths, name) {
			paths = append(paths, name)
		}
	}
	return paths
}
