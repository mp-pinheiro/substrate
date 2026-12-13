package hook

import (
	"bytes"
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
	"github.com/mp-pinheiro/substrate/internal/gate"
	"github.com/mp-pinheiro/substrate/internal/policy"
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
	var uncertainEdits []policy.MarkerEditText
	if !certain {
		uncertainEdits = policy.UncertainMarkerEdits(abs, in.Raw, before)
		if len(uncertainEdits) == 0 {
			return allow
		}
	}
	var lm *config.LangMap
	uncertain := func() policy.Decision {
		if certain {
			uncertainEdits = policy.UncertainMarkerEdits(abs, in.Raw, before)
		}
		return uncertainWriteMarkers(ctx, cfg, lm, rel, before, uncertainEdits, cannotAsk)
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
	if certain && candidateErr != nil && hasSlopWriteClaim(cfg, lm, rel, afterBytes) {
		return invalidWritePolicy(candidateErr)
	}
	rev, err := repo.WorkingParentRevision(ctx)
	if err != nil {
		return uncertain()
	}
	settings, err := gate.LoadSlopPolicy(func(path string) ([]byte, bool, error) {
		return committedWriteConfig(ctx, repo, rev, path)
	}, candidate, lm, 1)
	if err != nil {
		return uncertain()
	}
	cfg, lm = settings.Config, settings.LangMap
	if certain && candidateErr != nil {
		if hasSlopWriteClaim(cfg, lm, rel, afterBytes) {
			return invalidWritePolicy(candidateErr)
		}
		return allow
	}
	kind := slop.Classify(cfg, lm, rel, afterBytes)
	beforeBytes := []byte(before)
	beforeKind, priorPath := slop.KindNone, rel
	if before != "" {
		if renameSource == "" {
			beforeKind = slop.Classify(cfg, lm, rel, beforeBytes)
		} else if source, err := filepath.Rel(root, renameSource); err == nil && source != ".." && !strings.HasPrefix(source, "../") {
			if committed, found := repo.BaseContent(ctx, source, rev); found && settings.ScansRenameSource(source, kind, []byte(committed)) {
				beforeKind, priorPath = kind, source
			}
		}
	}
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
	var scanner *comments.Scanner
	if kind == slop.KindSource || beforeKind == slop.KindSource {
		scanner = slop.NewScanner(cfg)
	}
	base, err := slop.Scan(ctx, scanner, cfg, lm, priorPath, beforeKind, beforeBytes)
	if err != nil {
		return finish(combineWritePolicy(writeScanError(rel, err), uncertain()))
	}
	if base.Comments.Malformed {
		return finish(uncertain())
	}
	current, err := slop.Scan(ctx, scanner, cfg, lm, rel, kind, afterBytes)
	if err != nil {
		return finish(combineWritePolicy(writeScanError(rel, err), uncertain()))
	}
	if current.Comments.Malformed {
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

func uncertainWriteMarkers(ctx context.Context, cfg *config.Config, lm *config.LangMap, rel, before string, edits []policy.MarkerEditText, cannotAsk bool) policy.Decision {
	allow := policy.Decision{Level: policy.LevelAllow}
	original := []byte(before)
	var questions []string
	var seen []string
	var scanner *comments.Scanner
	for _, edit := range edits {
		after := []byte(edit.After)
		coverage := original
		if edit.Whole {
			coverage = after
		}
		kind := slopWriteClaim(cfg, lm, rel, coverage)
		if kind == slop.KindNone {
			continue
		}
		var markers []slop.Marker
		var inContext []slop.Marker
		if edit.IsInstruction {
			for _, token := range policy.MarkerInstructionTokens(edit.After) {
				markers = append(markers, slop.Marker{Token: token})
			}
		} else {
			oldText := edit.Before
			if edit.Op == "before" || edit.Op == "after" {
				oldText = ""
			}
			if !edit.Whole && kind == slop.KindSource && slopWriteClaim(cfg, lm, rel, nil) == slop.KindNone && bytes.HasPrefix(original, []byte("#!")) {
				row, _, _ := bytes.Cut(original, []byte{'\n'})
				after = []byte(string(row) + "\n" + edit.After)
				oldText = string(row) + "\n" + oldText
			}
			if kind == slop.KindSource && scanner == nil {
				scanner = slop.NewScanner(cfg)
			}
			if old, next, ok := markerEditProjection(before, edit); ok {
				if found, parsed := scanAddedMarkers(ctx, scanner, cfg, lm, rel, kind, []byte(old), []byte(next)); parsed {
					if len(found) == 0 {
						continue
					}
					inContext = found
				}
			}
			markers, _ = scanAddedMarkers(ctx, scanner, cfg, lm, rel, kind, []byte(oldText), after)
			if len(inContext) != 0 {
				markers = slices.DeleteFunc(markers, func(marker slop.Marker) bool { return !hasMarkerToken(inContext, marker.Token) })
				inContext = slices.DeleteFunc(inContext, func(marker slop.Marker) bool { return hasMarkerToken(markers, marker.Token) })
			}
		}
		if edit.Precise {
			inContext, markers = markers, nil
		}
		inContext = slices.DeleteFunc(inContext, func(marker slop.Marker) bool { return slices.Contains(seen, marker.Token) })
		if len(inContext) != 0 {
			questions = append(questions, writeMarkerQuestions(rel, inContext))
			for _, marker := range inContext {
				seen = append(seen, marker.Token)
			}
		}
		for _, marker := range markers {
			if slices.Contains(seen, marker.Token) {
				continue
			}
			seen = append(seen, marker.Token)
			context := "It exempts text from the policy"
			if marker.Token != "gate:allow-comment" && marker.Token != "gate:allow-prose" {
				context = "Substrate does not check this marker, and it exempts text from the comment policy"
			}
			questions = append(questions, fmt.Sprintf("Approve the new %s in %s? %s; the exact edit could not be rebuilt.", marker.Token, rel, context))
		}
	}
	if len(questions) == 0 {
		return allow
	}
	return writeMarkerDecision(cannotAsk, strings.Join(questions, "\n"))
}

func hasMarkerToken(markers []slop.Marker, token string) bool {
	return slices.ContainsFunc(markers, func(marker slop.Marker) bool { return marker.Token == token })
}

func scanAddedMarkers(ctx context.Context, scanner *comments.Scanner, cfg *config.Config, lm *config.LangMap, rel string, kind slop.Kind, before, after []byte) ([]slop.Marker, bool) {
	next, err := slop.Scan(ctx, scanner, cfg, lm, rel, kind, after)
	if err != nil || next.Comments.Malformed {
		return nil, false
	}
	var old slop.Result
	if bytes.Contains(before, []byte("gate:allow-")) {
		old, err = slop.Scan(ctx, scanner, cfg, lm, rel, kind, before)
		if err != nil {
			return nil, false
		}
	}
	return slop.NewMarkers(next, old), true
}

func markerEditProjection(before string, edit policy.MarkerEditText) (string, string, bool) {
	if edit.Op == "" || edit.Before == "" {
		return "", "", false
	}
	before = strings.ReplaceAll(before, "\r\n", "\n")
	old := strings.ReplaceAll(edit.Before, "\r\n", "\n")
	next := strings.ReplaceAll(edit.After, "\r\n", "\n")
	if edit.Op == "replace" && edit.All && strings.Contains(before, old) {
		return before, strings.ReplaceAll(before, old, next), true
	}
	start := strings.Index(before, old)
	end := start + len(old)
	if start < 0 && edit.Op != "replace" && !strings.Contains(old, "…") && !strings.Contains(next, "…") {
		start, end = markerWhitespaceMatch(before, old)
	} else if start >= 0 && strings.Contains(before[start+1:], old) {
		return "", "", false
	}
	if start < 0 {
		return "", "", false
	}
	lineStart := strings.LastIndexByte(before[:start], '\n') + 1
	switch edit.Op {
	case "before":
		start, end = lineStart, lineStart
		next += "\n"
	case "after":
		if end > 0 && before[end-1] == '\n' {
			end--
		} else if n := strings.IndexByte(before[end:], '\n'); n >= 0 {
			end += n
		} else {
			end = len(before)
		}
		start = end
		next = "\n" + next
	case "rep", "repn":
		if next != strings.TrimLeft(next, " \t") && strings.Trim(before[lineStart:start], " \t") == "" {
			start = lineStart
		}
	}
	return before, before[:start] + next + before[end:], true
}

func markerWhitespaceMatch(content, anchor string) (int, int) {
	space := func(ch rune) bool { return ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '\f' }
	strip := func(ch rune) rune {
		if space(ch) {
			return -1
		}
		return ch
	}
	needle := strings.Map(strip, anchor)
	if needle == "" {
		return -1, -1
	}
	haystack := strings.Map(strip, content)
	offset := strings.Index(haystack, needle)
	if offset < 0 || strings.Contains(haystack[offset+1:], needle) {
		return -1, -1
	}
	last := offset + len(needle) - 1
	start, count := -1, 0
	for i := range len(content) {
		if space(rune(content[i])) {
			continue
		}
		if count == offset {
			start = i
		}
		if count == last {
			return start, i + 1
		}
		count++
	}
	return -1, -1
}

func invalidWritePolicy(err error) policy.Decision {
	return policy.Decision{Level: policy.LevelBlock, Message: "substrate: invalid comment or prose policy: " + err.Error() + "\n"}
}

func hasSlopWriteClaim(cfg *config.Config, lm *config.LangMap, rel string, content []byte) bool {
	return slopWriteClaim(cfg, lm, rel, content) != slop.KindNone
}

func slopWriteClaim(cfg *config.Config, lm *config.LangMap, rel string, content []byte) slop.Kind {
	switch slop.Classify(cfg, lm, rel, content) {
	case slop.KindMarkdown:
		return slop.KindMarkdown
	case slop.KindSource:
		line, _, _ := bytes.Cut(content, []byte{'\n'})
		entry, ok := cfg.ScopedEntryForSource(lm, rel, string(line))
		if ok && config.IsSourceMode(entry.Mode, true) {
			return slop.KindSource
		}
	}
	return slop.KindNone
}

func writeMarkerDecision(cannotAsk bool, message string) policy.Decision {
	if cannotAsk {
		return writeApprovalBlock(message)
	}
	return policy.Decision{Level: policy.LevelAsk, Message: message}
}

func writeApprovalBlock(message string) policy.Decision {
	return policy.Decision{Level: policy.LevelBlock, Message: strings.TrimRight(message, "\n") +
		"\nThis session cannot ask the user, so the change is blocked. Hand it to the user.\n"}
}

func committedWriteConfig(ctx context.Context, repo *vcs.Repo, rev, path string) ([]byte, bool, error) {
	if text, ok := repo.BaseContent(ctx, path, rev); ok {
		return []byte(text), true, nil
	}
	var result xshell.Result
	var err error
	if repo.Kind == vcs.KindJJ {
		result, err = xshell.RunInC(ctx, repo.Root, "jj", "--ignore-working-copy", "--no-pager", "file", "list", "-r", rev, "-T", `"present"`, vcs.JJFilePatterns([]string{path})[0])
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
	decision := policy.ProtectPaths(in, cfg, e.repoRoot)
	if decision.Level == policy.LevelBlock || !modern {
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
		pathDecision := policy.ProtectPaths(extra, cfg, e.repoRoot)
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
