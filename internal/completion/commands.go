package completion

import "slices"

type values struct {
	items func(place) []item
	list  bool
	files bool
}

type flag struct {
	name   string
	help   string
	value  *values
	repeat bool
}

type command struct {
	name     string
	help     string
	flags    []flag
	args     *values
	commands []command
}

var (
	text       = &values{}
	files      = &values{files: true}
	profiles   = &values{items: profileNames, list: true}
	metrics    = &values{items: metricNames, list: true}
	branches   = &values{items: branchNames}
	workspaces = &values{items: workspaceNames}
)

func choice(names ...string) *values {
	items := make([]item, len(names))
	for i, name := range names {
		items[i].value = name
	}
	return &values{items: func(place) []item { return items }}
}

var (
	jsonOutput = flag{name: "--json", help: "print a machine-readable result"}

	acceptance = []flag{
		{name: "--accept-regression=", help: "accept a reviewed regression of these metrics", value: metrics},
		{name: "--reason", help: "reason recorded with the accepted regression", value: text},
	}

	transaction = slices.Concat([]flag{
		{name: "--checkpoint", help: "gate the result and commit it locally"},
		{name: "--message", help: "commit subject for the checkpoint", value: text},
		{name: "--repo-only", help: "leave the user-level harness alone"},
		{name: "--accept-baseline", help: "record existing debt that has no ceiling yet"},
		{name: "--force", help: "adopt unmarked files or allow a downgrade"},
		{name: "--from-worktree", help: "vendor from an unpublished kit checkout"},
	}, acceptance)

	setup = slices.Concat([]flag{
		{name: "--profile", help: "language profiles to enable", value: profiles},
		{name: "--vcs", help: "version control system to wire", value: choice("auto", "git", "jj")},
	}, transaction)
)

var commands = []command{
	{name: "bootstrap", help: "install or synchronize the repository scaffold", flags: setup},
	{name: "init", help: "install the gate into a new repository", flags: setup},
	{name: "gate", help: "check the current work", flags: []flag{
		{name: "--tighten", help: "lower the ceilings that improved"},
		{name: "--update-baseline", help: "record the measured values as the baseline"},
		{name: "--accept-regression", help: "accept every regressed metric"},
		{name: "--accept-regression=", help: "accept a reviewed regression of these metrics", value: metrics},
		{name: "--reason=", help: "reason recorded with the accepted regression", value: text},
		jsonOutput,
	}, commands: []command{
		{name: "--deep", help: "also scan the full history for secrets", flags: []flag{
			{name: "--no-cache", help: "ignore the cached scan"},
			{name: "--print-key", help: "print the cache key"},
		}},
	}},
	{name: "baseline", help: "record debt or accept a reviewed regression", flags: []flag{
		{name: "--update", help: "record the measured values"},
		{name: "--accept-regression", help: "accept every regressed metric"},
		{name: "--accept-regression=", help: "accept a reviewed regression of these metrics", value: metrics},
		{name: "--reason", help: "reason recorded with the accepted regression", value: text},
	}, commands: []command{
		{name: "resolve", help: "resolve baseline conflicts to the trunk's version", flags: []flag{
			{name: "--onto", help: "revision whose baseline wins", value: branches},
		}},
	}},
	{name: "checkpoint", help: "gate, tighten and commit selected work locally", flags: slices.Concat([]flag{
		{name: "--message", help: "Conventional Commit subject", value: text},
		{name: "--path", help: "pending file to commit", value: files, repeat: true},
		{name: "--session", help: "agent session that owns the work", value: text},
		jsonOutput,
	}, acceptance)},
	{name: "blocked", help: "record why an agent turn cannot finish", flags: []flag{
		{name: "--session", help: "agent session", value: text},
		{name: "--check", help: "failing check", value: text},
		{name: "--receipt", help: "red receipt of the failing checkpoint", value: text},
		{name: "--decision", help: "decision needed from the user", value: text},
	}},
	{name: "restructure", help: "reshape agent commits", flags: []flag{
		{name: "--op", help: "operation", value: choice("split", "describe", "squash")},
		{name: "--revision", help: "commit to reshape", value: text},
		{name: "--message", help: "Conventional Commit subject", value: text},
		{name: "--message2", help: "subject of the split remainder", value: text},
		{name: "--into", help: "squash destination", value: text},
		{name: "--path", help: "path moved into the first split commit", value: files, repeat: true},
		{name: "--session", help: "agent session that owns the commits", value: text},
		{name: "--allow-change", help: "change id the operation may touch", value: text, repeat: true},
		jsonOutput,
	}},
	{name: "workspace", help: "manage separate checkouts", commands: []command{
		{name: "new", help: "create a workspace and its bookmark", args: text, flags: []flag{
			{name: "--from", help: "base revision", value: branches},
			{name: "--bookmark", help: "publication bookmark", value: text},
			jsonOutput,
		}},
		{name: "list", help: "list workspaces and their pending work", flags: []flag{jsonOutput}},
		{name: "sync", help: "rebase this workspace onto the trunk", flags: []flag{
			{name: "--onto", help: "revision to rebase onto", value: branches},
			jsonOutput,
		}},
		{name: "done", help: "remove a finished workspace", args: workspaces, flags: []flag{jsonOutput}},
		{name: "bookmark", help: "record the publication bookmark", args: branches, flags: []flag{
			{name: "--checkout", help: "checkout to record it for", value: files},
		}},
	}},
	{name: "doctor", help: "diagnose tools and configuration"},
	{name: "verify", help: "check the active omp runtime and the gate"},
	{name: "version", help: "print the engine version"},
	{name: "update", help: "preview or apply the installed kit", flags: slices.Concat([]flag{
		{name: "--apply", help: "vendor the kit instead of previewing it"},
	}, transaction)},
	{name: "upgrade", help: "install the latest release and move this repository to it", flags: slices.Concat([]flag{
		{name: "--check", help: "report whether an upgrade is available"},
		{name: "--repo-only", help: "leave the user-level harness alone"},
		{name: "--accept-baseline", help: "record existing debt that has no ceiling yet"},
	}, acceptance)},
	{name: "engine", help: "maintain the engine pin", commands: []command{
		{name: "pin", help: "pin the kit to a built engine", flags: []flag{
			{name: "--bin", help: "engine binary", value: files},
		}},
	}},
	{name: "selftest", help: "run the negative-test battery in a sandbox"},
	{name: "audit", help: "execute plan acceptance oracles", args: files},
	{name: "report", help: "list maintenance candidates", flags: []flag{
		{name: "--write", help: "write substrate-report.md"},
		{name: "--refresh", help: "refresh the local report when it is due"},
	}},
	{name: "comments", help: "list comment and prose findings", args: files, flags: []flag{
		{name: "--summary", help: "print totals per rule and file"},
	}},
	{name: "completion", help: "print a shell completion script", args: choice("bash", "zsh", "fish")},
}

func (c command) flag(word string) (flag, bool) {
	for _, f := range c.flags {
		if f.name == word {
			return f, true
		}
	}
	return flag{}, false
}

func (c command) command(word string) (command, bool) {
	for _, sub := range c.commands {
		if sub.name == word {
			return sub, true
		}
	}
	return command{}, false
}
