package policy

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/checkout"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/vcs"
)

type BashPush struct {
	Root, SubstrateDir string
	JJGit              bool
}

type BashVerdict struct {
	Guard, JJ     Decision
	Pushes        []BashPush
	Targets       []string
	LegacySession string
}

type BashOptions struct {
	SubstrateDir string
	OmpSession   bool
	TargetsOnly  bool
	OtherOwned   func(string, string, string) (string, string, error)
}

type bashCheckout struct {
	path, kit string
	major     int
	cfg       *config.Config
	loaded    bool
	recorded  bool
	message   messageProseCheck
}

type bashJudgment struct {
	ctx                 context.Context
	sessionDir          string
	defaultRoot, target *bashCheckout
	roots               map[string]*bashCheckout
	rail                func(string) Decision
	invalid, message    Decision
	verdict             BashVerdict
	opts                BashOptions
}

func JudgeBash(ctx context.Context, in Input, opts BashOptions) (BashVerdict, bool) {
	r := bashJudgment{
		ctx: ctx, sessionDir: in.RepoRoot, opts: opts, roots: make(map[string]*bashCheckout),
	}
	sessionRoot := r.root(in.RepoRoot)
	r.defaultRoot = r.root(in.Cwd)
	if r.defaultRoot == nil {
		r.defaultRoot = sessionRoot
	}
	if opts.OtherOwned != nil && validSession(in.SessionID) {
		r.rail = checkoutRail(ctx, in.SessionID, opts.OtherOwned)
	}
	j := newJudge(nil, in.RepoRoot)
	j.bash = &r
	list, ok := parseShell(in.Command)
	if ok {
		j.list(list, newShEnv(in.Cwd))
	}
	if r.target == nil {
		switch {
		case len(r.verdict.Targets) != 0:
			r.activate(r.root(r.verdict.Targets[0]))
		case r.defaultRoot != nil && r.defaultRoot.major >= 1:
			r.activate(r.defaultRoot)
		case sessionRoot != nil && sessionRoot.major >= 1:
			r.activate(sessionRoot)
		}
	}
	if opts.TargetsOnly {
		return r.verdict, len(r.verdict.Targets) != 0
	}
	if r.target == nil {
		return BashVerdict{}, false
	}
	if sessionRoot != nil && sessionRoot.major < 1 {
		r.verdict.LegacySession = sessionRoot.path
	}
	in.RepoRoot, j.repoRoot = r.target.path, r.target.path
	if opts.OmpSession {
		in.SessionID += checkout.Key(r.target.path)
	}
	guard := commandPreflight(in, false)
	if guard.Level != LevelBlock {
		guard = r.invalid
		if guard.Level != LevelBlock {
			fallback := r.target.cfg
			if !ok {
				j = nil
			}
			guard = wholeCommandDecision(in, fallback, j)
		}
	}
	r.verdict.Guard = foldMessageDecision(guard, r.message)
	return r.verdict, true
}

func (r *bashJudgment) root(path string) *bashCheckout {
	if !filepath.IsAbs(path) {
		return nil
	}
	if root, ok := r.roots[path]; ok {
		return root
	}
	dir := checkout.Canonical(path)
	root, ok := r.roots[dir]
	if !ok {
		kit := filepath.Join(dir, ".substrate")
		major := kitver.Major(dir)
		_, hasVersion := os.Stat(filepath.Join(kit, "VERSION"))
		if major < 1 {
			if _, gitErr := os.Stat(filepath.Join(dir, ".git")); gitErr == nil || isJJRepo(dir) {
				if repo, err := vcs.Detect(dir); err == nil && repo.CommittedSlopKitV1(r.ctx) {
					major = 1
				}
			}
		}
		switch parent := filepath.Dir(dir); {
		case major >= 1 || hasVersion == nil:
			if dir == r.sessionDir && r.opts.SubstrateDir != "" {
				kit = r.opts.SubstrateDir
			}
			root = &bashCheckout{path: dir, kit: kit, major: major, message: messageProseCheck{root: dir}}
		case parent != dir:
			root = r.root(parent)
		}
		r.roots[dir] = root
	}
	r.roots[path] = root
	return root
}

func (r *bashJudgment) visit(path string) {
	r.activate(r.root(path))
}

func (r *bashJudgment) use(path string) *config.Config {
	return r.activate(r.root(path))
}

func (r *bashJudgment) record(root *bashCheckout) {
	if root == nil || root.recorded || root.major < 1 {
		return
	}
	root.recorded = true
	r.verdict.Targets = append(r.verdict.Targets, root.path)
}

func (r *bashJudgment) activate(root *bashCheckout) *config.Config {
	r.record(root)
	if root == nil {
		return nil
	}
	if r.target == nil && root.major >= 1 {
		r.target = root
	}
	if !root.loaded && !r.opts.TargetsOnly {
		root.loaded = true
		loadConfig := config.LoadConfig
		if root.major < 1 {
			loadConfig = config.LoadLegacyPathConfig
		}
		cfg, err := loadConfig(filepath.Join(root.path, "substrate.json"))
		switch {
		case err != nil:
			r.invalid = block("blocked: substrate.json is corrupt — fix it before running mutating Bash commands\n")
		case !cfg.PathRulesValid(root.major):
			r.invalid = block("blocked: %s: fix the config before running Bash commands\n", config.PathRulesHint)
		default:
			if err := ConfigureVerifier(cfg, root.kit, root.major); err != nil {
				r.invalid = block("blocked: %v\n", err)
			}
			if cfg.Present {
				root.cfg = cfg
			}
		}
	}
	return root.cfg
}

func (r *bashJudgment) vcsCheckout(v vcsInvocation, cwd cwdState) *bashCheckout {
	root := r.root(v.target)
	if root == nil && v.program == "git" && v.workTree != "" {
		dir := v.gitDir
		if dir == "" {
			dir = vcsRoot(v.cwd, ".git")
		}
		root = r.root(dir)
	}
	if v.target == "" && (v.explicitTarget || cwd != cwdOutside) {
		root = r.defaultRoot
	}
	return root
}

func (r *bashJudgment) vcs(j *judge, v vcsInvocation, args []shArg, root *bashCheckout) {
	r.activate(root)
	if root == nil || r.opts.TargetsOnly {
		return
	}
	rawPush := v.program == "git" && v.verb == "push"
	jjPush := v.program == "jj" && v.verb == "git" && v.subcommand == "push"
	if rawPush || jjPush {
		r.push(root, jjPush)
	}
	if r.rail != nil && movesJJCheckout(v) && j.vcsDecision.Level != LevelBlock {
		if jj := jjInvocationCheckout(v, root.path); jj != "" {
			if actual := r.root(jj); actual != nil && actual.path == jj && actual.major >= 1 {
				j.vcsDecision = r.rail(jj)
			}
		}
	}
	commit := v.commitForm()
	if commit {
		j.add(&finding{level: LevelBlock, label: "direct commit"})
	}
	if root.major >= 1 && r.message.Level != LevelBlock {
		messages := appendVCSMessages(nil, v.program, len(args), func(i int) shWord { return args[i].word })
		if d := root.checkMessages(v.program == "jj" && commit, messages); d.Level > r.message.Level {
			r.message = d
		}
	}
	if v.program == "git" && isJJRepo(root.path) && r.verdict.JJ.Level != LevelBlock {
		switch {
		case jjForbiddenGitVerbs[v.verb]:
			r.verdict.JJ = jjMutationDecision()
		case rawPush && !releaseTagPush(v.args):
			r.verdict.JJ = jjPushDecision()
		}
	}
}

func (r *bashJudgment) push(root *bashCheckout, jj bool) {
	for i := range r.verdict.Pushes {
		if p := &r.verdict.Pushes[i]; p.Root == root.path {
			p.JJGit = p.JJGit || jj
			return
		}
	}
	r.verdict.Pushes = append(r.verdict.Pushes, BashPush{Root: root.path, SubstrateDir: root.kit, JJGit: jj})
}

var jjForbiddenGitVerbs = wordSet("commit add rebase merge reset restore switch checkout cherry-pick revert stash clean am apply")

func releaseTagPush(args []string) bool {
	for _, arg := range args {
		if arg == "--tags" || len(arg) >= 2 && arg[0] == 'v' && arg[1] >= '0' && arg[1] <= '9' {
			return true
		}
	}
	return false
}

func (root *bashCheckout) checkMessages(conventional bool, messages []string) Decision {
	if len(messages) == 0 {
		return allow()
	}
	var decision Decision
	if conventional && !reConventional.match("-m " + messages[0]) {
		decision = conventionalCommitFormat()
	}
	for _, message := range messages {
		if err := root.message.message(message); err != nil {
			decision = foldMessageDecision(decision, block("%s\n", err))
			return decision
		}
	}
	if warning := root.message.warning(); warning != "" && decision.Level != LevelBlock {
		return Decision{Level: LevelWarn, Message: warning}
	}
	return decision
}

func conventionalCommitFormat() Decision {
	return block("BLOCKED: commit message must follow Conventional Commits — 'type(scope): subject'. Types: feat, fix, docs, style, refactor, perf, test, build, ci, chore, revert (append ! for breaking). Example: jj commit -m 'feat(auth): add login'.\n")
}

func foldMessageDecision(guard, message Decision) Decision {
	switch {
	case message.Level <= LevelAllow:
		return guard
	case guard.Level <= LevelAllow || message.Level == LevelBlock && guard.Level != LevelBlock:
		return message
	}
	guard.Message = strings.TrimRight(guard.Message, "\n") + "\n" + message.Message
	return guard
}
