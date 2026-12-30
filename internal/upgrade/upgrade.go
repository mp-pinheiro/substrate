package upgrade

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/engineselect"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/logx"
	"github.com/mp-pinheiro/substrate/internal/maintenance"
)

const (
	usage = `usage: substrate upgrade [<version>] [--check] [--repo-only] [--accept-baseline] [--accept-regression=<metric>[,<metric>] --reason "<text>"]`
	guide = "https://github.com/mp-pinheiro/substrate/blob/main/docs/upgrading-to-1.0.md"

	exitBehind  = 1
	exitRefused = 2
)

type options struct {
	version string
	check   bool
	sync    []string
}

func parse(args []string) (options, error) {
	var opts options
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--check":
			opts.check = true
		case arg == "--repo-only", arg == "--accept-baseline", strings.HasPrefix(arg, "--accept-regression="):
			opts.sync = append(opts.sync, arg)
		case arg == "--reason" && i+1 < len(args):
			i++
			opts.sync = append(opts.sync, arg, args[i])
		case arg != "" && !strings.HasPrefix(arg, "-") && opts.version == "":
			opts.version, _, _ = strings.Cut(strings.TrimPrefix(arg, "v"), "+")
		default:
			return opts, errors.New(usage)
		}
	}
	return opts, nil
}

func Run(ctx context.Context, args []string, running string) int {
	return run(ctx, args, installed(running))
}

func run(ctx context.Context, args []string, command installation) int {
	opts, err := parse(args)
	if err != nil {
		logx.Err().Line("%v", err)
		return exitRefused
	}
	if err := engineselect.AnchorCacheDir(); err != nil {
		return refuse(err)
	}
	p, err := newPlan(opts.version, command)
	if err != nil {
		return refuse(err)
	}
	if opts.check {
		return p.report()
	}
	return p.apply(ctx, opts.sync)
}

func refuse(err error) int {
	logx.Err().Line("substrate upgrade: %v", err)
	return exitRefused
}

type plan struct {
	command  installation
	replace  bool
	target   string
	repo     repository
	standing standing
	pending  bool
}

func newPlan(version string, command installation) (plan, error) {
	p := plan{command: command, target: version}
	if version == "" {
		latest, err := engineselect.Latest()
		if err != nil {
			return p, fmt.Errorf("%w; name a version to skip the lookup", err)
		}
		p.target = latest
	}
	order, err := kitver.Compare(p.target, command.version)
	switch {
	case err != nil:
		return p, fmt.Errorf("compare with the installed command: %w", err)
	case order > 0:
		p.replace = true
	case order < 0 && version != "":
		return p, fmt.Errorf("%s is older than the installed %s; %s describes a rollback", version, command.version, guide)
	default:
		p.target = command.version
	}
	if p.repo, err = governed(); err != nil {
		return p, err
	}
	if p.standing, err = p.repo.against(p.target); err != nil {
		return p, err
	}
	if p.standing == current {
		if err := os.Chdir(p.repo.root); err != nil {
			return p, fmt.Errorf("enter the repository: %w", err)
		}
		p.pending = maintenance.Pending()
	}
	return p, nil
}

func (p plan) report() int {
	out := logx.Out()
	out.Infof("command %s at %s", p.command.version, p.command.path)
	if p.repo.root != "" {
		out.Infof("kit %s in %s", p.repo.version, p.repo.root)
	}
	switch {
	case p.replace, p.standing == outdated, p.standing == majorBehind:
		out.Warnf("%s is available; run: substrate upgrade", p.target)
		return exitBehind
	case p.pending:
		out.Warnf("the last maintenance run did not finish; run: substrate upgrade")
		return exitBehind
	}
	out.Successf("up to date with %s", p.target)
	return 0
}

func (p plan) apply(ctx context.Context, flags []string) int {
	out := logx.Out()
	if p.replace {
		out.Infof("installing substrate %s over %s", p.target, p.command.version)
		if err := p.command.install(ctx, p.target); err != nil {
			return refuse(err)
		}
		out.Successf("substrate %s installed at %s", p.target, p.command.path)
	}
	switch p.standing {
	case ungoverned:
		out.Infof("no Substrate repository here; run substrate upgrade inside one to move it to kit %s", p.target)
		return 0
	case ownKit:
		out.Infof("%s is the kit's own repository; its .substrate follows core/", p.repo.root)
		return 0
	case ahead:
		out.Infof("%s vendors kit %s, newer than %s; left unchanged", p.repo.root, p.repo.version, p.target)
		return 0
	case majorBehind:
		out.Warnf("kit %s to %s is a major upgrade, so %s is unchanged. Preview it with substrate update, then follow %s", p.repo.version, p.target, p.repo.root, guide)
		return exitBehind
	case current:
		if !p.replace && !p.pending {
			out.Successf("%s is on kit %s", p.repo.root, p.target)
			return 0
		}
	}
	command := p.command.path
	if !p.command.published && engineselect.Published(p.repo.source) {
		engine, err := engineselect.Install(p.target)
		if err != nil {
			return refuse(fmt.Errorf("%s follows the published releases: %w", p.repo.root, err))
		}
		out.Infof("%s follows the published releases, so the published %s updates it", p.repo.root, p.target)
		command = filepath.Join(filepath.Dir(engine), "substrate")
	}
	return p.repo.sync(ctx, command, p.target, flags)
}
