package authorpolicy

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type update struct {
	old string
	new string
}

func Run(ctx context.Context, args []string, stdin io.Reader) int {
	if err := run(ctx, args, stdin); err != nil {
		fmt.Fprintf(os.Stderr, "author policy blocked: %v\n", err)
		return 2
	}
	return 0
}

func run(ctx context.Context, args []string, stdin io.Reader) error {
	root, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("resolve repository for author check: %w", err)
	}
	if len(args) == 0 {
		return fmt.Errorf("expected author-policy push, ci, or jj-transport")
	}
	if args[0] == "push" && len(args) == 1 {
		return nil
	}
	p, err := Load(root)
	if err != nil || p == nil {
		return err
	}
	var updates []update
	var gitDir, remote, pushURL string
	switch args[0] {
	case "push":
		if len(args) != 3 {
			return fmt.Errorf("expected Git pre-push remote name and URL")
		}
		updates, err = readUpdates(stdin)
		remote, pushURL = args[1], args[2]
	case "ci":
		return p.checkCI(ctx, root, args[1:])
	case "jj-transport":
		gitDir, remote, updates, err = jjUpdates(args[1:])
	default:
		return fmt.Errorf("unknown author-policy mode %q", args[0])
	}
	if err != nil {
		return err
	}
	return p.checkUpdates(ctx, root, gitDir, remote, pushURL, updates)
}

func (p *Policy) checkCI(ctx context.Context, root string, args []string) error {
	if len(args) < 2 || len(args) > 3 || !objectID(args[0]) || !objectID(args[1]) || len(args[0]) != len(args[1]) {
		return fmt.Errorf("CI author check requires valid event base and head object IDs")
	}
	base, head := args[0], args[1]
	if zeroID(head) {
		if zeroID(base) {
			return fmt.Errorf("CI author check has neither an event base nor head commit")
		}
		if _, err := gitOutput(ctx, root, "", "rev-parse", "--verify", base+"^{commit}"); err != nil {
			return fmt.Errorf("cannot resolve deleted CI ref base %s; fetch the remote base: %w", base, err)
		}
		return nil
	}
	rangeToCheck := update{old: base, new: head}
	ref, eventName := "", os.Getenv("GITHUB_EVENT_NAME")
	if len(args) == 3 {
		ref = args[2]
	}
	push := (strings.HasPrefix(ref, "refs/heads/") || strings.HasPrefix(ref, "refs/tags/")) &&
		eventName != "pull_request" && eventName != "pull_request_target"
	rewritten := push && !zeroID(base)
	if rewritten {
		previous, err := gitRun(ctx, root, "", "rev-parse", "--quiet", "--verify", base+"^{commit}")
		if err != nil || previous.Code != 0 && previous.Code != 1 {
			return fmt.Errorf("cannot resolve the push's previous tip %s: %w", base, xshell.Check(previous, err))
		}
		if previous.Code == 0 {
			kept, err := ancestorCommit(ctx, root, base, head)
			if err != nil {
				return err
			}
			if kept {
				shallow, err := p.ciShallowBoundaries(ctx, root)
				if err != nil {
					return err
				}
				return p.checkCommitRanges(ctx, root, "", []update{rangeToCheck}, nil, shallow)
			}
		}
	}
	shallow, err := gitOutput(ctx, root, "", "rev-parse", "--is-shallow-repository")
	if err != nil || shallow != "false" {
		return p.ciShallowError()
	}
	var known []string
	if push {
		if _, err := gitOutput(ctx, root, "", "check-ref-format", ref); err != nil {
			return fmt.Errorf("invalid CI push ref %q: %w", ref, err)
		}
		trunk, tip, err := ciTrunk(ctx, root)
		if err != nil {
			return err
		}
		if rewritten {
			if ref == trunk {
				return fmt.Errorf("the rewritten push to %s has no comparable previous tip (%s)", ref, base)
			}
			rangeToCheck.old = strings.Repeat("0", len(base))
		}
		if ref != trunk && tip != "" {
			known = []string{tip}
		}
	}
	return p.checkCommitRanges(ctx, root, "", []update{rangeToCheck}, known, nil)
}

func (p *Policy) ciShallowError() error {
	return fmt.Errorf("cannot check complete CI author history against %s; set actions/checkout fetch-depth: 0", p.path)
}

func (p *Policy) ciShallowBoundaries(ctx context.Context, root string) (map[string]bool, error) {
	shallow, err := gitOutput(ctx, root, "", "rev-parse", "--is-shallow-repository")
	if err != nil {
		return nil, p.ciShallowError()
	}
	if shallow == "false" {
		return nil, nil
	}
	path, err := gitOutput(ctx, root, "", "rev-parse", "--path-format=absolute", "--git-path", "shallow")
	if err != nil {
		return nil, p.ciShallowError()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, p.ciShallowError()
	}
	boundaries := make(map[string]bool)
	for _, id := range strings.Fields(string(data)) {
		boundaries[id] = true
	}
	return boundaries, nil
}

func ancestorCommit(ctx context.Context, root, ancestor, commit string) (bool, error) {
	res, err := gitRun(ctx, root, "", "merge-base", "--is-ancestor", ancestor+"^{commit}", commit+"^{commit}")
	if err == nil && res.Code == 1 {
		return false, nil
	}
	if err := xshell.Check(res, err); err != nil {
		return false, fmt.Errorf("cannot determine ancestry of %s and %s: %w", ancestor, commit, err)
	}
	return true, nil
}

func ciTrunk(ctx context.Context, root string) (string, string, error) {
	const head, tracking = "refs/heads/", "refs/remotes/origin/"
	if path := os.Getenv("GITHUB_EVENT_PATH"); os.Getenv("GITHUB_EVENT_NAME") == "push" && path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", "", fmt.Errorf("read CI push event: %w", err)
		}
		var event struct {
			Repository struct {
				DefaultBranch string `json:"default_branch"`
			} `json:"repository"`
		}
		if err := json.Unmarshal(data, &event); err != nil {
			return "", "", fmt.Errorf("parse CI push event: %w", err)
		}
		if event.Repository.DefaultBranch == "" {
			return "", "", fmt.Errorf("push event is missing repository.default_branch")
		}
		branch := event.Repository.DefaultBranch
		oldTip, err := gitRun(ctx, root, "", "rev-parse", "--quiet", "--verify", tracking+branch+"^{commit}")
		if err == nil && oldTip.Code == 1 {
			return head + branch, "", nil
		}
		return head + branch, strings.TrimSpace(string(oldTip.Stdout)), xshell.Check(oldTip, err)
	}
	refs, err := gitOutput(ctx, root, "", "for-each-ref", "--format=%(objectname) %(objecttype) %(refname) %(symref)", tracking+"main", tracking+"master")
	if err != nil {
		return "", "", err
	}
	branch, tip := "main", ""
	for refs != "" {
		line, rest, _ := strings.Cut(refs, "\n")
		refs = rest
		fields := strings.Fields(line)
		if len(fields) != 3 || !objectID(fields[0]) || fields[1] != "commit" {
			continue
		}
		switch fields[2] {
		case tracking + "main":
			return head + "main", fields[0], nil
		case tracking + "master":
			branch, tip = "master", fields[0]
		}
	}
	return head + branch, tip, nil
}

func objectID(s string) bool {
	return (len(s) == 40 || len(s) == 64) && strings.Trim(s, "0123456789abcdef") == ""
}

func zeroID(s string) bool { return strings.Trim(s, "0") == "" }

func readUpdates(in io.Reader) ([]update, error) {
	var updates []update
	scanner := bufio.NewScanner(in)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 4 || !objectID(fields[1]) || !objectID(fields[3]) || len(fields[1]) != len(fields[3]) {
			return nil, fmt.Errorf("cannot read Git pre-push ref update")
		}
		if !zeroID(fields[1]) {
			updates = append(updates, update{old: fields[3], new: fields[1]})
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read Git pre-push ref updates: %w", err)
	}
	return updates, nil
}

func jjUpdates(argv []string) (gitDir, remote string, updates []update, err error) {
	fail := fmt.Errorf("cannot resolve outgoing Jujutsu Git transport refs and leases")
	for len(argv) > 0 {
		switch argv[0] {
		case "-c":
		case "--git-dir":
			if len(argv) < 2 {
				return "", "", nil, fail
			}
			gitDir = argv[1]
		case "push":
			if gitDir == "" {
				return "", "", nil, fail
			}
			return jjPushRefs(gitDir, argv[1:])
		default:
			return "", "", nil, fail
		}
		if len(argv) < 2 {
			return "", "", nil, fail
		}
		argv = argv[2:]
	}
	return "", "", nil, fail
}

func jjPushRefs(gitDir string, argv []string) (string, string, []update, error) {
	fail := fmt.Errorf("cannot resolve outgoing Jujutsu Git transport refs and leases")
	leases := make(map[string]string)
	for len(argv) > 0 && argv[0] != "--" {
		arg := argv[0]
		argv = argv[1:]
		if strings.HasPrefix(arg, "--force-with-lease=") {
			ref, oid, ok := strings.Cut(strings.TrimPrefix(arg, "--force-with-lease="), ":")
			if !ok || !strings.HasPrefix(ref, "refs/") || (oid != "" && !objectID(oid)) {
				return "", "", nil, fail
			}
			leases[ref] = oid
		}
	}
	if len(argv) < 3 || argv[0] != "--" || !remoteName(argv[1]) {
		return "", "", nil, fail
	}
	var updates []update
	for _, refspec := range argv[2:] {
		oid, ref, ok := strings.Cut(refspec, ":")
		base, tracked := leases[ref]
		if !ok || !strings.HasPrefix(ref, "refs/") || (oid != "" && (!objectID(oid) || !tracked)) {
			return "", "", nil, fail
		}
		if oid != "" {
			updates = append(updates, update{old: base, new: oid})
		}
	}
	return gitDir, argv[1], updates, nil
}

func hasNewRef(updates []update) bool {
	for _, u := range updates {
		if zeroID(u.old) {
			return true
		}
	}
	return false
}

func remoteName(s string) bool {
	return s != "" && s[0] != '-' && !strings.ContainsAny(s, "/:\\ \t\r\n")
}

func gitOutput(ctx context.Context, root, gitDir string, args ...string) (string, error) {
	res, err := gitRun(ctx, root, gitDir, args...)
	return gitResult(res, err)
}

func gitRun(ctx context.Context, root, gitDir string, args ...string) (xshell.Result, error) {
	return gitRunEnv(ctx, root, gitDir, []string{"GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_GRAFT_FILE=/dev/null"}, args...)
}

func gitOutputEnv(ctx context.Context, root, gitDir string, env []string, args ...string) (string, error) {
	res, err := gitRunEnv(ctx, root, gitDir, env, args...)
	return gitResult(res, err)
}

func gitRunEnv(ctx context.Context, root, gitDir string, env []string, args ...string) (xshell.Result, error) {
	prefix := []string{"--no-replace-objects", "-c", "core.fsmonitor=false"}
	if gitDir != "" {
		prefix = append(prefix, "--git-dir", gitDir)
	}
	res, err := xshell.RunInEnv(ctx, root, env, "git", append(prefix, args...)...)
	if err != nil {
		return res, fmt.Errorf("run git %s: %w", strings.Join(args, " "), err)
	}
	return res, nil
}

func gitResult(res xshell.Result, runErr error) (string, error) {
	if err := xshell.ExitErr(res, runErr); err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(res.Stderr)))
	}
	return strings.TrimSuffix(string(res.Stdout), "\n"), nil
}

func (p *Policy) checkUpdates(ctx context.Context, root, gitDir, remote, pushURL string, updates []update) error {
	if len(updates) == 0 {
		return nil
	}
	var known []string
	if remoteName(remote) && hasNewRef(updates) {
		var err error
		known, err = verifiedRemoteBases(ctx, root, gitDir, remote, pushURL)
		if err != nil {
			return err
		}
	}
	return p.checkRanges(ctx, root, gitDir, updates, known)
}

func verifiedRemoteBases(ctx context.Context, root, gitDir, remote, pushURL string) ([]string, error) {
	refs, err := gitOutput(ctx, root, gitDir, "for-each-ref", "--format=%(objectname)", "refs/remotes/"+remote+"/", "refs/jj/remote-tags/"+remote+"/")
	if err != nil {
		return nil, fmt.Errorf("cannot read locally known bases for remote %q: %w", remote, err)
	}
	known := strings.Fields(refs)
	if len(known) == 0 {
		return nil, nil
	}
	urls := []string{pushURL}
	if pushURL == "" {
		destinations, err := gitOutput(ctx, root, gitDir, "remote", "get-url", "--push", "--all", "--", remote)
		if err != nil {
			return nil, fmt.Errorf("cannot resolve push destinations for remote %q: %w", remote, err)
		}
		urls = strings.Split(destinations, "\n")
	}
	for _, url := range urls {
		refs, err := gitOutputEnv(ctx, root, gitDir, nil, "ls-remote", "--refs", "--", url)
		if err != nil {
			return nil, fmt.Errorf("cannot verify new ref bases at remote %q: %w", remote, err)
		}
		live := make(map[string]struct{})
		for refs != "" {
			line, rest, _ := strings.Cut(refs, "\n")
			refs = rest
			if oid, _, ok := strings.Cut(line, "\t"); ok {
				live[oid] = struct{}{}
			}
		}
		bases := known[:0]
		for _, oid := range known {
			if _, ok := live[oid]; ok {
				bases = append(bases, oid)
			}
		}
		known = bases
		if len(known) == 0 {
			break
		}
	}
	return known, nil
}

func (p *Policy) checkRanges(ctx context.Context, root, gitDir string, updates []update, known []string) error {
	shallow, err := gitOutput(ctx, root, gitDir, "rev-parse", "--is-shallow-repository")
	if err != nil || shallow != "false" {
		return fmt.Errorf("cannot check complete outgoing history; fetch a full history before checking authors against %s", p.path)
	}
	return p.checkCommitRanges(ctx, root, gitDir, updates, known, nil)
}

func (p *Policy) checkCommitRanges(ctx context.Context, root, gitDir string, updates []update, known []string, shallow map[string]bool) error {
	for _, u := range updates {
		args := []string{"log", "--no-show-signature", "--no-decorate", "--no-notes", "-z", "--format=%H%x00%ae", u.new + "^{commit}", "--not"}
		if !zeroID(u.old) {
			args = append(args, u.old+"^{commit}")
		} else {
			for _, base := range known {
				args = append(args, base+"^{commit}")
			}
		}
		out, err := gitOutput(ctx, root, gitDir, append(args, "--")...)
		if err != nil {
			return fmt.Errorf("cannot inspect outgoing range %s..%s for %s; fetch the remote base: %w", u.old, u.new, p.path, err)
		}
		if len(shallow) != 0 {
			for remaining := out; remaining != ""; {
				revision, pair, _ := strings.Cut(remaining, "\x00")
				_, remaining, _ = strings.Cut(pair, "\x00")
				if shallow[revision] {
					return p.ciShallowError()
				}
			}
		}
		for out != "" {
			revision, tail, haveRevision := strings.Cut(out, "\x00")
			email, rest, haveEmail := strings.Cut(tail, "\x00")
			if !haveRevision || !haveEmail || !objectID(revision) {
				return fmt.Errorf("cannot read outgoing author metadata for %s", p.path)
			}
			if err := p.check(email, revision); err != nil {
				return err
			}
			out = rest
		}
	}
	return nil
}
