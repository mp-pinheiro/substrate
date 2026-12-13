package hook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/mp-pinheiro/substrate/internal/canonjson"
	"github.com/mp-pinheiro/substrate/internal/checkout"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/lifecycle"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

const (
	readNoteTTL = 7 * 24 * time.Hour
	readLine    = `[Ll]?[0-9]+`
	readRange   = `(?:-[0-9]+|` + readLine + `(?:(?:-|\.\.)(?:` + readLine + `)?|\+` + readLine + `)?)`
	readRanges  = readRange + `(?:,:?` + readRange + `)*`

	intentReadNote     = `Substrate: this file has %d grandfathered comment finding(s) recorded as debt in substrate-baseline.json. They are not this repository's comment style, and new or edited comments that match a comment rule are refused. A comment here states a reason, invariant, unit or external constraint the code cannot show, such as "// The API drops the first request after a deploy, so retry once (#412)."`
	directivesReadNote = `Substrate: this file has %d grandfathered comment(s) recorded as debt in substrate-baseline.json. They are not this repository's comment style. This repository allows no authored comments except machine directives, so put the fact in names or structure; new or edited comments are refused.`
	proseReadNote      = `Substrate: this document has %d grandfathered prose finding(s) recorded as debt in substrate-baseline.json. They are not this repository's writing style, and new or edited sentences that match a blocking prose rule are refused.`
)

var readNoteSelector = regexp.MustCompile(`:(?:raw(?::` + readRanges + `)?|` + readRanges + `(?::raw)?)$`)

func readNotePolicy(ctx context.Context, e env) []byte {
	sentence := lifecycle.CommentPolicySentence(ctx, e.paths())
	if sentence == "" {
		return nil
	}
	return []byte(sentence + "\n")
}

func readNote(ctx context.Context, e env, payload hookPayload) []byte {
	obj, ok := payload.value.(*canonjson.Object)
	if payload.malformed || !ok {
		return nil
	}
	session := readNoteString(obj, "session_id")
	v, _ := obj.Get("tool_input")
	input, ok := v.(*canonjson.Object)
	if session == "" || !ok {
		return nil
	}
	if agent := readNoteString(obj, "agent_id"); agent != "" {
		session += "\x00" + agent
	}
	paths := e.paths()

	target := readNotePath(input, readNoteString(obj, "cwd"))
	if target == "" {
		return nil
	}
	root := checkout.Canonical(paths.RepoRoot)
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return nil
	}

	baseline, err := config.LoadBaseline(paths.BaselinePath)
	if err != nil {
		return nil
	}
	commentCount, err := baseline.Allowance("comments:" + rel)
	if err != nil {
		return nil
	}
	proseCount, err := baseline.Allowance("prose:" + rel)
	if err != nil || (commentCount == 0 && proseCount == 0) {
		return nil
	}
	repo, err := vcs.Detect(root)
	if err != nil {
		return nil
	}
	cfg := lifecycle.CommentPolicyConfig(ctx, paths, repo)
	if cfg == nil {
		return nil
	}
	note := formatReadNote(commentCount, proseCount, cfg.Directives())
	metadata, err := repo.MetadataDir(ctx)
	if err != nil {
		return nil
	}
	state := filepath.Join(metadata, "substrate", "read-notes", checkout.Key(root)+".json")
	key := sha256.Sum256([]byte(session + "\x00" + rel + "\x00" + note))
	if !rememberReadNote(state, hex.EncodeToString(key[:]), time.Now()) {
		return nil
	}

	doc := canonjson.NewObject().Set("hookSpecificOutput", canonjson.NewObject().
		Set("hookEventName", "PostToolUse").
		Set("additionalContext", note))
	out, err := canonjson.Marshal(doc)
	if err != nil {
		return nil
	}
	return append(out, '\n')
}

func readNoteString(obj *canonjson.Object, key string) string {
	value, _ := obj.Get(key)
	text, _ := value.(string)
	return text
}

func readNotePath(input *canonjson.Object, cwd string) string {
	path := readNoteString(input, "file_path")
	literal := path != ""
	if !literal {
		path = readNoteString(input, "path")
		if path == "" || strings.Contains(path, "://") {
			return ""
		}
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(path)
	if !literal && errors.Is(err, os.ErrNotExist) {
		if selector := readNoteSelector.FindStringIndex(path); selector != nil {
			resolved, err = filepath.EvalSymlinks(path[:selector[0]])
		}
	}
	if err != nil {
		return ""
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return resolved
}

func formatReadNote(comments, prose int, directives bool) string {
	note := ""
	if comments > 0 {
		template := intentReadNote
		if directives {
			template = directivesReadNote
		}
		note = fmt.Sprintf(template, comments)
	}
	if prose > 0 {
		if note != "" {
			note += " "
		}
		note += fmt.Sprintf(proseReadNote, prose)
	}
	return note
}

func rememberReadNote(path, key string, now time.Time) bool {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	lock, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer func() { _ = lock.Close() }()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX) != nil {
		return false
	}

	entries := map[string]int64{}
	data, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(data, &entries); err != nil || entries == nil {
			return false
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false
	}
	pruned := false
	cutoff := now.Add(-readNoteTTL).Unix()
	for entry, stamp := range entries {
		if stamp < cutoff {
			delete(entries, entry)
			pruned = true
		}
	}
	_, seen := entries[key]
	if seen && !pruned {
		return false
	}
	if !seen {
		entries[key] = now.Unix()
	}
	data, err = json.Marshal(entries)
	return err == nil && xshell.WriteFileAtomic(path, data, 0o600) == nil && !seen
}
