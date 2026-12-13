package authorpolicy

import (
	"bufio"
	"context"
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
	if !zeroID(base) && !ancestorCommit(ctx, root, base, head) {
		base = strings.Repeat("0", len(base))
	}
	var known []string
	if zeroID(base) && len(args) == 3 {
		if trunk := ciTrunkBase(ctx, root, args[2]); trunk != "" {
			known = []string{trunk}
		}
	}
	return p.checkRanges(ctx, root, "", []update{{old: base, new: head}}, known)
}

func ancestorCommit(ctx context.Context, root, ancestor, commit string) bool {
	_, err := gitOutput(ctx, root, "", "merge-base", "--is-ancestor", ancestor+"^{commit}", commit+"^{commit}")
	return err == nil
}

func ciTrunkBase(ctx context.Context, root, updatedRef string) string {
	if updatedRef == "refs/heads/main" || (!strings.HasPrefix(updatedRef, "refs/heads/") && !strings.HasPrefix(updatedRef, "refs/tags/")) {
		return ""
	}
	if _, err := gitOutput(ctx, root, "", "check-ref-format", updatedRef); err != nil {
		return ""
	}
	const tracking = "refs/remotes/origin/"
	refs, err := gitOutput(ctx, root, "", "for-each-ref", "--format=%(objectname) %(objecttype) %(refname) %(symref)", tracking+"main", tracking+"master")
	if err != nil {
		return ""
	}
	var master string
	for refs != "" {
		line, rest, _ := strings.Cut(refs, "\n")
		refs = rest
		fields := strings.Fields(line)
		if len(fields) != 3 || !objectID(fields[0]) || fields[1] != "commit" {
			continue
		}
		switch fields[2] {
		case tracking + "main":
			return fields[0]
		case tracking + "master":
			if updatedRef != "refs/heads/master" {
				master = fields[0]
			}
		}
	}
	return master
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
	return gitOutputEnv(ctx, root, gitDir, []string{"GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_GRAFT_FILE=/dev/null"}, args...)
}

func gitOutputEnv(ctx context.Context, root, gitDir string, env []string, args ...string) (string, error) {
	prefix := []string{"--no-replace-objects", "-c", "core.fsmonitor=false"}
	if gitDir != "" {
		prefix = append(prefix, "--git-dir", gitDir)
	}
	res, runErr := xshell.RunInEnv(ctx, root, env, "git", append(prefix, args...)...)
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
