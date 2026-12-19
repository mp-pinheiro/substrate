package hook

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/canonjson"
	"github.com/mp-pinheiro/substrate/internal/comments"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/gate"
	"github.com/mp-pinheiro/substrate/internal/gitobj"
	"github.com/mp-pinheiro/substrate/internal/policy"
	"github.com/mp-pinheiro/substrate/internal/prose"
	"github.com/mp-pinheiro/substrate/internal/slop"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

func writeRefusal(ctx context.Context, e env, in policy.Input, cfg *config.Config, cannotAsk bool) policy.Decision {
	allow := policy.Decision{Level: policy.LevelAllow}
	abs := policy.WriteTargetPath(e.repoRoot, in.FilePath)
	root := policy.WriteTargetPath("", e.repoRoot)
	rel, err := filepath.Rel(root, abs)
	if abs == "" || err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return allow
	}
	repo, err := e.repo()
	if err != nil || repo.OutsideWorktreeScan(ctx, rel) {
		return allow
	}
	before, after, renameSource, certain := policy.RebuildEdit(abs, in.Raw)
	if certain && (after == "" || renameSource == "" && before == after) {
		return allow
	}
	beforeName := rel
	if renameSource != "" {
		beforeName = renameSource
	}
	generated := func(text string) bool {
		_, ok := comments.GeneratedHeader(rel, []byte(text))
		return ok
	}
	var markerEdit policy.MarkerEdit
	if !certain {
		markerEdit = policy.RebuildMarkerEdit(abs, in.Raw, after, false, generated)
		if len(markerEdit.Tokens) == 0 && !markerEdit.Generated &&
			(!markerEdit.Exact || !strings.Contains(markerEdit.After, "gate:allow-") && !generated(markerEdit.After)) {
			return allow
		}
	}
	var lm *config.LangMap
	var claimBase []byte
	checks := slopChecks{comments: true, prose: true}
	uncertain := func() policy.Decision {
		if certain {
			markerEdit = policy.RebuildMarkerEdit(abs, in.Raw, after, true, generated)
		}
		return uncertainWriteMarkers(ctx, cfg, lm, rel, beforeName, before, markerEdit, claimBase, checks, cannotAsk)
	}
	candidateErr := cfg.PolicyErr()
	candidate := cfg
	if candidateErr != nil {
		if rel == "substrate.json" {
			return allow
		}
		candidate = &config.Config{}
	}
	lm, _ = config.LoadLangMap(e.paths().LangMapPath)
	afterBytes := []byte(after)
	if certain && candidateErr != nil && slopWriteClaim(cfg, lm, rel, afterBytes, nil) != slop.KindNone {
		return invalidWritePolicy(candidateErr)
	}
	rev, err := repo.WorkingParentRevision(ctx)
	if err != nil {
		return uncertain()
	}
	settings, err := loadWriteSlopPolicy(ctx, repo, rev, candidate, lm)
	if err != nil {
		return uncertain()
	}
	cfg, lm = settings.Config, settings.LangMap
	checks = enabledSlopChecks(cfg)
	beforeBytes := []byte(before)
	if renameSource == "" && (checks.comments || checks.prose || candidateErr != nil) {
		coverage := afterBytes
		if !certain {
			coverage = beforeBytes
			if markerEdit.Exact {
				coverage = []byte(markerEdit.After)
			}
		}
		if needsPriorSourceClaim(cfg, lm, rel, coverage) ||
			certain && before != "" && needsPriorSourceClaim(cfg, lm, rel, beforeBytes) {
			if committed, found := repo.BaseContent(ctx, rel, rev); found {
				claimBase = []byte(committed)
			}
		}
	}
	if certain && candidateErr != nil {
		if slopWriteClaim(cfg, lm, rel, afterBytes, claimBase) != slop.KindNone {
			return invalidWritePolicy(candidateErr)
		}
		return allow
	}
	kind := slop.ClassifyWithBase(cfg, lm, rel, afterBytes, claimBase)
	finish := func(d policy.Decision) policy.Decision {
		if settings.Warning != nil {
			warning := "substrate: " + settings.Warning.Error()
			switch d.Level {
			case policy.LevelAllow:
				return policy.Decision{Level: policy.LevelWarn, Message: warning}
			case policy.LevelBlock:
				d.Message = warning + "\n" + d.Message
			default:
				d.Message = strings.TrimRight(d.Message, "\n") + "\n" + warning
			}
		}
		return d
	}
	if !certain {
		return finish(uncertain())
	}
	if kind == slop.KindNone {
		return allow
	}
	if !checks.runs(kind) {
		return finish(allow)
	}
	if kind == slop.KindSource {
		if question := generatedHeaderQuestion(rel, beforeName, before, after, true, false); question != "" {
			return finish(writeMarkerDecision(cannotAsk, question))
		}
	}
	beforeKind, priorPath := slop.KindNone, rel
	if before != "" {
		if renameSource == "" {
			beforeKind = slop.ClassifyWithBase(cfg, lm, rel, beforeBytes, claimBase)
			if !checks.runs(beforeKind) {
				beforeKind = slop.KindNone
			}
		} else if source, err := filepath.Rel(root, renameSource); err == nil && source != ".." && !strings.HasPrefix(source, "../") {
			if committed, found := repo.BaseContent(ctx, source, rev); found && settings.ScansRenameSource(source, kind, []byte(committed)) {
				beforeKind, priorPath = kind, source
			}
		}
	}
	var scanner *comments.Scanner
	if kind == slop.KindSource || beforeKind == slop.KindSource {
		scanner = slop.NewScanner(cfg)
	}
	var base, current slop.Result
	if kind == slop.KindSource && beforeKind == slop.KindSource && renameSource == "" {
		base, current, err = slop.ScanSourcePair(ctx, scanner, lm, rel, beforeBytes, afterBytes, claimBase)
	} else {
		base, err = slop.ScanWithBase(ctx, scanner, cfg, lm, priorPath, beforeKind, beforeBytes, claimBase)
		if err == nil && !base.Comments.Malformed {
			current, err = slop.ScanWithBase(ctx, scanner, cfg, lm, rel, kind, afterBytes, claimBase)
		}
	}
	if err != nil {
		return finish(combineWritePolicy(writeScanError(rel, err), uncertain()))
	}
	if base.Comments.Malformed || current.Comments.Malformed {
		return finish(uncertain())
	}
	findings := slop.Introduced(current, base)
	if !findings.Empty() {
		return finish(policy.Decision{Level: policy.LevelBlock, Message: writeRefusalMessage(cfg, findings)})
	}
	markers := slop.NewMarkers(current, base)
	if len(markers) == 0 {
		return finish(allow)
	}
	return finish(writeMarkerDecision(cannotAsk, writeMarkerQuestions(rel, markers)))
}

func uncertainWriteMarkers(
	ctx context.Context, cfg *config.Config, lm *config.LangMap,
	rel, beforeName, before string, edit policy.MarkerEdit, claimBase []byte, checks slopChecks, cannotAsk bool,
) policy.Decision {
	coverage := before
	if edit.Exact {
		coverage = edit.After
	}
	kind := slopWriteClaim(cfg, lm, rel, []byte(coverage), claimBase)
	if !checks.runs(kind) {
		return policy.Decision{Level: policy.LevelAllow}
	}
	var question string
	if kind == slop.KindSource {
		question = generatedHeaderQuestion(rel, beforeName, before, edit.After, edit.Exact, edit.Generated)
	}
	if edit.Exact {
		if !strings.Contains(edit.After, "gate:allow-") {
			return writeMarkerDecision(cannotAsk, question)
		}
		if markers, parsed := scanAddedMarkers(ctx, cfg, lm, rel, kind, []byte(before), []byte(edit.After), claimBase); parsed {
			if len(markers) != 0 {
				return writeMarkerDecision(cannotAsk, writeMarkerQuestions(rel, markers))
			}
			return writeMarkerDecision(cannotAsk, question)
		}
	}
	var questions strings.Builder
	questions.WriteString(question)
	for _, token := range edit.Tokens {
		if questions.Len() != 0 {
			questions.WriteByte('\n')
		}
		context := "It exempts text from the policy"
		if token != "gate:allow-comment" && token != "gate:allow-prose" {
			context = "Substrate does not check this marker, and it exempts text from the comment policy"
		}
		fmt.Fprintf(&questions, "Approve the new %s in %s? %s; the exact edit could not be rebuilt.", token, rel, context)
	}
	return writeMarkerDecision(cannotAsk, questions.String())
}

func generatedHeaderQuestion(rel, beforeName, before, after string, exact, inserted bool) string {
	var line int
	if exact {
		var ok bool
		line, ok = comments.GeneratedHeader(rel, []byte(after))
		if !ok {
			return ""
		}
	} else if !inserted {
		return ""
	}
	if _, ok := comments.GeneratedHeader(beforeName, []byte(before)); ok {
		return ""
	}
	if exact {
		return fmt.Sprintf("Approve the new generated-file header at %s:%d? It exempts the whole file from the comment policy.", rel, line)
	}
	return fmt.Sprintf("Approve the possible new generated-file header in %s? It would exempt the whole file from the comment policy; the exact edit could not be rebuilt.", rel)
}

func scanAddedMarkers(
	ctx context.Context, cfg *config.Config, lm *config.LangMap, rel string, kind slop.Kind, before, after, claimBase []byte,
) ([]slop.Marker, bool) {
	beforeKind := slop.KindNone
	if bytes.Contains(before, []byte("gate:allow-")) && slopWriteClaim(cfg, lm, rel, before, claimBase) == kind {
		beforeKind = kind
	}
	var scanner *comments.Scanner
	if kind == slop.KindSource || beforeKind == slop.KindSource {
		scanner = slop.NewScanner(cfg)
	}
	next, err := slop.ScanWithBase(ctx, scanner, cfg, lm, rel, kind, after, claimBase)
	if err != nil || next.Comments.Malformed {
		return nil, false
	}
	var old slop.Result
	if beforeKind != slop.KindNone {
		old, err = slop.ScanWithBase(ctx, scanner, cfg, lm, rel, beforeKind, before, claimBase)
		if err != nil {
			return nil, false
		}
	}
	return slop.NewMarkers(next, old), true
}

func invalidWritePolicy(err error) policy.Decision {
	return policy.Decision{Level: policy.LevelBlock, Message: "substrate: invalid comment or prose policy: " + err.Error() + "\n"}
}

func slopWriteClaim(cfg *config.Config, lm *config.LangMap, rel string, content, before []byte) slop.Kind {
	switch slop.ClassifyWithBase(cfg, lm, rel, content, before) {
	case slop.KindMarkdown:
		return slop.KindMarkdown
	case slop.KindSource:
		entry, ok := cfg.ScopedEntryForChange(lm, rel, content, before)
		if ok && config.IsSourceMode(entry.Mode, true) {
			return slop.KindSource
		}
	}
	return slop.KindNone
}

func writeMarkerDecision(cannotAsk bool, message string) policy.Decision {
	if message == "" {
		return policy.Decision{Level: policy.LevelAllow}
	}
	if cannotAsk {
		return writeApprovalBlock(message)
	}
	return policy.Decision{Level: policy.LevelAsk, Message: message}
}

func writeApprovalBlock(message string) policy.Decision {
	return policy.Decision{Level: policy.LevelBlock, Message: strings.TrimRight(message, "\n") +
		"\nThis session cannot ask the user, so the change is blocked. Hand it to the user.\n"}
}

type writePolicyReader struct {
	cmd         *exec.Cmd
	in          io.WriteCloser
	out         io.ReadCloser
	frames      *bufio.Reader
	batchFailed bool
	unborn      bool
	unbornAsked bool
	objects     *gitobj.Repo
	objectsOpen bool
}

func loadWriteSlopPolicy(ctx context.Context, repo *vcs.Repo, rev string, cfg *config.Config, lm *config.LangMap) (gate.SlopPolicy, error) {
	var reader writePolicyReader
	defer reader.close()
	policy, err := gate.LoadSlopPolicy(func(path string) ([]byte, bool, error) {
		return reader.committedWriteConfig(ctx, repo, rev, path)
	}, cfg, lm, 1)
	if err != nil {
		return policy, fmt.Errorf("%w", err)
	}
	return policy, nil
}

func (r *writePolicyReader) committedWriteConfig(ctx context.Context, repo *vcs.Repo, rev, path string) ([]byte, bool, error) {
	if !r.unbornAsked {
		r.unbornAsked = true
		r.unborn = repo.UnbornGitHead()
	}
	if r.unborn {
		return nil, false, nil
	}
	if repo.GitUsable() {
		if !r.objectsOpen {
			r.objectsOpen = true
			r.objects, _ = gitobj.Open(repo.Root)
		}
		if r.objects != nil {
			switch data, status := r.objects.HeadBlob(path); status {
			case gitobj.Found:
				return data, true, nil
			case gitobj.Absent:
				return nil, false, nil
			}
		}
	}
	if repo.Kind != vcs.KindJJ && !r.batchFailed {
		data, framed := r.batchBlob(ctx, repo.Root, path)
		if framed {
			if data != nil {
				return data, true, nil
			}
			return r.inspect(ctx, repo, rev, path)
		}
		r.close()
		r.batchFailed = true
	}
	if text, ok := repo.BaseContent(ctx, path, rev); ok {
		return []byte(text), true, nil
	}
	return r.inspect(ctx, repo, rev, path)
}

func (r *writePolicyReader) start(ctx context.Context, root string) bool {
	cmd := exec.CommandContext(ctx, "git", "cat-file", "--batch=%(objecttype) %(objectsize)")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	in, err := cmd.StdinPipe()
	if err != nil {
		return false
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return false
	}
	if err := cmd.Start(); err != nil {
		_ = in.Close()
		_ = out.Close()
		return false
	}
	r.cmd, r.in, r.out, r.frames = cmd, in, out, bufio.NewReader(out)
	return true
}

func (r *writePolicyReader) close() {
	if r.cmd != nil {
		_ = r.in.Close()
		_ = r.out.Close()
		_ = r.cmd.Wait()
		r.cmd = nil
	}
}

func (r *writePolicyReader) batchBlob(ctx context.Context, root, path string) ([]byte, bool) {
	if path != "substrate.json" && path != ".substrate/langmap.json" {
		return nil, false
	}
	if r.cmd == nil && !r.start(ctx, root) {
		return nil, false
	}
	object := "HEAD:" + path
	if _, err := io.WriteString(r.in, object+"\n"); err != nil {
		return nil, false
	}
	header, err := r.frames.ReadString('\n')
	if err != nil {
		return nil, false
	}
	if header == object+" missing\n" {
		return nil, true
	}
	size, ok := strings.CutPrefix(strings.TrimSuffix(header, "\n"), "blob ")
	n, err := strconv.Atoi(size)
	if !ok || err != nil || n < 0 {
		return nil, false
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r.frames, data); err != nil {
		return nil, false
	}
	end, err := r.frames.ReadByte()
	return data, err == nil && end == '\n'
}

func (r *writePolicyReader) inspect(ctx context.Context, repo *vcs.Repo, rev, path string) ([]byte, bool, error) {
	var result xshell.Result
	var err error
	if repo.Kind == vcs.KindJJ {
		result, err = xshell.RunInC(ctx, repo.Root, "jj", "--ignore-working-copy", "--no-pager", "file", "list", "-r", rev, "-T", `"present"`, vcs.JJFilePatterns([]string{path})[0])
	} else {
		result, err = xshell.RunInC(ctx, repo.Root, "git", "--literal-pathspecs", "ls-tree", "-z", "HEAD", "--", path)
		if err == nil && result.Code != 0 && unbornWriteBase(ctx, repo.Root) {
			r.unborn = true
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
	var commentFindings slop.Introduction
	proseFindings := slop.Introduction{Prose: findings.Prose}
	for _, f := range findings.Comments {
		if strings.HasPrefix(f.Rule, "prose/") {
			proseFindings.Comments = append(proseFindings.Comments, f)
		} else {
			commentFindings.Comments = append(commentFindings.Comments, f)
		}
	}
	var message strings.Builder
	if !commentFindings.Empty() {
		message.WriteString(commentHeading)
		for _, line := range commentFindings.Lines() {
			message.WriteString(line)
			message.WriteByte('\n')
		}
		if cfg.Directives() {
			message.WriteString(directRemedy)
		} else {
			message.WriteString(intentRemedy)
		}
	}
	if !proseFindings.Empty() {
		message.WriteString(proseHeading)
		for _, line := range proseFindings.Lines() {
			message.WriteString(line)
			message.WriteByte('\n')
		}
		message.WriteString(proseRemedy)
		for _, remedy := range packRemedies {
			if slices.ContainsFunc(proseFindings.Prose, func(f prose.Finding) bool { return f.Pack == remedy.pack }) {
				message.WriteString(remedy.text)
			}
		}
	}
	return message.String()
}

var packRemedies = []struct{ pack, text string }{
	{"volatile", "Drop figures, counts and line numbers that change with the code, or keep a reference value in a table.\n"},
	{"identifiers", "Link the commit, release or run instead of quoting its ID.\n"},
	{"timeless", "Describe the behavior as it is, without a point in time.\n"},
	{"density", "Split long sentences and paragraphs, and split or cut long sections.\n"},
}

func writeMarkerQuestions(rel string, markers []slop.Marker) string {
	var message strings.Builder
	for i, marker := range markers {
		if i != 0 {
			message.WriteByte('\n')
		}
		switch marker.Token {
		case "gate:allow-comment", "gate:allow-prose":
			name := strings.TrimPrefix(marker.Token, "gate:allow-")
			fmt.Fprintf(&message, "Approve the new %s at %s:%d? It exempts this text from the %s policy: %s", marker.Token, rel, marker.Line, name, marker.Text)
		default:
			fmt.Fprintf(&message, "Approve the new %s at %s:%d? Substrate does not check this marker, and it exempts this text from the comment policy: %s", marker.Token, rel, marker.Line, marker.Text)
		}
	}
	return message.String()
}

func protectWriteDecision(ctx context.Context, e env, payload hookPayload, in policy.Input, cfg *config.Config, modern bool) policy.Decision {
	if !modern {
		return policy.ProtectPaths(in, cfg, e.repoRoot)
	}
	decision := policy.ProtectPathsV1(in, cfg, e.repoRoot)
	if decision.Level == policy.LevelBlock {
		return decision
	}
	cannotAsk := cannotAskWritePolicy(payload)
	var targets []string
	if routed, _ := jqAlt(payload.value, "substrate_resolved_target"); routed != "true" {
		targets = writeRenameTargets(payload, in.Cwd)
	}
	extra := in
	for _, path := range targets {
		extra.FilePath = path
		pathDecision := policy.ProtectPathsV1(extra, cfg, e.repoRoot)
		decision = combineWritePolicy(decision, pathDecision)
		if decision.Level == policy.LevelBlock {
			return decision
		}
	}
	decision = combineWritePolicy(decision, writeRefusal(ctx, e, in, cfg, cannotAsk))
	for _, path := range targets {
		if decision.Level == policy.LevelBlock {
			break
		}
		extra.FilePath = path
		decision = combineWritePolicy(decision, writeRefusal(ctx, e, extra, cfg, cannotAsk))
	}
	if decision.Level == policy.LevelAsk && cannotAsk {
		return writeApprovalBlock(decision.Message)
	}
	return decision
}

func cannotAskWritePolicy(payload hookPayload) bool {
	noUI, _ := jqAlt(payload.value, "substrate_no_ui")
	mode, _ := jqAlt(payload.value, "permission_mode")
	return noUI == "true" || mode == "bypassPermissions" || mode == "dontAsk"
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
		name = policy.ResolveOMPWritePath(cwd, policy.OMPLocalOperand(name, true))
		if name == "" {
			continue
		}
		if !slices.Contains(paths, name) {
			paths = append(paths, name)
		}
	}
	return paths
}
