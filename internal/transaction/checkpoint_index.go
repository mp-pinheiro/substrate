package transaction

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type checkpointIndexEntry struct {
	mode, oid, stage                           string
	assumeUnchanged, skipWorktree, intentToAdd bool
}

type checkpointIndexChange struct {
	path          string
	before, after []checkpointIndexEntry
}

type checkpointIndexUndo struct {
	root, index, emptyTree, head string
	changes                      []checkpointIndexChange
}

type checkpointIndexLock struct {
	index, staged string
	mu            sync.Mutex
	file          *os.File
	signals       chan os.Signal
	watcherDone   chan struct{}
}

func copyCheckpointIndex(src string, dst *os.File) (bool, error) {
	f, err := os.Open(src)
	if err != nil {
		closeErr := dst.Close()
		if errors.Is(err, fs.ErrNotExist) {
			if closeErr != nil {
				return false, fmt.Errorf("close the empty index lock: %w", closeErr)
			}
			return false, nil
		}
		return false, errors.Join(err, closeErr)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return false, errors.Join(err, dst.Close())
	}
	_, copyErr := io.Copy(dst, f)
	if err := errors.Join(copyErr, dst.Chmod(info.Mode().Perm()), dst.Close()); err != nil {
		return false, err
	}
	if err := os.Chtimes(dst.Name(), time.Time{}, info.ModTime()); err != nil {
		return false, fmt.Errorf("preserve the Git index timestamp: %w", err)
	}
	return true, nil
}

func lockCheckpointIndex(ctx context.Context, root, index string) (*checkpointIndexLock, error) {
	lock := &checkpointIndexLock{index: index}
	f, err := lock.open()
	if err != nil {
		lock.close()
		return nil, err
	}
	present, err := copyCheckpointIndex(index, f)
	if err == nil && !present {
		err = xshell.Check(xshell.RunInEnv(ctx, root, checkpointIndexEnv(lock.staged), "git", "read-tree", "--empty"))
	}
	if err != nil {
		lock.close()
		return nil, fmt.Errorf("seed the Git index lock: %w", err)
	}
	return lock, nil
}

func (l *checkpointIndexLock) open() (*os.File, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	candidates := [...]os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}
	if active := slices.DeleteFunc(candidates[:], signal.Ignored); len(active) > 0 {
		l.signals = make(chan os.Signal, 1)
		l.watcherDone = make(chan struct{})
		signal.Notify(l.signals, active...)
		go l.watchSignals()
	}
	held, err := os.OpenFile(l.index+".lock", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, fmt.Errorf("create the Git index lock: %w", err)
	}
	l.file = held
	dir, err := os.MkdirTemp(filepath.Dir(l.index), "substrate-checkpoint-index-*")
	if err != nil {
		return nil, fmt.Errorf("create a private Git index directory: %w", err)
	}
	l.staged = filepath.Join(dir, "index")
	f, err := os.OpenFile(l.staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, fmt.Errorf("create the private Git index: %w", err)
	}
	return f, nil
}

func (l *checkpointIndexLock) watchSignals() {
	defer close(l.watcherDone)
	sig, ok := <-l.signals
	if !ok {
		return
	}
	l.mu.Lock()
	l.release()
	signal.Stop(l.signals)
	l.mu.Unlock()
	terminateCheckpointBySignal(sig.(syscall.Signal))
}

func (l *checkpointIndexLock) ownsLock() bool {
	if l.file == nil {
		return false
	}
	held, err := l.file.Stat()
	if err != nil {
		return false
	}
	current, err := os.Lstat(l.file.Name())
	return err == nil && os.SameFile(held, current)
}

func (l *checkpointIndexLock) release() {
	if l.file == nil {
		return
	}
	if l.staged != "" {
		_ = os.RemoveAll(filepath.Dir(l.staged))
	}
	if l.ownsLock() {
		_ = os.Remove(l.file.Name())
	}
	_ = l.file.Close()
	l.file = nil
}

func (l *checkpointIndexLock) close() {
	l.mu.Lock()
	l.release()
	if l.signals == nil {
		l.mu.Unlock()
		return
	}
	signal.Stop(l.signals)
	close(l.signals)
	l.mu.Unlock()
	<-l.watcherDone
}

func (l *checkpointIndexLock) publish() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.ownsLock() {
		return fmt.Errorf("the checkpoint no longer owns the Git index lock")
	}
	if err := os.Rename(l.staged, l.index); err != nil {
		return fmt.Errorf("rename the prepared Git index: %w", err)
	}
	return nil
}

func checkpointIndexEnv(index string) []string { return []string{"GIT_INDEX_FILE=" + index} }

func stageCheckpointIndex(ctx context.Context, root string, paths []string) (*checkpointIndexUndo, string, error) {
	res, err := xshell.RunInC(ctx, root, "git", "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err := xshell.Check(res, err); err != nil {
		return nil, "", fmt.Errorf("locate the Git index: %w", err)
	}
	index := strings.TrimSuffix(string(res.Stdout), "\n")
	if resolved, err := filepath.EvalSymlinks(index); err == nil {
		index = resolved
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, "", fmt.Errorf("resolve the Git index: %w", err)
	}
	tree, err := xshell.RunInC(ctx, root, "git", "hash-object", "-t", "tree", "--stdin")
	if err := xshell.Check(tree, err); err != nil {
		return nil, "", fmt.Errorf("find the empty Git tree: %w", err)
	}
	undo := &checkpointIndexUndo{root: root, index: index, emptyTree: strings.TrimSpace(string(tree.Stdout))}
	lock, err := lockCheckpointIndex(ctx, root, index)
	if err != nil {
		return nil, "", fmt.Errorf("git could not lock the index to stage %s: %w", checkpointIndexPaths(paths), err)
	}
	defer lock.close()
	undo.head, err = undo.currentHead(ctx)
	if err != nil {
		return nil, "", err
	}
	before, err := undo.entries(ctx, lock.staged, paths)
	if err != nil {
		return nil, "", err
	}
	res, err = xshell.RunInEnv(ctx, root, checkpointIndexEnv(lock.staged), "git", append([]string{"--literal-pathspecs", "add", "--"}, paths...)...)
	if err := xshell.ExitErr(res, err); err != nil {
		return nil, string(res.Stderr), fmt.Errorf("git could not stage the owned paths: %w", err)
	}
	after, err := undo.entries(ctx, lock.staged, paths)
	if err != nil {
		return nil, "", err
	}
	for path, entries := range before {
		if !slices.Equal(entries, after[path]) {
			undo.changes = append(undo.changes, checkpointIndexChange{path, entries, after[path]})
		}
	}
	for path, entries := range after {
		if len(before[path]) == 0 {
			undo.changes = append(undo.changes, checkpointIndexChange{path: path, after: entries})
		}
	}
	slices.SortFunc(undo.changes, func(a, b checkpointIndexChange) int { return strings.Compare(a.path, b.path) })
	if err := lock.publish(); err != nil {
		return nil, "", fmt.Errorf("publish the staged checkpoint paths: %w", err)
	}
	return undo, "", nil
}

func (u *checkpointIndexUndo) entries(ctx context.Context, index string, paths []string) (map[string][]checkpointIndexEntry, error) {
	env := checkpointIndexEnv(index)
	res, err := xshell.RunInEnv(ctx, u.root, env, "git", append([]string{"--literal-pathspecs", "ls-files", "-v", "--stage", "-z", "--"}, paths...)...)
	if err := xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("inspect checkpoint index entries: %w", err)
	}
	entries := make(map[string][]checkpointIndexEntry, len(paths))
	for rest := string(res.Stdout); rest != ""; {
		record, next, _ := strings.Cut(rest, "\x00")
		rest = next
		if record == "" {
			continue
		}
		meta, path, ok := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 4 || len(fields[0]) != 1 {
			return nil, fmt.Errorf("cannot read Git index entry %q", record)
		}
		tag := fields[0][0]
		entry := checkpointIndexEntry{
			mode: fields[1], oid: fields[2], stage: fields[3], intentToAdd: fields[3] == "0",
			assumeUnchanged: 'a' <= tag && tag <= 'z', skipWorktree: tag == 'S' || tag == 's',
		}
		entries[path] = append(entries[path], entry)
	}
	if len(entries) == 0 {
		return entries, nil
	}
	res, err = xshell.RunInEnv(ctx, u.root, env, "git", append([]string{"--literal-pathspecs", "diff-index", "--cached", "--ita-invisible-in-index", "--no-renames", "--name-only", "-z", u.emptyTree, "--"}, paths...)...)
	if err := xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("inspect intent-to-add checkpoint entries: %w", err)
	}
	for rest := string(res.Stdout); rest != ""; {
		path, next, _ := strings.Cut(rest, "\x00")
		rest = next
		for i := range entries[path] {
			entries[path][i].intentToAdd = false
		}
	}
	return entries, nil
}

func (u *checkpointIndexUndo) currentHead(ctx context.Context) (string, error) {
	res, err := xshell.RunInC(ctx, u.root, "git", "rev-parse", "--quiet", "--verify", "HEAD")
	if err == nil && res.Code == 1 {
		return u.emptyTree, nil
	}
	if err := xshell.Check(res, err); err != nil {
		return "", fmt.Errorf("resolve Git HEAD for checkpoint staging: %w", err)
	}
	return strings.TrimSpace(string(res.Stdout)), nil
}

func checkpointIndexPaths(paths []string) string {
	quoted := make([]string, len(paths))
	for i, path := range paths {
		quoted[i] = fmt.Sprintf("%q", path)
	}
	return strings.Join(quoted, ", ")
}

func readdsCheckpointIndexPath(change checkpointIndexChange) bool {
	return len(change.after) == 0 && len(change.before) > 0
}

func (u *checkpointIndexUndo) stagedPaths(ctx context.Context, index string) ([]string, error) {
	res, err := xshell.RunInEnv(ctx, u.root, checkpointIndexEnv(index), "git", "ls-files", "--stage", "-z")
	if err := xshell.Check(res, err); err != nil {
		return nil, fmt.Errorf("inspect staged Git paths: %w", err)
	}
	var paths []string
	for rest := string(res.Stdout); rest != ""; {
		record, next, terminated := strings.Cut(rest, "\x00")
		_, path, ok := strings.Cut(record, "\t")
		if !terminated || !ok || path == "" {
			return nil, fmt.Errorf("cannot read staged Git path from %q", record)
		}
		if len(paths) == 0 || paths[len(paths)-1] != path {
			paths = append(paths, path)
		}
		rest = next
	}
	return paths, nil
}

func checkpointIndexConflicts(path string, staged []string, removing map[string]bool) []string {
	var conflicts []string
	for ancestor := path; ; {
		slash := strings.LastIndexByte(ancestor, '/')
		if slash < 0 {
			break
		}
		ancestor = ancestor[:slash]
		if _, found := slices.BinarySearch(staged, ancestor); found && !removing[ancestor] {
			conflicts = append(conflicts, ancestor)
		}
	}
	prefix := path + "/"
	first, _ := slices.BinarySearch(staged, prefix)
	for _, child := range staged[first:] {
		if !strings.HasPrefix(child, prefix) {
			break
		}
		if !removing[child] {
			conflicts = append(conflicts, child)
		}
	}
	return conflicts
}

func filterCheckpointIndexConflicts(changes []checkpointIndexChange, staged []string, removing map[string]bool, listErr error, problems []error) ([]checkpointIndexChange, []error) {
	if len(staged) == 0 && listErr == nil {
		return changes, problems
	}
	kept := changes[:0]
	for _, change := range changes {
		if readdsCheckpointIndexPath(change) {
			if listErr != nil {
				problems = append(problems, fmt.Errorf("left staged path %q unchanged: %w", change.path, listErr))
				continue
			}
			if conflicts := checkpointIndexConflicts(change.path, staged, removing); len(conflicts) > 0 {
				problems = append(problems, fmt.Errorf("left staged path %q unchanged: conflicts with staged paths %s", change.path, checkpointIndexPaths(conflicts)))
				continue
			}
		}
		kept = append(kept, change)
	}
	return kept, problems
}

func (u *checkpointIndexUndo) restore(ctx context.Context, rewind func() error) error {
	if u == nil || len(u.changes) == 0 {
		if rewind != nil {
			return rewind()
		}
		return nil
	}
	paths := make([]string, len(u.changes))
	for i, change := range u.changes {
		paths[i] = change.path
	}
	lock, err := lockCheckpointIndex(ctx, u.root, u.index)
	if err != nil {
		return fmt.Errorf("left staged paths %s unchanged: could not lock the Git index: %w", checkpointIndexPaths(paths), err)
	}
	defer lock.close()
	current, err := u.entries(ctx, lock.staged, paths)
	if err != nil {
		return fmt.Errorf("left staged paths %s unchanged: %w", checkpointIndexPaths(paths), err)
	}
	var committed map[string]bool
	if rewind == nil {
		head, err := u.currentHead(ctx)
		if err != nil {
			return fmt.Errorf("left staged paths %s unchanged: %w", checkpointIndexPaths(paths), err)
		}
		if head != u.head {
			res, err := xshell.RunInC(ctx, u.root, "git", append([]string{"--literal-pathspecs", "diff-tree", "-r", "--no-commit-id", "--no-renames", "--name-only", "-z", u.head, head, "--"}, paths...)...)
			if err := xshell.Check(res, err); err != nil {
				return fmt.Errorf("left staged paths %s unchanged: compare Git HEAD: %w", checkpointIndexPaths(paths), err)
			}
			committed = make(map[string]bool)
			for rest := string(res.Stdout); rest != ""; {
				path, next, _ := strings.Cut(rest, "\x00")
				committed[path], rest = true, next
			}
		}
	}
	var plain, flagged []checkpointIndexChange
	var problems []error
	for _, change := range u.changes {
		if committed[change.path] {
			problems = append(problems, fmt.Errorf("left staged path %q unchanged: HEAD changed at this path after checkpoint staging", change.path))
			continue
		}
		if !slices.Equal(current[change.path], change.after) {
			problems = append(problems, fmt.Errorf("left staged path %q unchanged: its index entries changed after checkpoint staging", change.path))
			continue
		}
		if slices.ContainsFunc(change.before, func(entry checkpointIndexEntry) bool {
			return entry.intentToAdd || entry.skipWorktree || entry.assumeUnchanged
		}) {
			flagged = append(flagged, change)
		} else {
			plain = append(plain, change)
		}
	}
	var staged []string
	var removing map[string]bool
	var listErr error
	if slices.ContainsFunc(plain, readdsCheckpointIndexPath) || slices.ContainsFunc(flagged, readdsCheckpointIndexPath) {
		staged, listErr = u.stagedPaths(ctx, lock.staged)
		if len(staged) > 0 {
			for _, change := range plain {
				if len(change.before) == 0 {
					if removing == nil {
						removing = make(map[string]bool)
					}
					removing[change.path] = true
				}
			}
		}
	}
	plain, problems = filterCheckpointIndexConflicts(plain, staged, removing, listErr, problems)
	var restored []string
	if len(plain) > 0 {
		var names []string
		for _, change := range plain {
			names = append(names, change.path)
		}
		if err := u.restoreEntries(ctx, lock.staged, plain); err != nil {
			problems = append(problems, fmt.Errorf("left staged paths %s unchanged: %w", checkpointIndexPaths(names), err))
			removing = nil
		} else {
			restored = names
		}
	}
	flagged, problems = filterCheckpointIndexConflicts(flagged, staged, removing, listErr, problems)
	for _, change := range flagged {
		if err := u.restoreFlaggedEntry(ctx, lock.staged, change); err != nil {
			problems = append(problems, fmt.Errorf("left staged path %q unchanged: %w", change.path, err))
		} else {
			restored = append(restored, change.path)
		}
	}
	if rewind != nil {
		if err := rewind(); err != nil {
			return errors.Join(errors.Join(problems...), err)
		}
	}
	if len(restored) > 0 {
		if err := lock.publish(); err != nil {
			problems = append(problems, fmt.Errorf("could not publish the index restore for %s: %w", checkpointIndexPaths(restored), err))
		}
	}
	return errors.Join(problems...)
}

func (u *checkpointIndexUndo) restoreEntries(ctx context.Context, index string, changes []checkpointIndexChange) error {
	var input bytes.Buffer
	zero := strings.Repeat("0", len(u.emptyTree))
	for _, change := range changes {
		fmt.Fprintf(&input, "0 %s\t%s\x00", zero, change.path)
	}
	for _, change := range changes {
		for _, entry := range change.before {
			if !entry.intentToAdd {
				fmt.Fprintf(&input, "%s %s %s\t%s\x00", entry.mode, entry.oid, entry.stage, change.path)
			}
		}
	}
	cmd := exec.CommandContext(ctx, "git", "-c", "core.ignoreStat=false", "update-index", "-z", "--index-info")
	cmd.Dir = u.root
	cmd.Env = append(os.Environ(), checkpointIndexEnv(index)...)
	cmd.Stdin = &input
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("restore Git index entries: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (u *checkpointIndexUndo) restoreFlaggedEntry(ctx context.Context, index string, change checkpointIndexChange) error {
	f, err := os.CreateTemp(filepath.Dir(index), "substrate-index-*")
	if err != nil {
		return fmt.Errorf("create a private index for the flagged entry: %w", err)
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if _, err := copyCheckpointIndex(index, f); err != nil {
		return err
	}
	if err := u.restoreEntries(ctx, f.Name(), []checkpointIndexChange{change}); err != nil {
		return err
	}
	env := checkpointIndexEnv(f.Name())
	for _, entry := range change.before {
		if entry.intentToAdd {
			if err := xshell.Check(xshell.RunInEnv(ctx, u.root, env, "git", "-c", "core.ignoreStat=false", "--literal-pathspecs", "add", "-f", "-N", "--", change.path)); err != nil {
				return fmt.Errorf("restore intent-to-add: %w", err)
			}
		}
		for _, flag := range [...]struct {
			enabled bool
			arg     string
		}{{entry.skipWorktree, "--skip-worktree"}, {entry.assumeUnchanged, "--assume-unchanged"}} {
			if flag.enabled {
				if err := xshell.Check(xshell.RunInEnv(ctx, u.root, env, "git", "--literal-pathspecs", "update-index", flag.arg, "--", change.path)); err != nil {
					return fmt.Errorf("restore %s: %w", flag.arg, err)
				}
			}
		}
	}
	entries, err := u.entries(ctx, f.Name(), []string{change.path})
	if err != nil {
		return err
	}
	if !slices.Equal(entries[change.path], change.before) {
		return fmt.Errorf("could not reproduce its original Git index entry flags")
	}
	if err := os.Rename(f.Name(), index); err != nil {
		return fmt.Errorf("install the restored flagged entry: %w", err)
	}
	return nil
}
